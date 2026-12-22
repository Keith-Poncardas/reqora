// Package securitysuite_test provides Reqora's dedicated OWASP Top 10 / ASVS
// security verification suite covering both offline configuration/static
// security invariants and full-stack PostgreSQL + HTTP + WebSocket tests.
package securitysuite_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reqora/backend/internal/config"
)

// baseProductionEnv returns a valid APP_ENV=production environment map that
// individual security tests mutate to verify each fail-fast production guard.
func baseProductionEnv() map[string]string {
	return map[string]string{
		"APP_ENV":                "production",
		"DATABASE_URL":           "postgres://reqora_app:secret@ep-demo-pooler.us-east-2.aws.neon.tech/neondb?sslmode=require",
		"ALLOWED_ORIGINS":        "https://reqora.example.com",
		"GOOGLE_CLIENT_ID":       "prod-google-client-id.apps.googleusercontent.com",
		"GOOGLE_CLIENT_SECRET":   "prod-google-client-secret",
		"GOOGLE_REDIRECT_URL":    "https://reqora.example.com/api/auth/google/callback",
		"OAUTH_STATE_SECRET":     "0123456789abcdef0123456789abcdef0123456789abcdef",
		"OWNER_EMAIL":            "owner@reqora.example.com",
		"TURNSTILE_SITE_KEY":     "0x4AAAAAAABBBBBBBBBBBBBB",
		"TURNSTILE_SECRET_KEY":   "0x4AAAAAAACCCCCCCCCCCCCC",
		"TURNSTILE_VERIFY_URL":   "https://challenges.cloudflare.com/turnstile/v0/siteverify",
		"APP_PUBLIC_URL":         "https://reqora.example.com",
		"WS_PUBLIC_URL":          "wss://reqora-api.onrender.com/api/ws",
		"SMTP_HOST":              "smtp-relay.brevo.com",
		"SMTP_PORT":              "587",
		"SMTP_USER":              "smtp-user",
		"SMTP_PASS":              "smtp-pass",
		"SMTP_FROM":              "noreply@reqora.example.com",
		"SMTP_TLS_MODE":          "starttls",
		"ENABLE_TEST_OAUTH_STUB": "false",
	}
}

func mapLookup(env map[string]string) func(string) string {
	return func(k string) string {
		return env[k]
	}
}

// TestProductionConfigSecurityInvariants verifies that APP_ENV=production
// refuses unsafe settings such as enabling the CI OAuth stub, using dummy
// Turnstile keys, plaintext DB/SMTP connections, or non-HTTPS origins/URLs.
func TestProductionConfigSecurityInvariants(t *testing.T) {
	// Baseline production config must load cleanly and never retain any stub secret.
	baseline := baseProductionEnv()
	baseline["TEST_OAUTH_STUB_SECRET"] = "stray-secret-that-must-be-stripped"
	cfg, err := config.LoadAPI(mapLookup(baseline))
	if err != nil {
		t.Fatalf("expected valid baseline production config, got error: %v", err)
	}
	if cfg.Auth.EnableTestOAuthStub {
		t.Fatal("expected EnableTestOAuthStub to be false in production")
	}
	if cfg.Auth.TestOAuthStubSecret != "" {
		t.Fatal("expected TestOAuthStubSecret to be cleared in production")
	}

	cases := []struct {
		name      string
		mutate    func(env map[string]string)
		wantInErr string
	}{
		{
			name: "rejects ENABLE_TEST_OAUTH_STUB=true in production",
			mutate: func(env map[string]string) {
				env["ENABLE_TEST_OAUTH_STUB"] = "true"
				env["TEST_OAUTH_STUB_SECRET"] = "super-secret-stub-value-12345"
			},
			wantInErr: "ENABLE_TEST_OAUTH_STUB",
		},
		{
			name: "rejects sslmode=disable in production DATABASE_URL",
			mutate: func(env map[string]string) {
				env["DATABASE_URL"] = "postgres://reqora_app:secret@ep-demo-pooler.neon.tech/neondb?sslmode=disable"
			},
			wantInErr: "sslmode",
		},
		{
			name: "rejects Cloudflare dummy Turnstile site key in production",
			mutate: func(env map[string]string) {
				env["TURNSTILE_SITE_KEY"] = config.CloudflareDummyTurnstileSiteKey
			},
			wantInErr: "TURNSTILE_SITE_KEY",
		},
		{
			name: "rejects Cloudflare dummy Turnstile secret key in production",
			mutate: func(env map[string]string) {
				env["TURNSTILE_SECRET_KEY"] = config.CloudflareDummyTurnstileSecretKey
			},
			wantInErr: "TURNSTILE_SECRET_KEY",
		},
		{
			name: "rejects non-HTTPS TURNSTILE_VERIFY_URL in production",
			mutate: func(env map[string]string) {
				env["TURNSTILE_VERIFY_URL"] = "http://127.0.0.1:18081/siteverify"
			},
			wantInErr: "TURNSTILE_VERIFY_URL",
		},
		{
			name: "rejects SMTP_TLS_MODE=none in production",
			mutate: func(env map[string]string) {
				env["SMTP_TLS_MODE"] = "none"
			},
			wantInErr: "SMTP_TLS_MODE",
		},
		{
			name: "rejects non-HTTPS ALLOWED_ORIGINS in production",
			mutate: func(env map[string]string) {
				env["ALLOWED_ORIGINS"] = "http://reqora.example.com"
			},
			wantInErr: "ALLOWED_ORIGINS",
		},
		{
			name: "rejects non-HTTPS GOOGLE_REDIRECT_URL in production",
			mutate: func(env map[string]string) {
				env["GOOGLE_REDIRECT_URL"] = "http://reqora.example.com/api/auth/google/callback"
			},
			wantInErr: "GOOGLE_REDIRECT_URL",
		},
		{
			name: "rejects non-WSS WS_PUBLIC_URL in production",
			mutate: func(env map[string]string) {
				env["WS_PUBLIC_URL"] = "ws://reqora-api.onrender.com/api/ws"
			},
			wantInErr: "WS_PUBLIC_URL",
		},
		{
			name: "rejects non-HTTPS APP_PUBLIC_URL in production",
			mutate: func(env map[string]string) {
				env["APP_PUBLIC_URL"] = "http://reqora.example.com"
			},
			wantInErr: "APP_PUBLIC_URL",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := baseProductionEnv()
			tc.mutate(env)
			if _, err := config.LoadAPI(mapLookup(env)); err == nil {
				t.Fatalf("expected config.LoadAPI to reject %s, got nil error", tc.name)
			} else if !strings.Contains(err.Error(), tc.wantInErr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantInErr, err.Error())
			}
		})
	}
}

// TestStaticFrontendSecurityConfiguration verifies that Reqora's static
// anti-crawling robots.txt and Vercel HTTP security/CSP headers remain intact.
func TestStaticFrontendSecurityConfiguration(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")

	// 1. Verify robots.txt strictly disallows all crawlers.
	robotsBytes, err := os.ReadFile(filepath.Join(repoRoot, "frontend", "static", "robots.txt"))
	if err != nil {
		t.Fatalf("read frontend/static/robots.txt: %v", err)
	}
	robots := string(robotsBytes)
	if !strings.Contains(robots, "User-agent: *") || !strings.Contains(robots, "Disallow: /") {
		t.Fatalf("expected robots.txt to disallow all crawlers, got:\n%s", robots)
	}

	// 2. Verify frontend/vercel.json enforces strict CSP and enterprise security headers.
	vercelBytes, err := os.ReadFile(filepath.Join(repoRoot, "frontend", "vercel.json"))
	if err != nil {
		t.Fatalf("read frontend/vercel.json: %v", err)
	}
	var vercelCfg struct {
		Headers []struct {
			Source  string `json:"source"`
			Headers []struct {
				Key   string `json:"key"`
				Value string `json:"value"`
			} `json:"headers"`
		} `json:"headers"`
	}
	if err := json.Unmarshal(vercelBytes, &vercelCfg); err != nil {
		t.Fatalf("parse frontend/vercel.json: %v", err)
	}

	gotHeaders := map[string]string{}
	for _, rule := range vercelCfg.Headers {
		for _, h := range rule.Headers {
			gotHeaders[strings.ToLower(h.Key)] = h.Value
		}
	}

	csp := gotHeaders["content-security-policy"]
	if csp == "" {
		t.Fatal("frontend/vercel.json missing Content-Security-Policy header")
	}
	// Ensure script-src never permits unsafe-inline or unsafe-eval.
	var scriptSrc string
	for _, part := range strings.Split(csp, ";") {
		trimmed := strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(trimmed), "script-src ") {
			scriptSrc = trimmed
			break
		}
	}
	if scriptSrc == "" {
		t.Fatalf("CSP missing script-src directive: %s", csp)
	}
	if strings.Contains(scriptSrc, "unsafe-inline") || strings.Contains(scriptSrc, "unsafe-eval") {
		t.Fatalf("CSP script-src must not permit unsafe-inline or unsafe-eval: %s", scriptSrc)
	}
	if !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "object-src 'none'") {
		t.Fatalf("CSP missing frame-ancestors 'none' or object-src 'none': %s", csp)
	}

	requiredExact := map[string]string{
		"x-content-type-options": "nosniff",
		"x-frame-options":        "DENY",
		"referrer-policy":        "strict-origin-when-cross-origin",
		"x-robots-tag":           "noindex, nofollow, noarchive",
	}
	for k, want := range requiredExact {
		if got := gotHeaders[k]; got != want {
			t.Fatalf("vercel.json header %q = %q, want %q", k, got, want)
		}
	}
	if !strings.Contains(gotHeaders["strict-transport-security"], "max-age=") {
		t.Fatalf("vercel.json missing HSTS max-age: %q", gotHeaders["strict-transport-security"])
	}
	if gotHeaders["permissions-policy"] == "" {
		t.Fatal("vercel.json missing Permissions-Policy header")
	}
}
