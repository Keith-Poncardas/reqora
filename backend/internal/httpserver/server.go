package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/config"
	"reqora/backend/internal/database"
	"reqora/backend/internal/security"
)

// statusRecorder captures the HTTP response status code for structured request logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

// WriteHeader records statusCode before delegating to the wrapped ResponseWriter.
func (sr *statusRecorder) WriteHeader(statusCode int) {
	sr.status = statusCode
	sr.ResponseWriter.WriteHeader(statusCode)
}

// Unwrap returns the underlying http.ResponseWriter so http.ResponseController
// can access optional interfaces such as Flusher or Hijacker.
func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

// AppDeps bundles the runtime dependencies required to construct the fully
// protected Reqora HTTP API handler stack.
type AppDeps struct {
	Env               config.Env
	Security          config.SecurityConfig
	HealthChecker     database.HealthChecker
	HealthTimeout     time.Duration
	Audit             *audit.Service
	Logger            *slog.Logger
	RateLimiter       *security.RateLimiter
	SessionMiddleware func(http.Handler) http.Handler
	ExtraRoutes       func(mux *http.ServeMux)
}

// NewHandler builds the base HTTP handler with registered routes and structured
// request logging. Prefer NewAppHandler for full production security middleware.
func NewHandler(checker database.HealthChecker, healthTimeout time.Duration, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/healthz", newHealthHandler(checker, healthTimeout, log))
	return withRequestLogging(log, mux)
}

// NewAppHandler constructs the complete Reqora HTTP handler wrapped in the
// defense-in-depth middleware stack (Headers -> Recover -> RequestLogging ->
// RateLimit[IP] -> SessionMiddleware (optional) -> RateLimit[User] ->
// MaxBodyBytes -> Origin -> CSRF -> Mux).
func NewAppHandler(deps AppDeps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/healthz", newHealthHandler(deps.HealthChecker, deps.HealthTimeout, deps.Logger))
	if deps.ExtraRoutes != nil {
		deps.ExtraRoutes(mux)
	}

	limiter := deps.RateLimiter
	if limiter == nil {
		limiter = security.NewRateLimiter(security.RateLimiterConfig{
			MaxEntries:    deps.Security.RateLimitMaxBuckets,
			AuditCooldown: deps.Security.RateLimitAuditCooldown,
		})
	}

	ipPolicy := security.RateLimitPolicy{
		Name:       "global_ip",
		RatePerSec: float64(deps.Security.RateLimitIPPerMin) / 60.0,
		Burst:      deps.Security.RateLimitIPBurst,
		KeyFunc:    security.KeyByIP(deps.Security.TrustedProxyHops),
	}
	userPolicy := security.RateLimitPolicy{
		Name:       "global_user",
		RatePerSec: float64(deps.Security.RateLimitUserPerMin) / 60.0,
		Burst:      deps.Security.RateLimitUserBurst,
		KeyFunc:    security.KeyByUserOnly(),
	}

	csrfMiddleware := security.EnforceCSRFIfSessionPresent(security.SessionCookieName, nil, deps.Security.TrustedProxyHops, deps.Audit, deps.Logger)
	if deps.SessionMiddleware != nil {
		// When SessionMiddleware validates reqora_session up front, enforce
		// X-CSRF-Token strictly whenever a valid session context is bound while
		// allowing stale/expired cookies to reach RequireAuth for a clean 401.
		requireCSRF := security.RequireCSRF(nil, deps.Security.TrustedProxyHops, deps.Audit, deps.Logger)
		csrfMiddleware = func(next http.Handler) http.Handler {
			protected := requireCSRF(next)
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, ok := security.CSRFHashFromContext(r.Context()); ok {
					protected.ServeHTTP(w, r)
					return
				}
				next.ServeHTTP(w, r)
			})
		}
	}

	middlewares := []func(http.Handler) http.Handler{
		security.HeadersMiddleware(deps.Env),
		security.RecoverMiddleware(deps.Logger),
		func(next http.Handler) http.Handler { return withRequestLogging(deps.Logger, next) },
		security.RateLimitMiddleware(limiter, ipPolicy, deps.Security.TrustedProxyHops, deps.Audit, deps.Logger),
	}
	if deps.SessionMiddleware != nil {
		middlewares = append(middlewares, deps.SessionMiddleware)
	}
	middlewares = append(middlewares,
		security.RateLimitMiddleware(limiter, userPolicy, deps.Security.TrustedProxyHops, deps.Audit, deps.Logger),
		security.MaxBodyBytesMiddleware(deps.Security.MaxBodyBytes),
		security.OriginMiddleware(deps.Security.AllowedOrigins, deps.Security.TrustedProxyHops, deps.Audit, deps.Logger),
		csrfMiddleware,
	)

	return security.Chain(mux, middlewares...)
}

// NewServer constructs an *http.Server configured with explicit timeouts to
// mitigate slowloris and hanging-connection resource exhaustion.
func NewServer(cfg config.HTTPConfig, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           handler,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}
}

// Run starts srv and blocks until ctx is canceled or ListenAndServe encounters
// a fatal error. On cancellation, active requests are drained within shutdownTimeout.
func Run(ctx context.Context, srv *http.Server, shutdownTimeout time.Duration, log *slog.Logger) error {
	return RunWithShutdown(ctx, srv, shutdownTimeout, log, nil)
}

// RunWithShutdown starts srv and blocks until ctx is canceled or ListenAndServe
// encounters a fatal error. When ctx is canceled, onShutdown (if non-nil) runs
// first to close long-lived hijacked connections such as WebSockets before
// draining remaining HTTP requests within shutdownTimeout.
func RunWithShutdown(ctx context.Context, srv *http.Server, shutdownTimeout time.Duration, log *slog.Logger, onShutdown func(context.Context)) error {
	errCh := make(chan error, 1)
	go func() {
		if log != nil {
			log.Info("http server listening", "addr", srv.Addr)
		}
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		if log != nil {
			log.Info("shutting down http server", "timeout", shutdownTimeout.String())
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if onShutdown != nil {
			onShutdown(shutdownCtx)
		}
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful http shutdown failed: %w", err)
		}
		return <-errCh
	}
}

// withRequestLogging logs method, URL path (excluding query strings, cookies,
// and headers), HTTP status code, and elapsed milliseconds as structured JSON.
func withRequestLogging(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		if log != nil {
			log.Info("http request completed",
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"duration_ms", time.Since(start).Milliseconds(),
			)
		}
	})
}
