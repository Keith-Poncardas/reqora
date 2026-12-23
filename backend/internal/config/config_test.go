package config

import (
	"strings"
	"testing"
	"time"
)

func mapLookup(values map[string]string) func(string) string {
	return func(key string) string {
		return values[key]
	}
}

func TestLoadAPI_Defaults(t *testing.T) {
	cfg, err := LoadAPI(mapLookup(map[string]string{
		"DATABASE_URL": "postgres://reqora_app:secret@localhost:5432/reqora_dev?sslmode=disable",
	}))
	if err != nil {
		t.Fatalf("expected valid default config, got error: %v", err)
	}

	if cfg.Env != EnvDevelopment {
		t.Fatalf("expected default env %q, got %q", EnvDevelopment, cfg.Env)
	}
	if cfg.LogLevel != "info" {
		t.Fatalf("expected default log level info, got %q", cfg.LogLevel)
	}
	if cfg.HTTP.Port != 8080 {
		t.Fatalf("expected default port 8080, got %d", cfg.HTTP.Port)
	}
	if cfg.DB.MinConns != 0 || cfg.DB.MaxConns != 8 {
		t.Fatalf("expected Neon defaults MinConns=0 MaxConns=8, got MinConns=%d MaxConns=%d", cfg.DB.MinConns, cfg.DB.MaxConns)
	}
	if cfg.DB.MaxConnIdleTime != 2*time.Minute || cfg.DB.MaxConnLifetime != 30*time.Minute {
		t.Fatalf("unexpected idle/lifetime defaults: %v / %v", cfg.DB.MaxConnIdleTime, cfg.DB.MaxConnLifetime)
	}
	if cfg.DB.QueryExecMode != QueryExecModeCacheDescribe {
		t.Fatalf("expected default query exec mode %q, got %q", QueryExecModeCacheDescribe, cfg.DB.QueryExecMode)
	}
	if len(cfg.Security.AllowedOrigins) != 2 || cfg.Security.AllowedOrigins[0] != "http://localhost:5173" || cfg.Security.AllowedOrigins[1] != "http://localhost:8080" {
		t.Fatalf("unexpected default allowed origins: %v", cfg.Security.AllowedOrigins)
	}
	if cfg.Security.TrustedProxyHops != 1 {
		t.Fatalf("expected default TrustedProxyHops=1, got %d", cfg.Security.TrustedProxyHops)
	}
	if cfg.Security.MaxBodyBytes != 65536 {
		t.Fatalf("expected default MaxBodyBytes=65536, got %d", cfg.Security.MaxBodyBytes)
	}
	if cfg.Security.RateLimitIPPerMin != 120 || cfg.Security.RateLimitIPBurst != 30 {
		t.Fatalf("unexpected default IP rate limits: %d/%d", cfg.Security.RateLimitIPPerMin, cfg.Security.RateLimitIPBurst)
	}
	if cfg.Security.RateLimitUserPerMin != 180 || cfg.Security.RateLimitUserBurst != 45 {
		t.Fatalf("unexpected default user rate limits: %d/%d", cfg.Security.RateLimitUserPerMin, cfg.Security.RateLimitUserBurst)
	}
	if cfg.Security.RateLimitMaxBuckets != 10000 || cfg.Security.RateLimitAuditCooldown != 30*time.Second {
		t.Fatalf("unexpected default bucket cap/cooldown: %d / %v", cfg.Security.RateLimitMaxBuckets, cfg.Security.RateLimitAuditCooldown)
	}
	if cfg.Auth.GoogleRedirectURL != "http://localhost:5173/api/auth/google/callback" {
		t.Fatalf("unexpected default redirect URL: %q", cfg.Auth.GoogleRedirectURL)
	}
	if cfg.Auth.SessionAbsoluteTTL != 168*time.Hour || cfg.Auth.SessionIdleTTL != 24*time.Hour || cfg.Auth.SessionLastSeenUpdateInterval != 5*time.Minute {
		t.Fatalf("unexpected default session TTLs: abs=%v idle=%v touch=%v", cfg.Auth.SessionAbsoluteTTL, cfg.Auth.SessionIdleTTL, cfg.Auth.SessionLastSeenUpdateInterval)
	}
	if cfg.Auth.RateLimitAuthIPPerMin != 20 || cfg.Auth.RateLimitAuthIPBurst != 10 {
		t.Fatalf("unexpected default auth rate limits: %d/%d", cfg.Auth.RateLimitAuthIPPerMin, cfg.Auth.RateLimitAuthIPBurst)
	}
	if cfg.Auth.EnableTestOAuthStub {
		t.Fatal("expected EnableTestOAuthStub default false")
	}
	if cfg.Turnstile.SiteKey != CloudflareDummyTurnstileSiteKey || cfg.Turnstile.SecretKey != CloudflareDummyTurnstileSecretKey {
		t.Fatalf("expected dev dummy Turnstile defaults, got site=%q", cfg.Turnstile.SiteKey)
	}
	if cfg.Turnstile.VerifyURL != DefaultTurnstileVerifyURL {
		t.Fatalf("unexpected Turnstile verify URL: %q", cfg.Turnstile.VerifyURL)
	}
	if cfg.Turnstile.RateLimitInviteIPPerMin != 30 || cfg.Turnstile.RateLimitInviteIPBurst != 10 {
		t.Fatalf("unexpected default invite rate limits: %d/%d", cfg.Turnstile.RateLimitInviteIPPerMin, cfg.Turnstile.RateLimitInviteIPBurst)
	}
}

func validProdEnv(overrides map[string]string) map[string]string {
	m := map[string]string{
		"APP_ENV":              "production",
		"DATABASE_URL":         "postgres://reqora_app:secret@ep-demo-pooler.aws.neon.tech/neondb?sslmode=require",
		"ALLOWED_ORIGINS":      "https://reqora.example.com, https://app.reqora.example.com:443",
		"GOOGLE_CLIENT_ID":     "1234567890-test.apps.googleusercontent.com",
		"GOOGLE_CLIENT_SECRET": "google-client-secret-value",
		"GOOGLE_REDIRECT_URL":  "https://reqora.example.com/api/auth/google/callback",
		"OAUTH_STATE_SECRET":   "0123456789abcdef0123456789abcdef",
		"OWNER_EMAIL":          "Owner@Reqora.Example.com",
		"TURNSTILE_SITE_KEY":   "0x4AAAAAAAprodSiteKeyExample",
		"TURNSTILE_SECRET_KEY": "0x4AAAAAAAprodSecretKeyExample",
	}
	for k, v := range overrides {
		m[k] = v
	}
	return m
}

func TestLoadAPI_ProductionEnforcesTLS(t *testing.T) {
	cases := []struct {
		name    string
		dsn     string
		wantErr bool
	}{
		{
			name:    "rejects missing sslmode",
			dsn:     "postgres://reqora_app:supersecret@ep-demo-pooler.us-east-2.aws.neon.tech/neondb",
			wantErr: true,
		},
		{
			name:    "rejects sslmode=disable",
			dsn:     "postgres://reqora_app:supersecret@ep-demo-pooler.us-east-2.aws.neon.tech/neondb?sslmode=disable",
			wantErr: true,
		},
		{
			name:    "rejects sslmode=prefer",
			dsn:     "postgres://reqora_app:supersecret@ep-demo-pooler.us-east-2.aws.neon.tech/neondb?sslmode=prefer",
			wantErr: true,
		},
		{
			name:    "accepts sslmode=require",
			dsn:     "postgres://reqora_app:supersecret@ep-demo-pooler.us-east-2.aws.neon.tech/neondb?sslmode=require",
			wantErr: false,
		},
		{
			name:    "accepts sslmode=verify-full",
			dsn:     "postgresql://reqora_app:supersecret@ep-demo-pooler.us-east-2.aws.neon.tech/neondb?sslmode=verify-full",
			wantErr: false,
		},
		{
			name:    "accepts keyword-value sslmode=verify-ca",
			dsn:     "host=ep-demo-pooler.aws.neon.tech dbname=neondb user=reqora_app password=supersecret sslmode=verify-ca",
			wantErr: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadAPI(mapLookup(validProdEnv(map[string]string{
				"DATABASE_URL": tc.dsn,
			})))
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected no error for %s, got %v", tc.name, err)
			}
			if err != nil && strings.Contains(err.Error(), "supersecret") {
				t.Fatalf("error leaked database password: %v", err)
			}
		})
	}
}

func TestLoadAPI_ValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{
			name: "missing DATABASE_URL",
			env:  map[string]string{},
		},
		{
			name: "invalid APP_ENV",
			env: map[string]string{
				"APP_ENV":      "staging",
				"DATABASE_URL": "postgres://u:p@localhost:5432/db?sslmode=disable",
			},
		},
		{
			name: "min conns greater than max conns",
			env: map[string]string{
				"DATABASE_URL": "postgres://u:p@localhost:5432/db?sslmode=disable",
				"DB_MAX_CONNS": "4",
				"DB_MIN_CONNS": "5",
			},
		},
		{
			name: "invalid port",
			env: map[string]string{
				"DATABASE_URL": "postgres://u:p@localhost:5432/db?sslmode=disable",
				"PORT":         "70000",
			},
		},
		{
			name: "invalid query exec mode",
			env: map[string]string{
				"DATABASE_URL":       "postgres://u:p@localhost:5432/db?sslmode=disable",
				"DB_QUERY_EXEC_MODE": "cache_statement",
			},
		},
		{
			name: "non-positive duration",
			env: map[string]string{
				"DATABASE_URL":      "postgres://u:p@localhost:5432/db?sslmode=disable",
				"DB_HEALTH_TIMEOUT": "-1s",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadAPI(mapLookup(tc.env)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestLoadMigrate_SeparationAndTLS(t *testing.T) {
	if _, err := LoadMigrate(mapLookup(map[string]string{
		"DATABASE_URL": "postgres://reqora_app:secret@localhost:5432/db?sslmode=disable",
	})); err == nil {
		t.Fatal("expected LoadMigrate to require DATABASE_MIGRATION_URL and ignore DATABASE_URL")
	}

	if _, err := LoadMigrate(mapLookup(map[string]string{
		"APP_ENV":                "production",
		"DATABASE_MIGRATION_URL": "postgres://owner:secret@ep-direct.aws.neon.tech/neondb?sslmode=disable",
	})); err == nil {
		t.Fatal("expected LoadMigrate to reject non-TLS DATABASE_MIGRATION_URL in production")
	}

	cfg, err := LoadMigrate(mapLookup(map[string]string{
		"APP_ENV":                "production",
		"DATABASE_MIGRATION_URL": "postgres://owner:secret@ep-direct.aws.neon.tech/neondb?sslmode=require",
	}))
	if err != nil {
		t.Fatalf("expected valid production migrate config, got %v", err)
	}
	if cfg.Env != EnvProduction {
		t.Fatalf("expected env production, got %q", cfg.Env)
	}
}

func TestAPIConfig_SafeSummaryRedactsSecrets(t *testing.T) {
	cfg, err := LoadAPI(mapLookup(map[string]string{
		"DATABASE_URL":           "postgres://reqora_app:topsecretpassword@localhost:5432/reqora_dev?sslmode=disable",
		"GOOGLE_CLIENT_ID":       "client-id-123",
		"GOOGLE_CLIENT_SECRET":   "super-google-secret",
		"OAUTH_STATE_SECRET":     "super-oauth-state-secret-32-chars-minimum",
		"ENABLE_TEST_OAUTH_STUB": "true",
		"TEST_OAUTH_STUB_SECRET": "super-stub-secret-value",
		"TURNSTILE_SITE_KEY":     "0x4AAA-site-key",
		"TURNSTILE_SECRET_KEY":   "super-turnstile-secret-value",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	summary := cfg.SafeSummary()
	for k, v := range summary {
		lowerKey := strings.ToLower(k)
		if strings.Contains(lowerKey, "url") || strings.Contains(lowerKey, "pass") || strings.Contains(lowerKey, "secret") {
			t.Fatalf("SafeSummary must not expose credential keys, found %q", k)
		}
		if s, ok := v.(string); ok {
			for _, forbidden := range []string{"topsecretpassword", "super-google-secret", "super-oauth-state-secret", "super-stub-secret", "super-turnstile-secret"} {
				if strings.Contains(s, forbidden) {
					t.Fatalf("SafeSummary leaked secret value in key %q", k)
				}
			}
		}
	}
	if _, ok := summary["allowed_origins"]; !ok {
		t.Fatal("SafeSummary missing allowed_origins")
	}
	if _, ok := summary["max_body_bytes"]; !ok {
		t.Fatal("SafeSummary missing max_body_bytes")
	}
	if summary["google_oauth_configured"] != true {
		t.Fatalf("expected google_oauth_configured=true, got %v", summary["google_oauth_configured"])
	}
}

func TestLoadAPI_SecurityOriginsAndBounds(t *testing.T) {
	cfg, err := LoadAPI(mapLookup(validProdEnv(nil)))
	if err != nil {
		t.Fatalf("expected valid production security config, got %v", err)
	}
	if len(cfg.Security.AllowedOrigins) != 2 || cfg.Security.AllowedOrigins[1] != "https://app.reqora.example.com" {
		t.Fatalf("expected default port 443 normalized away, got %v", cfg.Security.AllowedOrigins)
	}
	if cfg.Auth.OwnerEmail != "owner@reqora.example.com" {
		t.Fatalf("expected normalized lowercase OWNER_EMAIL, got %q", cfg.Auth.OwnerEmail)
	}

	invalidCases := []struct {
		name      string
		overrides map[string]string
	}{
		{name: "missing ALLOWED_ORIGINS in production", overrides: map[string]string{"ALLOWED_ORIGINS": ""}},
		{name: "http origin in production", overrides: map[string]string{"ALLOWED_ORIGINS": "http://reqora.example.com"}},
		{name: "wildcard origin", overrides: map[string]string{"ALLOWED_ORIGINS": "*"}},
		{name: "null origin", overrides: map[string]string{"ALLOWED_ORIGINS": "null"}},
		{name: "origin with trailing slash path", overrides: map[string]string{"ALLOWED_ORIGINS": "https://reqora.example.com/"}},
		{name: "origin with path", overrides: map[string]string{"ALLOWED_ORIGINS": "https://reqora.example.com/app"}},
		{name: "origin with query", overrides: map[string]string{"ALLOWED_ORIGINS": "https://reqora.example.com?a=1"}},
		{name: "negative trusted proxy hops", overrides: map[string]string{"TRUSTED_PROXY_HOPS": "-1"}},
		{name: "excessive trusted proxy hops", overrides: map[string]string{"TRUSTED_PROXY_HOPS": "6"}},
		{name: "body limit too small", overrides: map[string]string{"MAX_BODY_BYTES": "512"}},
		{name: "body limit too large", overrides: map[string]string{"MAX_BODY_BYTES": "2000000"}},
		{name: "zero IP rate limit", overrides: map[string]string{"RATE_LIMIT_IP_PER_MIN": "0"}},
		{name: "zero user burst", overrides: map[string]string{"RATE_LIMIT_USER_BURST": "0"}},
		{name: "too few max buckets", overrides: map[string]string{"RATE_LIMIT_MAX_BUCKETS": "50"}},
		{name: "negative audit cooldown", overrides: map[string]string{"RATE_LIMIT_AUDIT_COOLDOWN": "-5s"}},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadAPI(mapLookup(validProdEnv(tc.overrides))); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	// Zero audit cooldown is explicitly permitted (useful in tests).
	cfgZero, err := LoadAPI(mapLookup(validProdEnv(map[string]string{"RATE_LIMIT_AUDIT_COOLDOWN": "0s"})))
	if err != nil {
		t.Fatalf("expected 0s audit cooldown to succeed, got %v", err)
	}
	if cfgZero.Security.RateLimitAuditCooldown != 0 {
		t.Fatalf("expected 0s cooldown, got %v", cfgZero.Security.RateLimitAuditCooldown)
	}
}

func TestLoadAPI_AuthProductionAndTestStubGuards(t *testing.T) {
	invalidProdCases := []struct {
		name      string
		overrides map[string]string
	}{
		{name: "missing GOOGLE_CLIENT_ID in prod", overrides: map[string]string{"GOOGLE_CLIENT_ID": ""}},
		{name: "missing GOOGLE_CLIENT_SECRET in prod", overrides: map[string]string{"GOOGLE_CLIENT_SECRET": ""}},
		{name: "missing GOOGLE_REDIRECT_URL in prod", overrides: map[string]string{"GOOGLE_REDIRECT_URL": ""}},
		{name: "http GOOGLE_REDIRECT_URL in prod", overrides: map[string]string{"GOOGLE_REDIRECT_URL": "http://reqora.example.com/api/auth/google/callback"}},
		{name: "missing OAUTH_STATE_SECRET in prod", overrides: map[string]string{"OAUTH_STATE_SECRET": ""}},
		{name: "short OAUTH_STATE_SECRET", overrides: map[string]string{"OAUTH_STATE_SECRET": "too-short"}},
		{name: "missing OWNER_EMAIL in prod", overrides: map[string]string{"OWNER_EMAIL": ""}},
		{name: "invalid OWNER_EMAIL format", overrides: map[string]string{"OWNER_EMAIL": "not-an-email"}},
		{name: "ENABLE_TEST_OAUTH_STUB forbidden in prod", overrides: map[string]string{"ENABLE_TEST_OAUTH_STUB": "true", "TEST_OAUTH_STUB_SECRET": "0123456789abcdef"}},
		{name: "SESSION_IDLE_TTL exceeds SESSION_ABSOLUTE_TTL", overrides: map[string]string{"SESSION_ABSOLUTE_TTL": "2h", "SESSION_IDLE_TTL": "3h"}},
		{name: "SESSION_LAST_SEEN_UPDATE_INTERVAL exceeds idle TTL", overrides: map[string]string{"SESSION_IDLE_TTL": "10m", "SESSION_LAST_SEEN_UPDATE_INTERVAL": "15m"}},
		{name: "invalid RATE_LIMIT_AUTH_IP_PER_MIN", overrides: map[string]string{"RATE_LIMIT_AUTH_IP_PER_MIN": "0"}},
	}

	for _, tc := range invalidProdCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadAPI(mapLookup(validProdEnv(tc.overrides))); err == nil {
				t.Fatalf("expected production error for %s, got nil", tc.name)
			}
		})
	}

	// Non-prod test stub requires secret >= 16 chars.
	if _, err := LoadAPI(mapLookup(map[string]string{
		"APP_ENV":                "test",
		"DATABASE_URL":           "postgres://u:p@localhost:5432/db?sslmode=disable",
		"ENABLE_TEST_OAUTH_STUB": "true",
		"TEST_OAUTH_STUB_SECRET": "short",
	})); err == nil {
		t.Fatal("expected error when TEST_OAUTH_STUB_SECRET is shorter than 16 chars")
	}

	cfgStub, err := LoadAPI(mapLookup(map[string]string{
		"APP_ENV":                "test",
		"DATABASE_URL":           "postgres://u:p@localhost:5432/db?sslmode=disable",
		"ENABLE_TEST_OAUTH_STUB": "true",
		"TEST_OAUTH_STUB_SECRET": "ci-test-stub-secret-1234",
		"OWNER_EMAIL":            "owner@test.local",
	}))
	if err != nil {
		t.Fatalf("expected valid test stub config, got %v", err)
	}
	if !cfgStub.Auth.EnableTestOAuthStub || cfgStub.Auth.TestOAuthStubSecret != "ci-test-stub-secret-1234" {
		t.Fatalf("unexpected test stub config: %+v", cfgStub.Auth)
	}
}

func TestLoadAPI_TurnstileProductionGuards(t *testing.T) {
	invalidCases := []struct {
		name      string
		overrides map[string]string
	}{
		{name: "missing TURNSTILE_SITE_KEY in prod", overrides: map[string]string{"TURNSTILE_SITE_KEY": ""}},
		{name: "missing TURNSTILE_SECRET_KEY in prod", overrides: map[string]string{"TURNSTILE_SECRET_KEY": ""}},
		{name: "dummy TURNSTILE_SITE_KEY in prod", overrides: map[string]string{"TURNSTILE_SITE_KEY": CloudflareDummyTurnstileSiteKey}},
		{name: "dummy TURNSTILE_SECRET_KEY in prod", overrides: map[string]string{"TURNSTILE_SECRET_KEY": CloudflareDummyTurnstileSecretKey}},
		{name: "non-https TURNSTILE_VERIFY_URL in prod", overrides: map[string]string{"TURNSTILE_VERIFY_URL": "http://challenges.cloudflare.com/turnstile/v0/siteverify"}},
		{name: "invalid TURNSTILE_ALLOWED_HOSTNAMES with scheme", overrides: map[string]string{"TURNSTILE_ALLOWED_HOSTNAMES": "https://reqora.example.com"}},
		{name: "zero RATE_LIMIT_INVITE_IP_PER_MIN", overrides: map[string]string{"RATE_LIMIT_INVITE_IP_PER_MIN": "0"}},
		{name: "zero RATE_LIMIT_INVITE_IP_BURST", overrides: map[string]string{"RATE_LIMIT_INVITE_IP_BURST": "0"}},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadAPI(mapLookup(validProdEnv(tc.overrides))); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	cfg, err := LoadAPI(mapLookup(validProdEnv(map[string]string{
		"TURNSTILE_ALLOWED_HOSTNAMES": "Reqora.Example.com, app.reqora.example.com",
	})))
	if err != nil {
		t.Fatalf("expected valid Turnstile production config, got %v", err)
	}
	if len(cfg.Turnstile.AllowedHostnames) != 2 || cfg.Turnstile.AllowedHostnames[0] != "reqora.example.com" {
		t.Fatalf("unexpected normalized Turnstile hostnames: %v", cfg.Turnstile.AllowedHostnames)
	}
}

func TestLoadAPI_WSConfigDefaultsAndGuards(t *testing.T) {
	cfg, err := LoadAPI(mapLookup(map[string]string{
		"DATABASE_URL": "postgres://reqora_app:secret@localhost:5432/reqora_dev?sslmode=disable",
	}))
	if err != nil {
		t.Fatalf("expected valid default config, got error: %v", err)
	}
	if cfg.WS.TicketTTL != 30*time.Second || cfg.WS.PingInterval != 25*time.Second || cfg.WS.PongTimeout != 60*time.Second {
		t.Fatalf("unexpected WS timing defaults: %+v", cfg.WS)
	}
	if cfg.WS.MaxMessageBytes != 8192 || cfg.WS.SendQueueSize != 64 || cfg.WS.MaxConnsPerUser != 8 || cfg.WS.MaxTotalConns != 500 {
		t.Fatalf("unexpected WS resource defaults: %+v", cfg.WS)
	}
	if cfg.WS.RateLimitTicketPerMin != 30 || cfg.WS.RateLimitTicketBurst != 10 {
		t.Fatalf("unexpected WS ticket rate defaults: %+v", cfg.WS)
	}

	invalidCases := []struct {
		name      string
		overrides map[string]string
	}{
		{name: "ws scheme rejected in prod", overrides: map[string]string{"WS_PUBLIC_URL": "ws://reqora-api.onrender.com/api/ws"}},
		{name: "query string rejected in WS_PUBLIC_URL", overrides: map[string]string{"WS_PUBLIC_URL": "wss://reqora-api.onrender.com/api/ws?foo=bar"}},
		{name: "ticket ttl too short", overrides: map[string]string{"WS_TICKET_TTL": "5s"}},
		{name: "pong timeout <= ping interval", overrides: map[string]string{"WS_PING_INTERVAL": "30s", "WS_PONG_TIMEOUT": "30s"}},
		{name: "max message bytes out of range", overrides: map[string]string{"WS_MAX_MESSAGE_BYTES": "100"}},
		{name: "zero ticket rate limit", overrides: map[string]string{"RATE_LIMIT_WS_TICKET_USER_PER_MIN": "0"}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadAPI(mapLookup(validProdEnv(tc.overrides))); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	prodCfg, err := LoadAPI(mapLookup(validProdEnv(map[string]string{
		"WS_PUBLIC_URL": "wss://reqora-api.onrender.com/api/ws",
	})))
	if err != nil {
		t.Fatalf("expected valid prod WS config, got %v", err)
	}
	if prodCfg.WS.PublicURL != "wss://reqora-api.onrender.com/api/ws" {
		t.Fatalf("unexpected prod WS_PUBLIC_URL: %q", prodCfg.WS.PublicURL)
	}
}

func TestLoadAPI_SMTPConfigDefaultsGuardsAndSafeSummary(t *testing.T) {
	cfg, err := LoadAPI(mapLookup(map[string]string{
		"DATABASE_URL": "postgres://reqora_app:secret@localhost:5432/reqora_dev?sslmode=disable",
	}))
	if err != nil {
		t.Fatalf("expected valid default config, got %v", err)
	}
	if cfg.SMTP.Enabled() {
		t.Fatal("expected SMTP to be disabled when SMTP_HOST is empty")
	}
	if cfg.SMTP.Port != 587 || cfg.SMTP.TLSMode != SMTPTLSModeStartTLS || cfg.SMTP.FromName != "Reqora" {
		t.Fatalf("unexpected SMTP defaults: %+v", cfg.SMTP)
	}
	if cfg.SMTP.DebounceWindow != 15*time.Minute || cfg.SMTP.Timeout != 10*time.Second || cfg.SMTP.WorkerConcurrency != 2 || cfg.SMTP.QueueSize != 128 {
		t.Fatalf("unexpected SMTP timing/worker defaults: %+v", cfg.SMTP)
	}
	if cfg.SMTP.AppPublicURL != "http://localhost:5173" {
		t.Fatalf("expected default AppPublicURL from ALLOWED_ORIGINS, got %q", cfg.SMTP.AppPublicURL)
	}

	invalidCases := []struct {
		name      string
		overrides map[string]string
	}{
		{name: "SMTP_HOST with scheme", overrides: map[string]string{"SMTP_HOST": "https://smtp.gmail.com", "SMTP_FROM": "no-reply@example.com"}},
		{name: "SMTP_HOST without SMTP_FROM", overrides: map[string]string{"SMTP_HOST": "smtp.gmail.com"}},
		{name: "invalid SMTP_FROM", overrides: map[string]string{"SMTP_HOST": "smtp.gmail.com", "SMTP_FROM": "not-an-email"}},
		{name: "SMTP_USER without SMTP_PASS", overrides: map[string]string{"SMTP_HOST": "smtp.gmail.com", "SMTP_FROM": "no-reply@example.com", "SMTP_USER": "user@example.com"}},
		{name: "SMTP_PASS without SMTP_USER", overrides: map[string]string{"SMTP_HOST": "smtp.gmail.com", "SMTP_FROM": "no-reply@example.com", "SMTP_PASS": "app-pass"}},
		{name: "SMTP_TLS_MODE=none rejected in prod", overrides: map[string]string{"SMTP_HOST": "smtp.gmail.com", "SMTP_FROM": "no-reply@example.com", "SMTP_TLS_MODE": "none"}},
		{name: "invalid SMTP_TLS_MODE", overrides: map[string]string{"SMTP_TLS_MODE": "plaintext"}},
		{name: "SMTP_PORT out of range", overrides: map[string]string{"SMTP_PORT": "99999"}},
		{name: "SMTP_DEBOUNCE_WINDOW too short", overrides: map[string]string{"SMTP_DEBOUNCE_WINDOW": "10s"}},
		{name: "SMTP_TIMEOUT too short", overrides: map[string]string{"SMTP_TIMEOUT": "500ms"}},
		{name: "http APP_PUBLIC_URL rejected in prod", overrides: map[string]string{"APP_PUBLIC_URL": "http://reqora.example.com"}},
		{name: "newline in SMTP_FROM_NAME", overrides: map[string]string{"SMTP_FROM_NAME": "Reqora\r\nBcc:evil@example.com"}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadAPI(mapLookup(validProdEnv(tc.overrides))); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	prodCfg, err := LoadAPI(mapLookup(validProdEnv(map[string]string{
		"SMTP_HOST":            "smtp-relay.brevo.com",
		"SMTP_PORT":            "587",
		"SMTP_USER":            "smtp-login@example.com",
		"SMTP_PASS":            "super-secret-smtp-password",
		"SMTP_FROM":            "notifications@reqora.example.com",
		"SMTP_FROM_NAME":       "Reqora Alerts",
		"SMTP_TLS_MODE":        "starttls",
		"SMTP_DEBOUNCE_WINDOW": "15m",
		"APP_PUBLIC_URL":       "https://reqora.example.com/",
	})))
	if err != nil {
		t.Fatalf("expected valid prod SMTP config, got %v", err)
	}
	if !prodCfg.SMTP.Enabled() || prodCfg.SMTP.AppPublicURL != "https://reqora.example.com" {
		t.Fatalf("unexpected prod SMTP config: %+v", prodCfg.SMTP)
	}

	summary := prodCfg.SafeSummary()
	if summary["smtp_configured"] != true {
		t.Fatalf("expected smtp_configured=true, got %v", summary["smtp_configured"])
	}
	for k, v := range summary {
		keyLower := strings.ToLower(k)
		if strings.Contains(keyLower, "pass") || strings.Contains(keyLower, "secret") || strings.Contains(keyLower, "url") {
			t.Fatalf("SafeSummary key %q must not expose secrets or url keys", k)
		}
		if s, ok := v.(string); ok && strings.Contains(s, "super-secret-smtp-password") {
			t.Fatalf("SafeSummary value for %q leaked SMTP password", k)
		}
	}
}

func TestLoadAPI_SecurityAlertConfigDefaultsBoundsAndSafeSummary(t *testing.T) {
	cfg, err := LoadAPI(mapLookup(map[string]string{
		"DATABASE_URL": "postgres://reqora_app:secret@localhost:5432/reqora_dev?sslmode=disable",
	}))
	if err != nil {
		t.Fatalf("expected valid default config, got %v", err)
	}
	if cfg.SecurityAlerts.Window != 5*time.Minute || cfg.SecurityAlerts.Cooldown != 15*time.Minute {
		t.Fatalf("unexpected default security alert timings: %+v", cfg.SecurityAlerts)
	}
	if cfg.SecurityAlerts.AuthFailureThreshold != 10 ||
		cfg.SecurityAlerts.RateLimitThreshold != 15 ||
		cfg.SecurityAlerts.TurnstileThreshold != 10 ||
		cfg.SecurityAlerts.CSRFOriginThreshold != 15 {
		t.Fatalf("unexpected default security alert thresholds: %+v", cfg.SecurityAlerts)
	}

	invalidCases := []struct {
		name      string
		overrides map[string]string
	}{
		{name: "window below 10s", overrides: map[string]string{"SECURITY_ALERT_WINDOW": "5s"}},
		{name: "window above 24h", overrides: map[string]string{"SECURITY_ALERT_WINDOW": "25h"}},
		{name: "cooldown below 10s", overrides: map[string]string{"SECURITY_ALERT_COOLDOWN": "1s"}},
		{name: "invalid cooldown duration", overrides: map[string]string{"SECURITY_ALERT_COOLDOWN": "soon"}},
		{name: "auth threshold zero", overrides: map[string]string{"SECURITY_ALERT_AUTH_FAILURE_THRESHOLD": "0"}},
		{name: "rate limit threshold above max", overrides: map[string]string{"SECURITY_ALERT_RATE_LIMIT_THRESHOLD": "10001"}},
		{name: "turnstile threshold non-int", overrides: map[string]string{"SECURITY_ALERT_TURNSTILE_THRESHOLD": "ten"}},
		{name: "csrf origin threshold negative", overrides: map[string]string{"SECURITY_ALERT_CSRF_ORIGIN_THRESHOLD": "-1"}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadAPI(mapLookup(validProdEnv(tc.overrides))); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	customCfg, err := LoadAPI(mapLookup(validProdEnv(map[string]string{
		"SECURITY_ALERT_WINDOW":                 "10m",
		"SECURITY_ALERT_COOLDOWN":               "30m",
		"SECURITY_ALERT_AUTH_FAILURE_THRESHOLD": "6",
		"SECURITY_ALERT_RATE_LIMIT_THRESHOLD":   "20",
		"SECURITY_ALERT_TURNSTILE_THRESHOLD":    "8",
		"SECURITY_ALERT_CSRF_ORIGIN_THRESHOLD":  "12",
	})))
	if err != nil {
		t.Fatalf("expected valid custom security alert config, got %v", err)
	}
	if customCfg.SecurityAlerts.Window != 10*time.Minute ||
		customCfg.SecurityAlerts.Cooldown != 30*time.Minute ||
		customCfg.SecurityAlerts.AuthFailureThreshold != 6 ||
		customCfg.SecurityAlerts.RateLimitThreshold != 20 ||
		customCfg.SecurityAlerts.TurnstileThreshold != 8 ||
		customCfg.SecurityAlerts.CSRFOriginThreshold != 12 {
		t.Fatalf("unexpected custom security alert config: %+v", customCfg.SecurityAlerts)
	}

	summary := customCfg.SafeSummary()
	if summary["security_alert_window"] != "10m0s" || summary["security_alert_cooldown"] != "30m0s" {
		t.Fatalf("unexpected security alert summary entries: %v", summary)
	}
	if summary["security_alert_auth_failure_threshold"] != 6 {
		t.Fatalf("unexpected security_alert_auth_failure_threshold in summary: %v", summary["security_alert_auth_failure_threshold"])
	}
}

func TestLoadAPI_GmailAPITransportResolutionValidationAndSecretSafety(t *testing.T) {
	// 1. Auto mode selects gmail_api when GMAIL_REFRESH_TOKEN is present and
	//    defaults client ID/secret from GOOGLE_CLIENT_ID/GOOGLE_CLIENT_SECRET.
	cfg, err := LoadAPI(mapLookup(validProdEnv(map[string]string{
		"GMAIL_REFRESH_TOKEN": "1//0g-super-secret-refresh-token",
		"SMTP_FROM":           "owner@reqora.example.com",
		"SMTP_HOST":           "smtp.gmail.com",
		"SMTP_MAX_RETRIES":    "4",
	})))
	if err != nil {
		t.Fatalf("expected valid auto gmail_api config, got %v", err)
	}
	if cfg.SMTP.ResolvedTransport() != EmailTransportGmailAPI {
		t.Fatalf("expected ResolvedTransport=gmail_api, got %q", cfg.SMTP.ResolvedTransport())
	}
	if !cfg.SMTP.Enabled() || cfg.SMTP.MaxRetries != 4 {
		t.Fatalf("unexpected gmail_api SMTPConfig: %+v", cfg.SMTP)
	}
	if cfg.SMTP.GmailClientID != cfg.Auth.GoogleClientID || cfg.SMTP.GmailClientSecret != cfg.Auth.GoogleClientSecret {
		t.Fatal("expected GMAIL_CLIENT_ID/SECRET to default to GOOGLE_CLIENT_ID/SECRET")
	}

	summary := cfg.SafeSummary()
	if summary["email_transport"] != "gmail_api" || summary["gmail_api_configured"] != true || summary["smtp_max_retries"] != 4 {
		t.Fatalf("unexpected SafeSummary email fields: %v", summary)
	}
	for k, v := range summary {
		keyLower := strings.ToLower(k)
		if strings.Contains(keyLower, "pass") || strings.Contains(keyLower, "secret") || strings.Contains(keyLower, "token") || strings.Contains(keyLower, "url") {
			t.Fatalf("SafeSummary key %q must not expose secrets, tokens, or url keys", k)
		}
		if s, ok := v.(string); ok && strings.Contains(s, "1//0g-super-secret-refresh-token") {
			t.Fatalf("SafeSummary leaked GMAIL_REFRESH_TOKEN in key %q", k)
		}
	}

	// 2. Explicit smtp override selects smtp even when GMAIL_REFRESH_TOKEN is set.
	smtpOverride, err := LoadAPI(mapLookup(validProdEnv(map[string]string{
		"EMAIL_TRANSPORT":     "smtp",
		"GMAIL_REFRESH_TOKEN": "1//0g-ignored-in-smtp-mode",
		"SMTP_HOST":           "smtp.gmail.com",
		"SMTP_FROM":           "owner@reqora.example.com",
	})))
	if err != nil {
		t.Fatalf("expected valid explicit smtp config, got %v", err)
	}
	if smtpOverride.SMTP.ResolvedTransport() != EmailTransportSMTP {
		t.Fatalf("expected ResolvedTransport=smtp, got %q", smtpOverride.SMTP.ResolvedTransport())
	}

	// 3. Invalid Gmail API / transport / retry configurations fail fast.
	invalidCases := []struct {
		name      string
		overrides map[string]string
	}{
		{name: "invalid EMAIL_TRANSPORT", overrides: map[string]string{"EMAIL_TRANSPORT": "resend"}},
		{name: "gmail_api without GMAIL_REFRESH_TOKEN", overrides: map[string]string{"EMAIL_TRANSPORT": "gmail_api", "SMTP_FROM": "owner@reqora.example.com"}},
		{name: "gmail_api without SMTP_FROM", overrides: map[string]string{"EMAIL_TRANSPORT": "gmail_api", "GMAIL_REFRESH_TOKEN": "1//0g-tok"}},
		{name: "smtp explicit without SMTP_HOST", overrides: map[string]string{"EMAIL_TRANSPORT": "smtp", "SMTP_FROM": "owner@reqora.example.com"}},
		{name: "SMTP_MAX_RETRIES zero", overrides: map[string]string{"SMTP_MAX_RETRIES": "0"}},
		{name: "SMTP_MAX_RETRIES too high", overrides: map[string]string{"SMTP_MAX_RETRIES": "9"}},
		{name: "non-https GMAIL_SEND_URL in prod", overrides: map[string]string{"GMAIL_SEND_URL": "http://gmail.googleapis.com/send"}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadAPI(mapLookup(validProdEnv(tc.overrides))); err == nil {
				t.Fatalf("expected validation error for %s, got nil", tc.name)
			}
		})
	}
}
