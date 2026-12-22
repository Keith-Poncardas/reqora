package auth

import (
	"context"

	"github.com/google/uuid"
)

// authContextKey is an unexported type avoiding context key collisions across
// packages.
type authContextKey uint8

const (
	ctxKeySession authContextKey = iota + 1
	ctxKeyStaleCookie
)

// WithSessionContext stores the verified AuthenticatedSession on ctx for
// downstream handlers and authorization middleware.
func WithSessionContext(ctx context.Context, sess AuthenticatedSession) context.Context {
	return context.WithValue(ctx, ctxKeySession, sess)
}

// SessionFromContext extracts the verified AuthenticatedSession from ctx when
// present.
func SessionFromContext(ctx context.Context) (AuthenticatedSession, bool) {
	if ctx == nil {
		return AuthenticatedSession{}, false
	}
	sess, ok := ctx.Value(ctxKeySession).(AuthenticatedSession)
	if !ok || sess.Session.ID == uuid.Nil || sess.User.ID == uuid.Nil {
		return AuthenticatedSession{}, false
	}
	return sess, true
}

// WithStaleSessionCookie marks ctx as having received an invalid, expired, or
// revoked session cookie so RequireAuth can clear stale browser cookies.
func WithStaleSessionCookie(ctx context.Context) context.Context {
	return context.WithValue(ctx, ctxKeyStaleCookie, true)
}

// HasStaleSessionCookie reports whether an invalid/expired session cookie was
// presented on the request.
func HasStaleSessionCookie(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	stale, _ := ctx.Value(ctxKeyStaleCookie).(bool)
	return stale
}
