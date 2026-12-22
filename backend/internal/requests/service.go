package requests

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
)

// RequestMeta carries sanitized HTTP request metadata attached to audit logs.
type RequestMeta struct {
	IPAddress *netip.Addr
	UserAgent string
}

// ServiceDeps bundles dependencies required to construct a requests Service.
type ServiceDeps struct {
	Repo   Repository
	Audit  *audit.Service
	Logger *slog.Logger
	Now    func() time.Time
}

// Service enforces client request validation, sanitization, submitter-only
// Submitted-status edit/withdraw business rules, append-only audit logging,
// and Phase 4 real-time/notification lifecycle hooks.
type Service struct {
	repo  Repository
	audit *audit.Service
	log   *slog.Logger
	now   func() time.Time

	// Optional extension hooks invoked after successful request mutations so
	// P4-S1 (WebSocket live board sync) and P4-S3 (notifications + SMTP) can
	// subscribe cleanly without circular dependencies.
	OnRequestCreated       func(ctx context.Context, req Request)
	OnRequestUpdated       func(ctx context.Context, req Request)
	OnRequestWithdrawn     func(ctx context.Context, projectID, requestID, actorID uuid.UUID)
	OnRequestStatusChanged func(ctx context.Context, req Request, previousStatus RequestStatus, actorID uuid.UUID)
	OnCommentCreated       func(ctx context.Context, comment RequestComment, commentCount int)
	OnCommentDeleted       func(ctx context.Context, projectID, requestID, commentID, actorID uuid.UUID, commentCount int)
}

// NewService constructs a validated requests Service.
func NewService(deps ServiceDeps) (*Service, error) {
	if deps.Repo == nil {
		return nil, errors.New("requests repository is required")
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &Service{
		repo:  deps.Repo,
		audit: deps.Audit,
		log:   deps.Logger,
		now:   nowFn,
	}, nil
}

// CreateRequest validates and sanitizes input fields, persists a new project
// request in 'submitted' status, appends a request.created audit record, and
// invokes OnRequestCreated if configured.
func (s *Service) CreateRequest(ctx context.Context, actorID, projectID uuid.UUID, rawTitle, rawDescription, rawType string, rawReferenceURL *string, meta RequestMeta) (Request, error) {
	title, err := NormalizeTitle(rawTitle)
	if err != nil {
		return Request{}, err
	}
	description, err := SanitizeMarkdownDescription(rawDescription)
	if err != nil {
		return Request{}, err
	}
	reqType, err := ValidateRequestType(rawType)
	if err != nil {
		return Request{}, err
	}
	refURL, err := ValidateReferenceURL(rawReferenceURL)
	if err != nil {
		return Request{}, err
	}

	created, err := s.repo.Create(ctx, projectID, actorID, CreateRequestInput{
		Title:        title,
		Description:  description,
		RequestType:  reqType,
		ReferenceURL: refURL,
	}, s.now())
	if err != nil {
		return Request{}, err
	}

	s.recordAudit(ctx, actorID, projectID, audit.EventRequestCreated, created.ID, meta, map[string]any{
		"request_type": string(created.RequestType),
		"status":       string(created.Status),
	})

	if s.OnRequestCreated != nil {
		s.OnRequestCreated(ctx, created)
	}
	return created, nil
}

// ListRequests validates optional status/type/since query filters and returns
// non-withdrawn requests for projectID ordered by updated_at DESC, id DESC,
// along with withdrawn_ids (when since is supplied) and the UTC server_time.
func (s *Service) ListRequests(ctx context.Context, projectID uuid.UUID, rawStatus, rawType, rawSince string) (ListRequestsResult, error) {
	var filter ListRequestsFilter
	if rawStatus != "" {
		st, err := ValidateRequestStatus(rawStatus)
		if err != nil {
			return ListRequestsResult{}, err
		}
		filter.Status = &st
	}
	if rawType != "" {
		rt, err := ValidateRequestType(rawType)
		if err != nil {
			return ListRequestsResult{}, err
		}
		filter.Type = &rt
	}
	if rawSince != "" {
		since, err := ParseSinceParam(rawSince)
		if err != nil {
			return ListRequestsResult{}, err
		}
		filter.Since = since
	}

	serverTime := s.now().UTC()
	res, err := s.repo.List(ctx, projectID, filter)
	if err != nil {
		return ListRequestsResult{}, err
	}
	res.ServerTime = serverTime
	if res.Requests == nil {
		res.Requests = make([]Request, 0)
	}
	if res.WithdrawnIDs == nil {
		res.WithdrawnIDs = make([]uuid.UUID, 0)
	}
	return res, nil
}

// GetRequest fetches a single non-withdrawn request scoped to projectID.
func (s *Service) GetRequest(ctx context.Context, projectID, requestID uuid.UUID) (Request, error) {
	return s.repo.GetByID(ctx, projectID, requestID)
}

// UpdateRequest validates and sanitizes all provided partial-update fields,
// enforces submitter-only Submitted-status editability in PostgreSQL, appends
// a request.updated audit record, and invokes OnRequestUpdated if configured.
func (s *Service) UpdateRequest(ctx context.Context, actorID, projectID, requestID uuid.UUID, rawTitle, rawDescription, rawType *string, refURLSet bool, rawRefURL *string, meta RequestMeta) (Request, error) {
	var input UpdateRequestInput
	if rawTitle != nil {
		title, err := NormalizeTitle(*rawTitle)
		if err != nil {
			return Request{}, err
		}
		input.Title = &title
	}
	if rawDescription != nil {
		description, err := SanitizeMarkdownDescription(*rawDescription)
		if err != nil {
			return Request{}, err
		}
		input.Description = &description
	}
	if rawType != nil {
		reqType, err := ValidateRequestType(*rawType)
		if err != nil {
			return Request{}, err
		}
		input.RequestType = &reqType
	}
	if refURLSet {
		refURL, err := ValidateReferenceURL(rawRefURL)
		if err != nil {
			return Request{}, err
		}
		input.ReferenceURLSet = true
		input.ReferenceURL = refURL
	}

	if !input.HasChanges() {
		return Request{}, &ValidationError{Message: "At least one editable field must be provided."}
	}

	updated, err := s.repo.Update(ctx, projectID, requestID, actorID, input, s.now())
	if err != nil {
		return Request{}, err
	}

	s.recordAudit(ctx, actorID, projectID, audit.EventRequestUpdated, updated.ID, meta, map[string]any{
		"request_type": string(updated.RequestType),
		"status":       string(updated.Status),
	})

	if s.OnRequestUpdated != nil {
		s.OnRequestUpdated(ctx, updated)
	}
	return updated, nil
}

// WithdrawRequest enforces submitter-only Submitted-status soft withdrawal,
// appends a request.withdrawn audit record, and invokes OnRequestWithdrawn if
// configured.
func (s *Service) WithdrawRequest(ctx context.Context, actorID, projectID, requestID uuid.UUID, meta RequestMeta) (Request, error) {
	withdrawn, err := s.repo.Withdraw(ctx, projectID, requestID, actorID, s.now())
	if err != nil {
		return Request{}, err
	}

	s.recordAudit(ctx, actorID, projectID, audit.EventRequestWithdrawn, withdrawn.ID, meta, map[string]any{
		"request_type": string(withdrawn.RequestType),
		"status":       string(withdrawn.Status),
	})

	if s.OnRequestWithdrawn != nil {
		s.OnRequestWithdrawn(ctx, projectID, withdrawn.ID, actorID)
	}
	return withdrawn, nil
}

// TransitionStatus validates the target Kanban workflow status and mandatory
// decline_reason rule, commits the atomic status update, appends a
// request.status_changed audit record (skipping duplicate no-ops), and invokes
// OnRequestStatusChanged for Phase 4 real-time sync and client notifications.
func (s *Service) TransitionStatus(ctx context.Context, actorID, projectID, requestID uuid.UUID, rawStatus string, rawDeclineReason *string, meta RequestMeta) (Request, error) {
	status, declineReason, err := ValidateStatusTransition(rawStatus, rawDeclineReason)
	if err != nil {
		return Request{}, err
	}

	res, err := s.repo.TransitionStatus(ctx, projectID, requestID, actorID, TransitionStatusInput{
		Status:        status,
		DeclineReason: declineReason,
	}, s.now())
	if err != nil {
		return Request{}, err
	}

	if res.Changed {
		s.recordAudit(ctx, actorID, projectID, audit.EventRequestStatusChanged, res.Request.ID, meta, map[string]any{
			"from_status":        string(res.PreviousStatus),
			"to_status":          string(res.Request.Status),
			"has_decline_reason": res.Request.DeclineReason != nil,
		})

		if s.OnRequestStatusChanged != nil {
			s.OnRequestStatusChanged(ctx, res.Request, res.PreviousStatus, actorID)
		}
	}

	return res.Request, nil
}

// recordAudit writes a best-effort append-only audit_logs entry for request
// lifecycle mutations without storing raw 10KB Markdown bodies in metadata.
func (s *Service) recordAudit(ctx context.Context, actorID, projectID uuid.UUID, eventType audit.EventType, requestID uuid.UUID, meta RequestMeta, extra map[string]any) {
	if s.audit == nil {
		return
	}
	s.audit.RecordBestEffort(ctx, audit.Event{
		ActorID:    &actorID,
		ProjectID:  &projectID,
		EventType:  eventType,
		TargetType: "request",
		TargetID:   &requestID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata:   extra,
		CreatedAt:  s.now(),
	})
}
