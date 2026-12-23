// Package httpserver wires the Reqora HTTP API server, request logging,
// graceful shutdown lifecycle, and core infrastructure endpoints.
package httpserver

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"reqora/backend/internal/database"
)

// healthResponse is the sanitized JSON payload returned by GET /api/healthz.
type healthResponse struct {
	Status   string `json:"status"`
	Database string `json:"database"`
}

// errorResponse is the sanitized JSON error payload for infrastructure handlers.
type errorResponse struct {
	Error string `json:"error"`
}

// newHealthHandler returns an http.HandlerFunc serving GET and HEAD requests
// on /api/healthz. It verifies database reachability within timeout, disables
// HTTP caching so cold-start readiness probes never receive stale results, and
// never exposes raw database errors, hostnames, or version metadata in HTTP responses.
func newHealthHandler(checker database.HealthChecker, timeout time.Duration, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"}, false)
			return
		}

		headOnly := r.Method == http.MethodHead
		if err := database.CheckHealth(r.Context(), checker, timeout); err != nil {
			if log != nil {
				log.Warn("database health check failed", "component", "database", "error", err.Error())
			}
			writeJSON(w, http.StatusServiceUnavailable, healthResponse{
				Status:   "degraded",
				Database: "unavailable",
			}, headOnly)
			return
		}

		writeJSON(w, http.StatusOK, healthResponse{
			Status:   "ok",
			Database: "ok",
		}, headOnly)
	}
}

// writeJSON serializes payload as JSON with the given HTTP status code. When
// headOnly is true, headers and status code are written without a response body.
func writeJSON(w http.ResponseWriter, status int, payload any, headOnly bool) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if headOnly {
		return
	}
	_ = json.NewEncoder(w).Encode(payload)
}
