package security

import (
	"net/http"

	"reqora/backend/internal/config"
)

const (
	apiCSP               = "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
	apiPermissionsPolicy = "accelerometer=(), autoplay=(), camera=(), display-capture=(), geolocation=(), gyroscope=(), magnetometer=(), microphone=(), payment=(), usb=()"
	apiHSTS              = "max-age=31536000; includeSubDomains"
)

// Chain wraps h with middlewares in outer-to-inner execution order so
// middlewares[0] runs first on every request.
func Chain(h http.Handler, middlewares ...func(http.Handler) http.Handler) http.Handler {
	wrapped := h
	for i := len(middlewares) - 1; i >= 0; i-- {
		if middlewares[i] != nil {
			wrapped = middlewares[i](wrapped)
		}
	}
	return wrapped
}

// HeadersMiddleware applies strict API security, anti-indexing, and no-store
// cache headers to every HTTP response before downstream handlers run.
// Strict-Transport-Security is emitted exclusively in production so local HTTP
// development is never pinned to HTTPS.
func HeadersMiddleware(env config.Env) func(http.Handler) http.Handler {
	emitHSTS := env == config.EnvProduction
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Content-Security-Policy", apiCSP)
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
			h.Set("Permissions-Policy", apiPermissionsPolicy)
			h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
			h.Set("Cache-Control", "no-store")
			if emitHSTS {
				h.Set("Strict-Transport-Security", apiHSTS)
			}

			next.ServeHTTP(w, r)
		})
	}
}
