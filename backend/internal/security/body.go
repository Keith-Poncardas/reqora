package security

import "net/http"

// MaxBodyBytesMiddleware enforces an upper bound of limit bytes on incoming
// request bodies. Requests declaring a larger Content-Length are rejected
// immediately with HTTP 413 Payload Too Large; chunked or streaming bodies are
// wrapped with http.MaxBytesReader so excess bytes fail during read.
func MaxBodyBytesMiddleware(limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limit > 0 {
				if r.ContentLength > limit {
					WriteAPIError(w, ErrPayloadTooLarge)
					return
				}
				if r.Body != nil {
					r.Body = http.MaxBytesReader(w, r.Body, limit)
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
