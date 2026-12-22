// Package auditapi exposes Owner-only HTTP REST endpoints for browsing and
// filtering Reqora's append-only audit_logs table. Keeping HTTP handlers in a
// dedicated package allows backend/internal/audit to remain a cycle-free leaf
// package imported by auth, security, and all domain modules.
package auditapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/security"
)

// HandlerDeps bundles the dependencies required to register Owner-only audit
// log query routes.
type HandlerDeps struct {
	Env     config.Env
	Service *audit.Service
	Logger  *slog.Logger
}

// Handler serves Owner-only GET /api/admin/audit-logs requests with strict
// query validation and UUIDv7 keyset cursor pagination.
type Handler struct {
	env     config.Env
	service *audit.Service
	logger  *slog.Logger
}

// EntryDTO is the canonical JSON wire representation of a single audit_logs
// entry returned to the Owner Audit Log viewer.
type EntryDTO struct {
	ID             string         `json:"id"`
	EventType      string         `json:"event_type"`
	ActorID        *string        `json:"actor_id"`
	ActorName      *string        `json:"actor_name"`
	ActorEmail     *string        `json:"actor_email"`
	ActorAvatarURL *string        `json:"actor_avatar_url"`
	ActorRole      *string        `json:"actor_role"`
	ProjectID      *string        `json:"project_id"`
	ProjectName    *string        `json:"project_name"`
	TargetType     *string        `json:"target_type"`
	TargetID       *string        `json:"target_id"`
	IPAddress      *string        `json:"ip_address"`
	UserAgent      *string        `json:"user_agent"`
	Metadata       map[string]any `json:"metadata"`
	CreatedAt      time.Time      `json:"created_at"`
}

// ListResponse is the JSON envelope returned by GET /api/admin/audit-logs.
type ListResponse struct {
	AuditLogs  []EntryDTO `json:"audit_logs"`
	NextCursor *string    `json:"next_cursor"`
	HasMore    bool       `json:"has_more"`
	ServerTime time.Time  `json:"server_time"`
}

// NewHandler constructs a Handler for Owner-only audit log inspection.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{
		env:     deps.Env,
		service: deps.Service,
		logger:  deps.Logger,
	}
}

// RegisterRoutes mounts Owner-only audit log endpoints on mux wrapped with
// auth.RequireAuth and auth.RequireOwner middleware.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	requireAuth := auth.RequireAuth(h.env)
	requireOwner := auth.RequireOwner(h.env)
	ownerOnly := func(next http.HandlerFunc) http.Handler {
		return requireAuth(requireOwner(next))
	}

	mux.Handle("GET /api/admin/audit-logs", ownerOnly(h.handleListAuditLogs))
}

// handleListAuditLogs serves GET /api/admin/audit-logs with strict parameter
// validation, UUIDv7 keyset pagination (zero OFFSET), and Cache-Control: no-store.
func (h *Handler) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)

	if h.service == nil {
		security.HandleInternalError(w, r, h.logger, errors.New("audit service is not configured"))
		return
	}

	filter, err := parseListFilter(r)
	if err != nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", err.Error()))
		return
	}

	res, err := h.service.List(r.Context(), filter)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	dtos := make([]EntryDTO, 0, len(res.Entries))
	for _, entry := range res.Entries {
		dtos = append(dtos, toEntryDTO(entry))
	}

	var nextCursor *string
	if res.NextCursor != nil && *res.NextCursor != uuid.Nil {
		s := res.NextCursor.String()
		nextCursor = &s
	}

	writeJSON(w, http.StatusOK, ListResponse{
		AuditLogs:  dtos,
		NextCursor: nextCursor,
		HasMore:    res.HasMore,
		ServerTime: res.ServerTime.UTC(),
	})
}

// parseListFilter parses and validates optional query parameters for
// GET /api/admin/audit-logs.
func parseListFilter(r *http.Request) (audit.ListFilter, error) {
	q := r.URL.Query()
	var filter audit.ListFilter

	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > audit.MaxListLimit {
			return audit.ListFilter{}, errors.New("limit must be an integer between 1 and 100.")
		}
		filter.Limit = parsed
	}

	if rawBefore := strings.TrimSpace(q.Get("before")); rawBefore != "" {
		id, err := uuid.Parse(rawBefore)
		if err != nil || id == uuid.Nil {
			return audit.ListFilter{}, errors.New("before must be a valid UUID.")
		}
		filter.BeforeID = &id
	}

	if rawProject := strings.TrimSpace(q.Get("project_id")); rawProject != "" {
		id, err := uuid.Parse(rawProject)
		if err != nil || id == uuid.Nil {
			return audit.ListFilter{}, errors.New("project_id must be a valid UUID.")
		}
		filter.ProjectID = &id
	}

	if rawActor := strings.TrimSpace(q.Get("actor_id")); rawActor != "" {
		id, err := uuid.Parse(rawActor)
		if err != nil || id == uuid.Nil {
			return audit.ListFilter{}, errors.New("actor_id must be a valid UUID.")
		}
		filter.ActorID = &id
	}

	if rawEventType := strings.TrimSpace(q.Get("event_type")); rawEventType != "" {
		clean, err := audit.ValidateEventTypeFilter(rawEventType)
		if err != nil {
			return audit.ListFilter{}, err
		}
		filter.EventType = clean
	}

	if rawFrom := strings.TrimSpace(q.Get("from")); rawFrom != "" {
		ts, err := parseRFC3339Timestamp(rawFrom)
		if err != nil {
			return audit.ListFilter{}, errors.New("from must be a valid RFC3339 timestamp.")
		}
		filter.From = &ts
	}

	if rawTo := strings.TrimSpace(q.Get("to")); rawTo != "" {
		ts, err := parseRFC3339Timestamp(rawTo)
		if err != nil {
			return audit.ListFilter{}, errors.New("to must be a valid RFC3339 timestamp.")
		}
		filter.To = &ts
	}

	return audit.ValidateListFilter(filter)
}

// parseRFC3339Timestamp parses RFC3339Nano (which also accepts RFC3339) into UTC.
func parseRFC3339Timestamp(raw string) (time.Time, error) {
	ts, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, err
	}
	return ts.UTC(), nil
}

// toEntryDTO converts an audit.Entry domain struct into its UTC JSON DTO.
func toEntryDTO(e audit.Entry) EntryDTO {
	meta := e.Metadata
	if meta == nil {
		meta = map[string]any{}
	}
	return EntryDTO{
		ID:             e.ID.String(),
		EventType:      string(e.EventType),
		ActorID:        uuidPtrToStringPtr(e.ActorID),
		ActorName:      e.ActorName,
		ActorEmail:     e.ActorEmail,
		ActorAvatarURL: e.ActorAvatarURL,
		ActorRole:      e.ActorRole,
		ProjectID:      uuidPtrToStringPtr(e.ProjectID),
		ProjectName:    e.ProjectName,
		TargetType:     e.TargetType,
		TargetID:       uuidPtrToStringPtr(e.TargetID),
		IPAddress:      e.IPAddress,
		UserAgent:      e.UserAgent,
		Metadata:       meta,
		CreatedAt:      e.CreatedAt.UTC(),
	}
}

func uuidPtrToStringPtr(id *uuid.UUID) *string {
	if id == nil || *id == uuid.Nil {
		return nil
	}
	s := id.String()
	return &s
}

func (h *Handler) writeDomainError(w http.ResponseWriter, r *http.Request, err error) {
	var valErr audit.ValidationError
	if errors.As(err, &valErr) {
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", valErr.Message))
		return
	}
	security.HandleInternalError(w, r, h.logger, err)
}

func setNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
