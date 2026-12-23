package mailer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"reqora/backend/internal/config"
)

func TestGmailAPITransport_BuildRawMIMEAndCRLFInjectionProtection(t *testing.T) {
	tr, err := NewGmailAPITransport(config.SMTPConfig{
		FromAddress:       "owner@gmail.com",
		FromName:          "Reqora",
		GmailClientID:     "client-id",
		GmailClientSecret: "client-secret",
		GmailRefreshToken: "1//0g-refresh-token",
		Timeout:           5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewGmailAPITransport failed: %v", err)
	}

	raw, err := tr.BuildRawMIME(Message{
		To:       "client@example.com",
		Subject:  "Request updated\r\nBcc: evil@attacker.test",
		TextBody: "Plain text update",
		HTMLBody: "<p>HTML update</p>",
	})
	if err != nil {
		t.Fatalf("BuildRawMIME failed: %v", err)
	}

	wire := string(raw)
	if !strings.Contains(wire, "From: \"Reqora\" <owner@gmail.com>") {
		t.Fatalf("expected formatted From header, got:\n%s", wire)
	}
	if !strings.Contains(wire, "To: client@example.com") {
		t.Fatalf("expected To header, got:\n%s", wire)
	}
	if !strings.Contains(wire, "multipart/alternative") || !strings.Contains(wire, "Plain text update") || !strings.Contains(wire, "<p>HTML update</p>") {
		t.Fatalf("expected multipart text+html MIME body, got:\n%s", wire)
	}
	if strings.Contains(wire, "\r\nBcc:") {
		t.Fatalf("expected CRLF header injection stripped, got:\n%s", wire)
	}

	if _, err := tr.BuildRawMIME(Message{To: "bad\r\n@example.com", Subject: "Hi"}); err == nil || IsRetryable(err) {
		t.Fatalf("expected non-retryable error for invalid recipient, got %v", err)
	}
}

func TestGmailAPITransport_TokenCaching401RefreshAndErrorClassification(t *testing.T) {
	var tokenCalls atomic.Int32
	var sendCalls atomic.Int32
	var capturedRaw atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			n := tokenCalls.Add(1)
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "grant_type=refresh_token") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok-" + string(rune('0'+n)),
				"expires_in":   3600,
			})
		case "/send":
			n := sendCalls.Add(1)
			authz := r.Header.Get("Authorization")
			// Simulate cached token revoked on 2nd send -> expect automatic refresh and retry.
			if n == 2 && authz == "Bearer tok-1" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"status":"UNAUTHENTICATED"}}`))
				return
			}
			var payload struct {
				Raw string `json:"raw"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			capturedRaw.Store(payload.Raw)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"msg-123"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	tr, err := NewGmailAPITransport(config.SMTPConfig{
		FromAddress:       "owner@gmail.com",
		FromName:          "Reqora",
		GmailClientID:     "client-id-123",
		GmailClientSecret: "super-secret-oauth-client",
		GmailRefreshToken: "1//0g-super-secret-refresh",
		GmailTokenURL:     srv.URL + "/token",
		GmailSendURL:      srv.URL + "/send",
		Timeout:           5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewGmailAPITransport failed: %v", err)
	}

	// Send #1 acquires tok-1.
	if err := tr.Send(context.Background(), Message{
		To:       "recipient@example.com",
		Subject:  "First email",
		TextBody: "Hello one",
		HTMLBody: "<p>Hello one</p>",
	}); err != nil {
		t.Fatalf("first send failed: %v", err)
	}
	if tokenCalls.Load() != 1 || sendCalls.Load() != 1 {
		t.Fatalf("expected 1 token call and 1 send call, got token=%d send=%d", tokenCalls.Load(), sendCalls.Load())
	}

	// Verify base64url raw payload decodes back to valid MIME.
	rawB64, _ := capturedRaw.Load().(string)
	decoded, err := base64.RawURLEncoding.DecodeString(rawB64)
	if err != nil || !strings.Contains(string(decoded), "Hello one") {
		t.Fatalf("failed to decode base64url raw MIME payload: err=%v", err)
	}

	// Send #2 hits cached tok-1 -> server returns 401 -> refreshes to tok-2 -> succeeds.
	if err := tr.Send(context.Background(), Message{
		To:       "recipient@example.com",
		Subject:  "Second email",
		TextBody: "Hello two",
	}); err != nil {
		t.Fatalf("second send after 401 refresh failed: %v", err)
	}
	if tokenCalls.Load() != 2 || sendCalls.Load() != 3 {
		t.Fatalf("expected 2 token calls and 3 send calls after 401 refresh, got token=%d send=%d", tokenCalls.Load(), sendCalls.Load())
	}
}

func TestGmailAPITransport_InvalidGrantIsPermanentAndRedactsSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`))
	}))
	defer srv.Close()

	tr, err := NewGmailAPITransport(config.SMTPConfig{
		FromAddress:       "owner@gmail.com",
		GmailClientID:     "cid",
		GmailClientSecret: "secret-should-never-appear",
		GmailRefreshToken: "refresh-should-never-appear",
		GmailTokenURL:     srv.URL,
		GmailSendURL:      srv.URL,
		Timeout:           5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewGmailAPITransport failed: %v", err)
	}

	sendErr := tr.Send(context.Background(), Message{
		To:       "recipient@example.com",
		Subject:  "Test",
		TextBody: "Body",
	})
	if sendErr == nil {
		t.Fatal("expected invalid_grant error")
	}
	if IsRetryable(sendErr) {
		t.Fatalf("expected invalid_grant to be non-retryable permanent error, got %v", sendErr)
	}
	if strings.Contains(sendErr.Error(), "secret-should-never-appear") || strings.Contains(sendErr.Error(), "refresh-should-never-appear") {
		t.Fatalf("error string leaked credentials: %q", sendErr.Error())
	}
}
