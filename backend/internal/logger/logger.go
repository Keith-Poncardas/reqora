// Package logger constructs structured JSON loggers backed by Go's standard
// log/slog package with UTC RFC3339 timestamps and helpers to prevent secret
// credential leakage in diagnostic output.
package logger

import (
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
)

// New creates a JSON-formatted *slog.Logger writing to out (defaulting to
// os.Stdout when nil) at the specified level (debug, info, warn, error).
func New(level string, out io.Writer) (*slog.Logger, error) {
	if out == nil {
		out = os.Stdout
	}
	slogLevel, err := parseLevel(level)
	if err != nil {
		return nil, err
	}

	handler := slog.NewJSONHandler(out, &slog.HandlerOptions{
		Level: slogLevel,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey && a.Value.Kind() == slog.KindTime {
				a.Value = slog.TimeValue(a.Value.Time().UTC())
			}
			return a
		},
	})
	return slog.New(handler), nil
}

// RedactDSN strips embedded credentials from PostgreSQL URLs or libpq
// key=value connection strings so connection targets can be logged safely.
func RedactDSN(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://") {
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return "[redacted-dsn]"
		}
		if parsed.User != nil {
			parsed.User = url.User("REDACTED")
		}
		return parsed.String()
	}

	fields := strings.Fields(trimmed)
	for i, f := range fields {
		k, _, ok := strings.Cut(f, "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "password") {
			fields[i] = "password=REDACTED"
		}
	}
	return strings.Join(fields, " ")
}

// parseLevel converts a case-insensitive string level name into a slog.Level.
func parseLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("unsupported log level %q", raw)
	}
}
