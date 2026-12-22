package httpserver_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/config"
	"reqora/backend/internal/httpserver"
	"reqora/backend/internal/security"
)

type okPinger struct{}

func (okPinger) Check(context.Context) error { return nil }

func TestNewAppHandler_WithSessionMiddlewareOrdering(t *testing.T) {
	actorID := uuid.New()
	rawCSRF := "valid-session-csrf-token-value-123"
	csrfHash := security.HashToken(rawCSRF)

	sessionMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c, err := r.Cookie(security.SessionCookieName); err == nil && c.Value == "active-session" {
				ctx := security.WithActorID(r.Context(), actorID)
				ctx = security.WithCSRFHash(ctx, csrfHash)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			next.ServeHTTP(w, r)
		})
	}

	var gotActor uuid.UUID
	app := httpserver.NewAppHandler(httpserver.AppDeps{
		Env: config.EnvTest,
		Security: config.SecurityConfig{
			AllowedOrigins:      []string{"http://localhost:5173"},
			MaxBodyBytes:        65536,
			RateLimitIPPerMin:   600,
			RateLimitIPBurst:    100,
			RateLimitUserPerMin: 600,
			RateLimitUserBurst:  100,
			RateLimitMaxBuckets: 1000,
		},
		HealthChecker:     okPinger{},
		HealthTimeout:     time.Second,
		Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		SessionMiddleware: sessionMW,
		ExtraRoutes: func(mux *http.ServeMux) {
			mux.HandleFunc("POST /api/protected", func(w http.ResponseWriter, r *http.Request) {
				id, ok := security.ActorIDFromContext(r.Context())
				if !ok {
					security.WriteAPIError(w, security.ErrUnauthorized)
					return
				}
				gotActor = id
				w.WriteHeader(http.StatusNoContent)
			})
		},
	})

	// 1. Active session without CSRF token is rejected with 403.
	reqNoCSRF := httptest.NewRequest(http.MethodPost, "/api/protected", nil)
	reqNoCSRF.Header.Set("Origin", "http://localhost:5173")
	reqNoCSRF.AddCookie(&http.Cookie{Name: security.SessionCookieName, Value: "active-session"})
	recNoCSRF := httptest.NewRecorder()
	app.ServeHTTP(recNoCSRF, reqNoCSRF)
	if recNoCSRF.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when active session lacks CSRF header, got %d", recNoCSRF.Code)
	}

	// 2. Active session with valid CSRF token reaches handler with ActorID populated.
	reqOK := httptest.NewRequest(http.MethodPost, "/api/protected", nil)
	reqOK.Header.Set("Origin", "http://localhost:5173")
	reqOK.Header.Set(security.CSRFHeaderName, rawCSRF)
	reqOK.AddCookie(&http.Cookie{Name: security.SessionCookieName, Value: "active-session"})
	recOK := httptest.NewRecorder()
	app.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for authenticated request with valid CSRF, got %d", recOK.Code)
	}
	if gotActor != actorID {
		t.Fatalf("expected ActorID %s in handler, got %s", actorID, gotActor)
	}

	// 3. Stale/expired session cookie passes through CSRF check to auth guard for clean 401.
	reqStale := httptest.NewRequest(http.MethodPost, "/api/protected", nil)
	reqStale.Header.Set("Origin", "http://localhost:5173")
	reqStale.AddCookie(&http.Cookie{Name: security.SessionCookieName, Value: "expired-session"})
	recStale := httptest.NewRecorder()
	app.ServeHTTP(recStale, reqStale)
	if recStale.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for stale/expired session cookie, got %d", recStale.Code)
	}
}
