package audit

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/logger"
)

const defaultBestEffortTimeout = 2 * time.Second

// RecordedHook is invoked after an audit event has been successfully persisted.
type RecordedHook func(ctx context.Context, event Event)

// Service wraps an append-only Recorder (and optional read-only Reader) with
// structured error logging, bounded-timeout best-effort recording for HTTP
// security middleware, and post-persist hooks for anomaly monitoring.
type Service struct {
	recorder          Recorder
	reader            Reader
	log               *slog.Logger
	bestEffortTimeout time.Duration

	mu    sync.RWMutex
	hooks []RecordedHook
}

// NewService creates an audit Service backed by recorder. A nil recorder is
// permitted for isolated unit tests that do not require database persistence.
// If recorder also implements Reader, Service automatically exposes List().
func NewService(recorder Recorder, log *slog.Logger) *Service {
	var reader Reader
	if r, ok := recorder.(Reader); ok {
		reader = r
	}
	return &Service{
		recorder:          recorder,
		reader:            reader,
		log:               log,
		bestEffortTimeout: defaultBestEffortTimeout,
	}
}

// SetReader attaches or overrides the read-only Reader used by List().
func (s *Service) SetReader(reader Reader) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.reader = reader
	s.mu.Unlock()
}

// AddOnRecordedHook registers a post-persist callback invoked whenever Record
// or RecordBestEffort successfully writes an audit event.
func (s *Service) AddOnRecordedHook(fn RecordedHook) {
	if s == nil || fn == nil {
		return
	}
	s.mu.Lock()
	s.hooks = append(s.hooks, fn)
	s.mu.Unlock()
}

// Record persists event synchronously, runs registered post-persist hooks on
// success, and returns any validation or database error to the caller.
func (s *Service) Record(ctx context.Context, event Event) error {
	if s == nil || s.recorder == nil {
		return errors.New("audit recorder is not configured")
	}
	if err := s.recorder.Record(ctx, event); err != nil {
		return err
	}
	s.notifyRecorded(ctx, event)
	return nil
}

// RecordBestEffort appends event using a detached bounded timeout so client
// disconnects do not drop security audit trails, while ensuring transient
// database errors never break or bypass security rejections.
func (s *Service) RecordBestEffort(ctx context.Context, event Event) {
	if s == nil || s.recorder == nil {
		return
	}

	timeout := s.bestEffortTimeout
	if timeout <= 0 {
		timeout = defaultBestEffortTimeout
	}

	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()

	if err := s.recorder.Record(writeCtx, event); err != nil {
		if s.log != nil {
			s.log.Error("failed to persist security audit event",
				"event_type", string(event.EventType),
				"error", logger.RedactDSN(err.Error()),
			)
		}
		return
	}
	s.notifyRecorded(writeCtx, event)
}

// List returns a validated, UUIDv7 keyset-paginated page of audit log entries
// for the Owner Audit Log viewer.
func (s *Service) List(ctx context.Context, filter ListFilter) (ListResult, error) {
	if s == nil {
		return ListResult{}, errors.New("audit service is not configured")
	}
	s.mu.RLock()
	reader := s.reader
	s.mu.RUnlock()
	if reader == nil {
		return ListResult{}, errors.New("audit reader is not configured")
	}
	validated, err := ValidateListFilter(filter)
	if err != nil {
		return ListResult{}, err
	}
	return reader.List(ctx, validated)
}

// notifyRecorded fans out a successfully recorded event to all registered hooks
// using a snapshot slice so hooks can never deadlock Service.mu.
func (s *Service) notifyRecorded(ctx context.Context, event Event) {
	s.mu.RLock()
	if len(s.hooks) == 0 {
		s.mu.RUnlock()
		return
	}
	hooks := make([]RecordedHook, len(s.hooks))
	copy(hooks, s.hooks)
	s.mu.RUnlock()

	for _, fn := range hooks {
		fn(ctx, event)
	}
}

// EventFromRequest builds a sanitized audit Event populated from an HTTP
// request's User-Agent, resolved client IP, optional authenticated actor ID,
// and structured metadata map.
func EventFromRequest(r *http.Request, clientIP *netip.Addr, actorID *uuid.UUID, eventType EventType, metadata map[string]any) Event {
	var ua string
	if r != nil {
		ua = r.UserAgent()
	}
	return Event{
		ActorID:   actorID,
		EventType: eventType,
		IPAddress: clientIP,
		UserAgent: ua,
		Metadata:  metadata,
		CreatedAt: time.Now().UTC(),
	}
}
