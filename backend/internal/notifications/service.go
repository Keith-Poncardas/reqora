package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	stdmail "net/mail"
	"strings"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/chat"
	"reqora/backend/internal/invites"
	"reqora/backend/internal/mailer"
	"reqora/backend/internal/requests"
)

// RealtimePusher decouples notifications from realtime.Hub while supporting
// user-scoped live WebSocket delivery, multi-tab read synchronization, and
// online presence checks for 15-minute offline-only email debouncing.
type RealtimePusher interface {
	IsUserOnline(userID uuid.UUID) bool
	PushNotificationCreated(recipientID uuid.UUID, projectID *uuid.UUID, dto NotificationDTO, unreadCount int)
	PushNotificationRead(recipientID uuid.UUID, notificationID uuid.UUID, readAt time.Time, unreadCount int)
	PushNotificationReadAll(recipientID uuid.UUID, readAt time.Time)
}

// ServiceDeps bundles all runtime dependencies required to construct Service.
type ServiceDeps struct {
	Repo           Repository
	Mailer         mailer.Sender
	Realtime       RealtimePusher
	AppPublicURL   string
	DebounceWindow time.Duration
	Logger         *slog.Logger
	Now            func() time.Time
}

// Service orchestrates persistent in-app notification creation, real-time WS
// delivery, REST tray operations, and provider-agnostic SMTP email dispatching
// with per-user mute enforcement and 15-minute offline-only debouncing.
type Service struct {
	repo           Repository
	mailer         mailer.Sender
	realtime       RealtimePusher
	appPublicURL   string
	debounceWindow time.Duration
	logger         *slog.Logger
	now            func() time.Time
}

// NewService constructs a validated notifications Service.
func NewService(deps ServiceDeps) (*Service, error) {
	if deps.Repo == nil {
		return nil, errors.New("notifications service requires a non-nil Repository")
	}
	window := deps.DebounceWindow
	if window <= 0 {
		window = DefaultDebounceWindow
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &Service{
		repo:           deps.Repo,
		mailer:         deps.Mailer,
		realtime:       deps.Realtime,
		appPublicURL:   strings.TrimRight(strings.TrimSpace(deps.AppPublicURL), "/"),
		debounceWindow: window,
		logger:         deps.Logger,
		now:            nowFn,
	}, nil
}

// List returns keyset-paginated notifications owned by recipientID paired with
// their authoritative unread count.
func (s *Service) List(ctx context.Context, recipientID uuid.UUID, filter ListFilter) (ListResult, error) {
	if filter.Limit <= 0 {
		filter.Limit = DefaultPageLimit
	}
	if filter.Limit > MaxPageLimit {
		return ListResult{}, ValidationError{
			Message: fmt.Sprintf("limit must be between 1 and %d.", MaxPageLimit),
		}
	}
	res, err := s.repo.ListForRecipient(ctx, recipientID, filter, s.now().UTC())
	if err != nil {
		return ListResult{}, err
	}
	return res, nil
}

// UnreadCount returns the recipient's authoritative unread notification count.
func (s *Service) UnreadCount(ctx context.Context, recipientID uuid.UUID) (int, time.Time, error) {
	count, err := s.repo.CountUnread(ctx, recipientID)
	if err != nil {
		return 0, time.Time{}, err
	}
	return count, s.now().UTC(), nil
}

// MarkRead marks a single recipient-owned notification as read and broadcasts
// notification.read to synchronize all open tabs for recipientID.
func (s *Service) MarkRead(ctx context.Context, recipientID, notificationID uuid.UUID) (MarkReadResult, error) {
	now := s.now().UTC()
	res, err := s.repo.MarkRead(ctx, recipientID, notificationID, now)
	if err != nil {
		return MarkReadResult{}, err
	}
	if s.realtime != nil {
		readAt := now
		if res.Notification.ReadAt != nil {
			readAt = res.Notification.ReadAt.UTC()
		}
		s.realtime.PushNotificationRead(recipientID, res.Notification.ID, readAt, res.UnreadCount)
	}
	return res, nil
}

// MarkAllRead marks all unread notifications for recipientID as read and
// broadcasts notification.read_all across open tabs.
func (s *Service) MarkAllRead(ctx context.Context, recipientID uuid.UUID) (MarkAllReadResult, error) {
	now := s.now().UTC()
	res, err := s.repo.MarkAllRead(ctx, recipientID, now)
	if err != nil {
		return MarkAllReadResult{}, err
	}
	if s.realtime != nil {
		s.realtime.PushNotificationReadAll(recipientID, res.ReadAt)
	}
	return res, nil
}

// ClaimEmailDebounce exposes the atomic PostgreSQL debounce throttle for
// downstream modules such as P5-S1 Owner security anomaly alerts.
func (s *Service) ClaimEmailDebounce(ctx context.Context, userID uuid.UUID, scopeKey string, window time.Duration) (bool, error) {
	return s.repo.ClaimEmailDebounce(ctx, userID, scopeKey, window, s.now().UTC())
}

// TestEmailResult summarizes a synchronous Owner-initiated transactional email
// delivery check executed via POST /api/admin/email/test.
type TestEmailResult struct {
	Delivered  bool   `json:"delivered"`
	Transport  string `json:"transport"`
	Recipient  string `json:"recipient"`
	DurationMS int64  `json:"duration_ms"`
}

// SendTestEmail renders a verification email and sends it synchronously using
// the active email transport (Gmail REST API or SMTP) so Owners can verify
// actual end-to-end delivery directly from the deployed runtime.
func (s *Service) SendTestEmail(ctx context.Context, actorName, rawRecipient string) (TestEmailResult, error) {
	recipient := strings.TrimSpace(rawRecipient)
	if recipient == "" || strings.ContainsAny(recipient, "\r\n") {
		return TestEmailResult{}, ValidationError{Message: "A valid recipient email address is required."}
	}
	parsed, err := stdmail.ParseAddress(recipient)
	if err != nil || strings.TrimSpace(parsed.Address) == "" || parsed.Address != recipient {
		return TestEmailResult{}, ValidationError{Message: "A valid recipient email address is required."}
	}

	if s.mailer == nil || !s.mailer.Enabled() {
		return TestEmailResult{
			Delivered: false,
			Transport: "noop",
			Recipient: recipient,
		}, mailer.ErrMailerDisabled
	}

	triggeredBy := fallbackActorName(actorName)
	now := s.now().UTC()
	msg := RenderTransactionalEmail(
		recipient,
		"[Reqora] Transactional Email Verification Test",
		"admin_email_test",
		emailTemplateData{
			RecipientName: triggeredBy,
			Heading:       "Transactional email delivery is working",
			Summary:       fmt.Sprintf("This live test email was triggered by %s at %s via the %s transport.", triggeredBy, now.Format(time.RFC3339), s.mailer.TransportName()),
			DetailLabel:   "Delivery Transport",
			DetailText:    fmt.Sprintf("Transport: %s\nTimestamp (UTC): %s", s.mailer.TransportName(), now.Format(time.RFC3339)),
			ActionLabel:   "Open Reqora",
			ActionURL:     BuildDeepLink(s.appPublicURL, "/", nil),
			SettingsURL:   BuildDeepLink(s.appPublicURL, "/", nil),
		},
	)

	res, sendErr := s.mailer.SendDirect(ctx, msg)
	out := TestEmailResult{
		Delivered:  sendErr == nil,
		Transport:  res.Transport,
		Recipient:  recipient,
		DurationMS: res.Duration.Milliseconds(),
	}
	if sendErr != nil {
		return out, sendErr
	}
	return out, nil
}

// SecurityAlertInput carries sanitized suspicious-activity spike details used
// to notify platform Owners via in-app notification + rate-limited SMTP email.
type SecurityAlertInput struct {
	Category         string
	PrimaryEventType string
	ObservedCount    int
	Threshold        int
	Window           time.Duration
	Cooldown         time.Duration
	SampleIPs        []string
	TriggeredAt      time.Time
}

// NotifySecurityAlert notifies all global Owners about a suspicious-activity
// spike after atomically claiming a PostgreSQL email_debounce_state slot keyed
// by "security:<category>". It returns the count of Owners who claimed the slot
// and received an alert. Critical Owner security alerts bypass routine activity
// mute settings while staying strictly bounded by the debounce cooldown.
func (s *Service) NotifySecurityAlert(ctx context.Context, in SecurityAlertInput) (int, error) {
	owners, err := s.repo.ListOwners(ctx)
	if err != nil {
		return 0, fmt.Errorf("list owner recipients for security alert: %w", err)
	}
	if len(owners) == 0 {
		if s.logger != nil {
			s.logger.Warn("skipping security anomaly alert because no owner account exists yet",
				"category", in.Category,
				"observed_count", in.ObservedCount,
			)
		}
		return 0, nil
	}

	now := s.now().UTC()
	if !in.TriggeredAt.IsZero() {
		now = in.TriggeredAt.UTC()
	}
	cooldown := in.Cooldown
	if cooldown <= 0 {
		cooldown = DefaultDebounceWindow
	}

	categoryLabel := formatSecurityCategoryLabel(in.Category)
	windowLabel := formatWindowLabel(in.Window)
	scopeKey := "security:" + strings.TrimSpace(in.Category)

	ipSummary := "unavailable"
	if len(in.SampleIPs) > 0 {
		ipSummary = strings.Join(in.SampleIPs, ", ")
	}

	title := ClampSingleLine(fmt.Sprintf("Security alert: %s", categoryLabel), MaxTitleRunes)
	body := ClampBody(
		fmt.Sprintf("%d events observed in the last %s (threshold: %d). Recent IPs: %s.",
			in.ObservedCount, windowLabel, in.Threshold, ipSummary),
		MaxBodyRunes,
	)
	detailText := fmt.Sprintf(
		"Category: %s\nObserved: %d events in %s (threshold %d)\nRecent source IPs: %s\nNext alert cooldown: %s",
		categoryLabel,
		in.ObservedCount,
		windowLabel,
		in.Threshold,
		ipSummary,
		formatWindowLabel(cooldown),
	)
	deepLink := buildAuditLogsURL(s.appPublicURL, in.PrimaryEventType)

	notified := 0
	for _, owner := range owners {
		if owner.UserID == uuid.Nil {
			continue
		}

		claimed, claimErr := s.repo.ClaimEmailDebounce(ctx, owner.UserID, scopeKey, cooldown, now)
		if claimErr != nil {
			s.logDispatchError("claim security alert debounce", claimErr)
			continue
		}
		if !claimed {
			continue
		}

		notif, unreadCount, createErr := s.repo.Create(ctx, CreateInput{
			RecipientID: owner.UserID,
			ProjectID:   nil,
			ActorID:     nil,
			Type:        TypeSecurityAlert,
			Title:       title,
			Body:        body,
			EntityType:  nil,
			EntityID:    nil,
		}, now)
		if createErr != nil {
			s.logDispatchError("persist security_alert notification", createErr)
		} else if s.realtime != nil {
			s.realtime.PushNotificationCreated(owner.UserID, nil, notif.ToDTO(), unreadCount)
		}

		if s.mailer != nil && s.mailer.Enabled() && strings.TrimSpace(owner.Email) != "" {
			enqueued := s.mailer.Enqueue(RenderTransactionalEmail(
				owner.Email,
				fmt.Sprintf("[Reqora Security Alert] %s", categoryLabel),
				string(TypeSecurityAlert),
				emailTemplateData{
					RecipientName: owner.FullName,
					Heading:       title,
					Summary:       fmt.Sprintf("Reqora detected %d %s events within %s.", in.ObservedCount, strings.ToLower(categoryLabel), windowLabel),
					DetailLabel:   "Activity Summary",
					DetailText:    detailText,
					ActionLabel:   "Review Audit Logs",
					ActionURL:     deepLink,
					SettingsURL:   BuildDeepLink(s.appPublicURL, "/", nil),
				},
			))
			if !enqueued && s.logger != nil {
				s.logger.Warn("security alert email enqueue rejected",
					"category", string(TypeSecurityAlert),
					"transport", s.mailer.TransportName(),
					"recipient_domain", mailer.RecipientDomain(owner.Email),
				)
			}
		}

		notified++
	}

	return notified, nil
}

// formatSecurityCategoryLabel converts a security anomaly category slug into
// plain-English display copy for notifications and SMTP alert emails.
func formatSecurityCategoryLabel(category string) string {
	switch strings.TrimSpace(category) {
	case "auth_failures":
		return "Repeated authentication failures"
	case "rate_limit_burst":
		return "Rate-limit spike detected"
	case "turnstile_failures":
		return "Repeated Turnstile verification failures"
	case "csrf_origin_failures":
		return "Repeated CSRF, Origin, or WebSocket ticket failures"
	default:
		return "Suspicious security activity"
	}
}

// formatWindowLabel renders a duration as a compact human-readable label.
func formatWindowLabel(d time.Duration) string {
	if d <= 0 {
		return "5m"
	}
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return d.Round(time.Second).String()
}

// NotifyRequestCreated notifies active project Developers and Owners (excluding
// the submitter) via in-app notification + live WebSocket + immediate SMTP email.
func (s *Service) NotifyRequestCreated(ctx context.Context, req requests.Request) {
	recipients, err := s.repo.ListProjectDevelopersAndOwners(ctx, req.ProjectID)
	if err != nil {
		s.logDispatchError("list recipients for request_created", err)
		return
	}
	projectName := s.resolveProjectName(ctx, req.ProjectID)
	actorName := fallbackActorName(req.SubmittedByName)
	typeLabel := formatRequestTypeLabel(string(req.RequestType))

	title := ClampSingleLine(fmt.Sprintf("New %s in %s", typeLabel, projectName), MaxTitleRunes)
	body := ClampBody(fmt.Sprintf("%s submitted \"%s\"", actorName, req.Title), MaxBodyRunes)

	projectID := req.ProjectID
	actorID := req.SubmittedBy
	entityType := EntityRequest
	entityID := req.ID
	deepLink := buildProjectRequestURL(s.appPublicURL, req.ProjectID, req.ID)

	s.dispatchToRecipients(ctx, recipients, &actorID, dispatchSpec{
		ProjectID:  &projectID,
		Type:       TypeRequestCreated,
		Title:      title,
		Body:       body,
		EntityType: &entityType,
		EntityID:   &entityID,
		EmailMode:  emailModeImmediate,
		BuildEmail: func(rec Recipient) mailer.Message {
			return RenderTransactionalEmail(
				rec.Email,
				fmt.Sprintf("[%s] New %s: %s", projectName, typeLabel, req.Title),
				string(TypeRequestCreated),
				emailTemplateData{
					RecipientName: rec.FullName,
					ProjectName:   projectName,
					Heading:       title,
					Summary:       fmt.Sprintf("%s submitted a new %s in %s.", actorName, typeLabel, projectName),
					DetailLabel:   "Request",
					DetailText:    req.Title,
					ActionLabel:   "View Request",
					ActionURL:     deepLink,
					SettingsURL:   BuildDeepLink(s.appPublicURL, "/", nil),
				},
			)
		},
	})
}

// NotifyRequestStatusChanged notifies active project Clients and the original
// submitter (excluding the acting developer/owner) via in-app + live WS +
// immediate SMTP email, including the mandatory decline_reason when declined.
func (s *Service) NotifyRequestStatusChanged(ctx context.Context, req requests.Request, previousStatus requests.RequestStatus, actorID uuid.UUID) {
	recipients, err := s.repo.ListProjectClientsAndSubmitter(ctx, req.ProjectID, req.SubmittedBy)
	if err != nil {
		s.logDispatchError("list recipients for request_status_changed", err)
		return
	}
	projectName := s.resolveProjectName(ctx, req.ProjectID)
	actorName := "A developer"
	if req.StatusUpdatedByName != nil && strings.TrimSpace(*req.StatusUpdatedByName) != "" {
		actorName = strings.TrimSpace(*req.StatusUpdatedByName)
	}
	statusLabel := formatRequestStatusLabel(string(req.Status))
	prevLabel := formatRequestStatusLabel(string(previousStatus))

	title := ClampSingleLine(fmt.Sprintf("Request moved to %s", statusLabel), MaxTitleRunes)
	body := ClampBody(fmt.Sprintf("%s moved \"%s\" from %s to %s.", actorName, req.Title, prevLabel, statusLabel), MaxBodyRunes)

	var detailLabel, detailText string
	if req.Status == requests.StatusDeclined && req.DeclineReason != nil && strings.TrimSpace(*req.DeclineReason) != "" {
		reason := strings.TrimSpace(*req.DeclineReason)
		title = ClampSingleLine(fmt.Sprintf("Request declined in %s", projectName), MaxTitleRunes)
		body = ClampBody(fmt.Sprintf("%s declined \"%s\": %s", actorName, req.Title, reason), MaxBodyRunes)
		detailLabel = "Decline Reason"
		detailText = reason
	}

	projectID := req.ProjectID
	entityType := EntityRequest
	entityID := req.ID
	deepLink := buildProjectRequestURL(s.appPublicURL, req.ProjectID, req.ID)

	s.dispatchToRecipients(ctx, recipients, &actorID, dispatchSpec{
		ProjectID:  &projectID,
		Type:       TypeRequestStatusChanged,
		Title:      title,
		Body:       body,
		EntityType: &entityType,
		EntityID:   &entityID,
		EmailMode:  emailModeImmediate,
		BuildEmail: func(rec Recipient) mailer.Message {
			summary := fmt.Sprintf("%s updated \"%s\" from %s to %s in %s.", actorName, req.Title, prevLabel, statusLabel, projectName)
			if req.Status == requests.StatusDeclined {
				summary = fmt.Sprintf("%s marked \"%s\" as Declined in %s.", actorName, req.Title, projectName)
			}
			return RenderTransactionalEmail(
				rec.Email,
				fmt.Sprintf("[%s] Request %s: %s", projectName, statusLabel, req.Title),
				string(TypeRequestStatusChanged),
				emailTemplateData{
					RecipientName: rec.FullName,
					ProjectName:   projectName,
					Heading:       title,
					Summary:       summary,
					DetailLabel:   detailLabel,
					DetailText:    detailText,
					ActionLabel:   "View Request",
					ActionURL:     deepLink,
					SettingsURL:   BuildDeepLink(s.appPublicURL, "/", nil),
				},
			)
		},
	})
}

// NotifyRequestCommented notifies all active project participants (excluding
// the comment author) via in-app + live WS, and dispatches a 15-minute
// debounced offline-only SMTP email per project.
func (s *Service) NotifyRequestCommented(ctx context.Context, comment requests.RequestComment) {
	recipients, err := s.repo.ListAllProjectParticipants(ctx, comment.ProjectID)
	if err != nil {
		s.logDispatchError("list recipients for request_commented", err)
		return
	}
	projectName := s.resolveProjectName(ctx, comment.ProjectID)
	actorName := fallbackActorName(comment.AuthorName)
	preview := ClampBody(comment.Body, 240)

	title := ClampSingleLine(fmt.Sprintf("New comment in %s", projectName), MaxTitleRunes)
	body := ClampBody(fmt.Sprintf("%s commented: %s", actorName, preview), MaxBodyRunes)

	projectID := comment.ProjectID
	actorID := comment.AuthorID
	entityType := EntityRequest
	entityID := comment.RequestID
	deepLink := buildProjectRequestURL(s.appPublicURL, comment.ProjectID, comment.RequestID)

	s.dispatchToRecipients(ctx, recipients, &actorID, dispatchSpec{
		ProjectID:        &projectID,
		Type:             TypeRequestCommented,
		Title:            title,
		Body:             body,
		EntityType:       &entityType,
		EntityID:         &entityID,
		EmailMode:        emailModeDebouncedOffline,
		DebounceScopeKey: fmt.Sprintf("comment:%s", comment.ProjectID.String()),
		BuildEmail: func(rec Recipient) mailer.Message {
			return RenderTransactionalEmail(
				rec.Email,
				fmt.Sprintf("[%s] New request comment from %s", projectName, actorName),
				string(TypeRequestCommented),
				emailTemplateData{
					RecipientName: rec.FullName,
					ProjectName:   projectName,
					Heading:       fmt.Sprintf("New comment activity in %s", projectName),
					Summary:       fmt.Sprintf("%s left a comment while you were away.", actorName),
					DetailLabel:   "Latest Comment",
					DetailText:    preview,
					ActionLabel:   "View Discussion",
					ActionURL:     deepLink,
					SettingsURL:   BuildDeepLink(s.appPublicURL, "/", nil),
				},
			)
		},
	})
}

// NotifyAccessRequested notifies active project Developers and Owners when a
// client submits a Turnstile-verified project access request.
func (s *Service) NotifyAccessRequested(ctx context.Context, req invites.AccessRequest) {
	recipients, err := s.repo.ListProjectDevelopersAndOwners(ctx, req.ProjectID)
	if err != nil {
		s.logDispatchError("list recipients for access_requested", err)
		return
	}
	projectName := strings.TrimSpace(req.ProjectName)
	if projectName == "" {
		projectName = s.resolveProjectName(ctx, req.ProjectID)
	}
	actorName := fallbackActorName(req.FullName)

	title := ClampSingleLine(fmt.Sprintf("Access request for %s", projectName), MaxTitleRunes)
	body := ClampBody(fmt.Sprintf("%s (%s) requested access to %s.", actorName, req.Email, projectName), MaxBodyRunes)

	projectID := req.ProjectID
	actorID := req.UserID
	entityType := EntityAccessRequest
	entityID := req.ID
	deepLink := buildApprovalsURL(s.appPublicURL)

	s.dispatchToRecipients(ctx, recipients, &actorID, dispatchSpec{
		ProjectID:  &projectID,
		Type:       TypeAccessRequested,
		Title:      title,
		Body:       body,
		EntityType: &entityType,
		EntityID:   &entityID,
		EmailMode:  emailModeImmediate,
		BuildEmail: func(rec Recipient) mailer.Message {
			return RenderTransactionalEmail(
				rec.Email,
				fmt.Sprintf("[%s] New access request from %s", projectName, actorName),
				string(TypeAccessRequested),
				emailTemplateData{
					RecipientName: rec.FullName,
					ProjectName:   projectName,
					Heading:       title,
					Summary:       fmt.Sprintf("%s (%s) is waiting for approval to join %s.", actorName, req.Email, projectName),
					ActionLabel:   "Review Access Requests",
					ActionURL:     deepLink,
					SettingsURL:   BuildDeepLink(s.appPublicURL, "/", nil),
				},
			)
		},
	})
}

// NotifyAccessDecision notifies the requesting client when an Owner or assigned
// Developer approves or declines their project access request.
func (s *Service) NotifyAccessDecision(ctx context.Context, req invites.AccessRequest) {
	rec, found, err := s.repo.GetUserRecipient(ctx, req.UserID)
	if err != nil {
		s.logDispatchError("load recipient for access_decision", err)
		return
	}
	if !found {
		return
	}
	projectName := strings.TrimSpace(req.ProjectName)
	if projectName == "" {
		projectName = s.resolveProjectName(ctx, req.ProjectID)
	}

	projectID := req.ProjectID
	actorID := req.ReviewedBy

	if req.Status == invites.StatusApproved {
		title := ClampSingleLine(fmt.Sprintf("Access approved for %s", projectName), MaxTitleRunes)
		body := ClampBody(fmt.Sprintf("Your access request for %s was approved. You can now view the board and submit requests.", projectName), MaxBodyRunes)
		entityType := EntityProject
		entityID := req.ProjectID
		deepLink := buildProjectURL(s.appPublicURL, req.ProjectID)

		s.dispatchToRecipients(ctx, []Recipient{rec}, actorID, dispatchSpec{
			ProjectID:  &projectID,
			Type:       TypeAccessApproved,
			Title:      title,
			Body:       body,
			EntityType: &entityType,
			EntityID:   &entityID,
			EmailMode:  emailModeImmediate,
			BuildEmail: func(r Recipient) mailer.Message {
				return RenderTransactionalEmail(
					r.Email,
					fmt.Sprintf("[%s] Your access request was approved", projectName),
					string(TypeAccessApproved),
					emailTemplateData{
						RecipientName: r.FullName,
						ProjectName:   projectName,
						Heading:       title,
						Summary:       body,
						ActionLabel:   "Open Project",
						ActionURL:     deepLink,
						SettingsURL:   BuildDeepLink(s.appPublicURL, "/", nil),
					},
				)
			},
		})
		return
	}

	if req.Status == invites.StatusDeclined {
		title := ClampSingleLine(fmt.Sprintf("Access request declined for %s", projectName), MaxTitleRunes)
		body := ClampBody(fmt.Sprintf("Your access request for %s was declined by the project team.", projectName), MaxBodyRunes)
		entityType := EntityAccessRequest
		entityID := req.ID

		s.dispatchToRecipients(ctx, []Recipient{rec}, actorID, dispatchSpec{
			ProjectID:  &projectID,
			Type:       TypeAccessDeclined,
			Title:      title,
			Body:       body,
			EntityType: &entityType,
			EntityID:   &entityID,
			EmailMode:  emailModeImmediate,
			BuildEmail: func(r Recipient) mailer.Message {
				return RenderTransactionalEmail(
					r.Email,
					fmt.Sprintf("[%s] Your access request was declined", projectName),
					string(TypeAccessDeclined),
					emailTemplateData{
						RecipientName: r.FullName,
						ProjectName:   projectName,
						Heading:       title,
						Summary:       body,
						SettingsURL:   BuildDeepLink(s.appPublicURL, "/", nil),
					},
				)
			},
		})
	}
}

// NotifyChatMessage notifies all active project participants (excluding the
// sender) via in-app + live WS, and dispatches a 15-minute debounced
// offline-only SMTP email per project.
func (s *Service) NotifyChatMessage(ctx context.Context, msg chat.ChatMessage) {
	recipients, err := s.repo.ListAllProjectParticipants(ctx, msg.ProjectID)
	if err != nil {
		s.logDispatchError("list recipients for chat_message", err)
		return
	}
	projectName := s.resolveProjectName(ctx, msg.ProjectID)
	actorName := fallbackActorName(msg.SenderName)
	preview := ClampBody(msg.Body, 240)

	title := ClampSingleLine(fmt.Sprintf("New message in %s", projectName), MaxTitleRunes)
	body := ClampBody(fmt.Sprintf("%s: %s", actorName, preview), MaxBodyRunes)

	projectID := msg.ProjectID
	actorID := msg.SenderID
	entityType := EntityChat
	entityID := msg.ID
	deepLink := buildProjectChatURL(s.appPublicURL, msg.ProjectID)

	s.dispatchToRecipients(ctx, recipients, &actorID, dispatchSpec{
		ProjectID:        &projectID,
		Type:             TypeChatMessage,
		Title:            title,
		Body:             body,
		EntityType:       &entityType,
		EntityID:         &entityID,
		EmailMode:        emailModeDebouncedOffline,
		DebounceScopeKey: fmt.Sprintf("chat:%s", msg.ProjectID.String()),
		BuildEmail: func(rec Recipient) mailer.Message {
			return RenderTransactionalEmail(
				rec.Email,
				fmt.Sprintf("[%s] New chat message from %s", projectName, actorName),
				string(TypeChatMessage),
				emailTemplateData{
					RecipientName: rec.FullName,
					ProjectName:   projectName,
					Heading:       fmt.Sprintf("New chat activity in %s", projectName),
					Summary:       fmt.Sprintf("%s sent a message in %s while you were away.", actorName, projectName),
					DetailLabel:   actorName,
					DetailText:    preview,
					ActionLabel:   "Open Project Chat",
					ActionURL:     deepLink,
					SettingsURL:   BuildDeepLink(s.appPublicURL, "/", nil),
				},
			)
		},
	})
}

// NotifyMemberRemoved notifies a user whose active membership in projectID was
// revoked by the Owner via in-app + live WS + immediate SMTP email.
func (s *Service) NotifyMemberRemoved(ctx context.Context, projectID, userID uuid.UUID) {
	rec, found, err := s.repo.GetUserRecipient(ctx, userID)
	if err != nil {
		s.logDispatchError("load recipient for member_removed", err)
		return
	}
	if !found {
		return
	}
	projectName := s.resolveProjectName(ctx, projectID)

	title := ClampSingleLine(fmt.Sprintf("Removed from %s", projectName), MaxTitleRunes)
	body := ClampBody(fmt.Sprintf("Your access to %s has been removed by the project owner.", projectName), MaxBodyRunes)

	pid := projectID
	entityType := EntityProject
	entityID := projectID

	s.dispatchToRecipients(ctx, []Recipient{rec}, nil, dispatchSpec{
		ProjectID:  &pid,
		Type:       TypeMemberRemoved,
		Title:      title,
		Body:       body,
		EntityType: &entityType,
		EntityID:   &entityID,
		EmailMode:  emailModeImmediate,
		BuildEmail: func(r Recipient) mailer.Message {
			return RenderTransactionalEmail(
				r.Email,
				fmt.Sprintf("[%s] Your project access was removed", projectName),
				string(TypeMemberRemoved),
				emailTemplateData{
					RecipientName: r.FullName,
					ProjectName:   projectName,
					Heading:       title,
					Summary:       body,
					SettingsURL:   BuildDeepLink(s.appPublicURL, "/", nil),
				},
			)
		},
	})
}

type emailDeliveryMode int

const (
	emailModeNone emailDeliveryMode = iota
	emailModeImmediate
	emailModeDebouncedOffline
)

type dispatchSpec struct {
	ProjectID        *uuid.UUID
	Type             NotificationType
	Title            string
	Body             string
	EntityType       *EntityType
	EntityID         *uuid.UUID
	EmailMode        emailDeliveryMode
	DebounceScopeKey string
	BuildEmail       func(rec Recipient) mailer.Message
}

// dispatchToRecipients persists one notification per unique recipient (excluding
// actorID), pushes live WS frames via RealtimePusher, and evaluates immediate
// or 15-minute offline-only debounced SMTP delivery.
func (s *Service) dispatchToRecipients(ctx context.Context, recipients []Recipient, actorID *uuid.UUID, spec dispatchSpec) {
	if len(recipients) == 0 {
		return
	}
	now := s.now().UTC()
	seen := make(map[uuid.UUID]struct{}, len(recipients))

	for _, rec := range recipients {
		if rec.UserID == uuid.Nil {
			continue
		}
		if actorID != nil && *actorID != uuid.Nil && rec.UserID == *actorID {
			continue
		}
		if _, dup := seen[rec.UserID]; dup {
			continue
		}
		seen[rec.UserID] = struct{}{}

		notif, unreadCount, err := s.repo.Create(ctx, CreateInput{
			RecipientID: rec.UserID,
			ProjectID:   spec.ProjectID,
			ActorID:     actorID,
			Type:        spec.Type,
			Title:       spec.Title,
			Body:        spec.Body,
			EntityType:  spec.EntityType,
			EntityID:    spec.EntityID,
		}, now)
		if err != nil {
			s.logDispatchError("persist notification", err)
			continue
		}

		if s.realtime != nil {
			s.realtime.PushNotificationCreated(rec.UserID, spec.ProjectID, notif.ToDTO(), unreadCount)
		}

		s.maybeEnqueueEmail(ctx, rec, spec, now)
	}
}

// maybeEnqueueEmail enforces the recipient's mute toggle, online presence check
// (for debounced chat/comment events), and atomic PostgreSQL debounce claim
// before placing an email onto the non-blocking AsyncMailer queue. If enqueueing
// is rejected, any newly claimed debounce slot is released cleanly.
func (s *Service) maybeEnqueueEmail(ctx context.Context, rec Recipient, spec dispatchSpec, now time.Time) {
	if spec.EmailMode == emailModeNone || spec.BuildEmail == nil {
		return
	}
	if s.mailer == nil || !s.mailer.Enabled() {
		if s.logger != nil {
			s.logger.Debug("skipping notification email because mailer is disabled",
				"category", string(spec.Type),
				"recipient_domain", mailer.RecipientDomain(rec.Email),
			)
		}
		return
	}
	if !rec.EmailNotificationsEnabled || strings.TrimSpace(rec.Email) == "" {
		if s.logger != nil {
			s.logger.Debug("skipping notification email due to user preference or missing email",
				"category", string(spec.Type),
				"email_notifications_enabled", rec.EmailNotificationsEnabled,
			)
		}
		return
	}

	claimedDebounce := false
	if spec.EmailMode == emailModeDebouncedOffline {
		if s.realtime != nil && s.realtime.IsUserOnline(rec.UserID) {
			if s.logger != nil {
				s.logger.Debug("skipping offline-debounced notification email because recipient is online",
					"category", string(spec.Type),
					"recipient_domain", mailer.RecipientDomain(rec.Email),
				)
			}
			return
		}
		claimed, err := s.repo.ClaimEmailDebounce(ctx, rec.UserID, spec.DebounceScopeKey, s.debounceWindow, now)
		if err != nil {
			s.logDispatchError("claim email debounce", err)
			return
		}
		if !claimed {
			if s.logger != nil {
				s.logger.Debug("skipping notification email within active debounce window",
					"category", string(spec.Type),
					"recipient_domain", mailer.RecipientDomain(rec.Email),
				)
			}
			return
		}
		claimedDebounce = true
	}

	if !s.mailer.Enqueue(spec.BuildEmail(rec)) {
		if s.logger != nil {
			s.logger.Warn("notification email enqueue rejected",
				"category", string(spec.Type),
				"transport", s.mailer.TransportName(),
				"recipient_domain", mailer.RecipientDomain(rec.Email),
			)
		}
		if claimedDebounce {
			if err := s.repo.ReleaseEmailDebounce(ctx, rec.UserID, spec.DebounceScopeKey, now); err != nil {
				s.logDispatchError("release email debounce after rejected enqueue", err)
			}
		}
	}
}

func (s *Service) resolveProjectName(ctx context.Context, projectID uuid.UUID) string {
	name, err := s.repo.GetProjectName(ctx, projectID)
	if err != nil || strings.TrimSpace(name) == "" {
		return "Project"
	}
	return strings.TrimSpace(name)
}

func (s *Service) logDispatchError(action string, err error) {
	if s.logger != nil {
		s.logger.Warn("notification dispatch step failed", "action", action, "error", err.Error())
	}
}

func fallbackActorName(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "A team member"
	}
	return trimmed
}
