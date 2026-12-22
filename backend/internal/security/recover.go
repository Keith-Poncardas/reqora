package security

import (
	"fmt"
	"log/slog"
	"net/http"
)

// commitTracker wraps an http.ResponseWriter to detect whether response
// headers have already been written before a panic occurred.
type commitTracker struct {
	http.ResponseWriter
	wroteHeader bool
}

// WriteHeader records that response headers have been committed.
func (c *commitTracker) WriteHeader(statusCode int) {
	c.wroteHeader = true
	c.ResponseWriter.WriteHeader(statusCode)
}

// Write records header commitment and delegates body writes to the underlying
// ResponseWriter.
func (c *commitTracker) Write(p []byte) (int, error) {
	c.wroteHeader = true
	return c.ResponseWriter.Write(p)
}

// Unwrap returns the underlying http.ResponseWriter so http.ResponseController
// can access optional interfaces such as Flusher or Hijacker.
func (c *commitTracker) Unwrap() http.ResponseWriter {
	return c.ResponseWriter
}

// RecoverMiddleware intercepts panics in downstream middleware or handlers,
// logs a sanitized structured error server-side, and writes a generic HTTP 500
// JSON error if response headers have not yet been committed.
func RecoverMiddleware(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tracker := &commitTracker{ResponseWriter: w}
			defer func() {
				if rec := recover(); rec != nil {
					if log != nil {
						log.Error("http handler panic recovered",
							"method", r.Method,
							"path", r.URL.Path,
							"panic", redactErrorString(fmt.Sprint(rec)),
						)
					}
					if !tracker.wroteHeader {
						WriteAPIError(tracker, ErrInternal)
					}
				}
			}()

			next.ServeHTTP(tracker, r)
		})
	}
}
