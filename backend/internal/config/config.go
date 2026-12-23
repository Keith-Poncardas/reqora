// Package config loads and validates typed environment configuration for the
// Reqora API server and schema migration CLI. It enforces strict separation
// between development, test, and production settings, including mandatory TLS
// on PostgreSQL connections in production.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Env represents the deployment environment mode for the backend process.
type Env string

const (
	// EnvDevelopment enables local developer defaults.
	EnvDevelopment Env = "development"
	// EnvTest configures the backend for automated test execution.
	EnvTest Env = "test"
	// EnvProduction enforces strict security invariants such as mandatory DB TLS.
	EnvProduction Env = "production"
)

// QueryExecMode controls how pgx executes queries over Neon's PgBouncer
// transaction pooler without prepared-statement collisions.
type QueryExecMode string

const (
	// QueryExecModeCacheDescribe caches parameter/result descriptions client-side
	// without creating server-side named prepared statements.
	QueryExecModeCacheDescribe QueryExecMode = "cache_describe"
	// QueryExecModeSimpleProtocol sends queries using PostgreSQL's simple query protocol.
	QueryExecModeSimpleProtocol QueryExecMode = "simple_protocol"
)

// DBConfig holds connection and pooling parameters for Neon PostgreSQL.
type DBConfig struct {
	Env             Env
	URL             string
	MaxConns        int32
	MinConns        int32
	MaxConnIdleTime time.Duration
	MaxConnLifetime time.Duration
	ConnectTimeout  time.Duration
	HealthTimeout   time.Duration
	QueryExecMode   QueryExecMode
}

// HTTPConfig holds listen address, request timeout, and shutdown parameters
// for the HTTP API server.
type HTTPConfig struct {
	Port              int
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration
}

// SecurityConfig holds defense-in-depth HTTP security, origin/CSRF, payload
// limit, trusted proxy, and rate-limiting settings for cmd/api.
type SecurityConfig struct {
	AllowedOrigins         []string
	TrustedProxyHops       int
	MaxBodyBytes           int64
	RateLimitIPPerMin      int
	RateLimitIPBurst       int
	RateLimitUserPerMin    int
	RateLimitUserBurst     int
	RateLimitMaxBuckets    int
	RateLimitAuditCooldown time.Duration
}

// AuthConfig holds Google OAuth 2.0, OIDC verification, Owner bootstrap,
// session lifetime, auth rate-limiting, and strictly non-production test-stub
// settings for cmd/api.
type AuthConfig struct {
	GoogleClientID                string
	GoogleClientSecret            string
	GoogleRedirectURL             string
	GoogleAuthURL                 string
	GoogleTokenURL                string
	GoogleJWKSURL                 string
	OAuthStateSecret              string
	OwnerEmail                    string
	SessionAbsoluteTTL            time.Duration
	SessionIdleTTL                time.Duration
	SessionLastSeenUpdateInterval time.Duration
	RateLimitAuthIPPerMin         int
	RateLimitAuthIPBurst          int
	EnableTestOAuthStub           bool
	TestOAuthStubSecret           string
}

// TurnstileConfig holds Cloudflare Turnstile site/secret keys, verification
// endpoint, optional hostname allowlist, and invite-endpoint IP rate limits.
type TurnstileConfig struct {
	SiteKey                 string
	SecretKey               string
	VerifyURL               string
	AllowedHostnames        []string
	RateLimitInviteIPPerMin int
	RateLimitInviteIPBurst  int
}

// WSConfig holds WebSocket ticket issuance, multiplexed hub resource limits,
// per-socket abuse controls, and heartbeat timings for cmd/api.
type WSConfig struct {
	PublicURL               string
	TicketTTL               time.Duration
	PingInterval            time.Duration
	PongTimeout             time.Duration
	WriteTimeout            time.Duration
	MaxMessageBytes         int64
	SendQueueSize           int
	MaxConnsPerUser         int
	MaxTotalConns           int
	MaxSubscriptionsPerConn int
	InboundRatePerSec       int
	InboundBurst            int
	RateLimitTicketPerMin   int
	RateLimitTicketBurst    int
}

// EmailTransportMode selects how Reqora delivers outbound transactional emails.
type EmailTransportMode string

const (
	// EmailTransportAuto prefers Gmail REST API over HTTPS when
	// GMAIL_REFRESH_TOKEN is configured, otherwise falls back to SMTP when
	// SMTP_HOST is set, or noop when unconfigured.
	EmailTransportAuto EmailTransportMode = "auto"
	// EmailTransportGmailAPI delivers MIME emails over HTTPS port 443 via
	// Google's Gmail REST API (unblocked on Render Free Tier).
	EmailTransportGmailAPI EmailTransportMode = "gmail_api"
	// EmailTransportSMTP delivers emails via standard TCP SMTP (wneessen/go-mail).
	EmailTransportSMTP EmailTransportMode = "smtp"
	// EmailTransportNoop explicitly disables outbound email delivery.
	EmailTransportNoop EmailTransportMode = "noop"

	// DefaultGmailTokenURL is Google's OAuth 2.0 token refresh endpoint.
	DefaultGmailTokenURL = "https://oauth2.googleapis.com/token"
	// DefaultGmailSendURL is Google's Gmail REST API message send endpoint.
	DefaultGmailSendURL = "https://gmail.googleapis.com/gmail/v1/users/me/messages/send"
)

// SMTPTLSMode controls transport encryption when connecting to an external
// SMTP relay via github.com/wneessen/go-mail.
type SMTPTLSMode string

const (
	// SMTPTLSModeStartTLS requires opportunistic/mandatory STARTTLS (standard port 587).
	SMTPTLSModeStartTLS SMTPTLSMode = "starttls"
	// SMTPTLSModeSSL uses implicit TLS from connection start (standard port 465).
	SMTPTLSModeSSL SMTPTLSMode = "ssl"
	// SMTPTLSModeNone disables TLS; strictly forbidden in APP_ENV=production.
	SMTPTLSModeNone SMTPTLSMode = "none"
)

// SMTPConfig holds provider-agnostic free SMTP and HTTPS Gmail API delivery,
// offline-only debounce window, bounded async worker pool, retry count, and
// email deep-link settings for cmd/api.
type SMTPConfig struct {
	Transport         EmailTransportMode
	Host              string
	Port              int
	Username          string
	Password          string
	FromAddress       string
	FromName          string
	TLSMode           SMTPTLSMode
	Timeout           time.Duration
	DebounceWindow    time.Duration
	WorkerConcurrency int
	QueueSize         int
	MaxRetries        int
	AppPublicURL      string

	// HTTPS Gmail REST API settings (zero-dependency Render Free-Tier transport).
	GmailClientID     string
	GmailClientSecret string
	GmailRefreshToken string
	GmailTokenURL     string
	GmailSendURL      string
}

// ResolvedTransport returns the effective concrete delivery transport
// ("gmail_api", "smtp", or "noop") resolved from Transport and credentials.
func (c SMTPConfig) ResolvedTransport() EmailTransportMode {
	switch c.Transport {
	case EmailTransportNoop:
		return EmailTransportNoop
	case EmailTransportGmailAPI:
		if strings.TrimSpace(c.GmailRefreshToken) != "" {
			return EmailTransportGmailAPI
		}
		return EmailTransportNoop
	case EmailTransportSMTP:
		if strings.TrimSpace(c.Host) != "" {
			return EmailTransportSMTP
		}
		return EmailTransportNoop
	default:
		if strings.TrimSpace(c.GmailRefreshToken) != "" {
			return EmailTransportGmailAPI
		}
		if strings.TrimSpace(c.Host) != "" {
			return EmailTransportSMTP
		}
		return EmailTransportNoop
	}
}

// Enabled reports whether an active outbound email transport is configured.
func (c SMTPConfig) Enabled() bool {
	return c.ResolvedTransport() != EmailTransportNoop
}

// SecurityAlertConfig holds sliding-window thresholds and cooldown timings for
// the Owner security anomaly monitor (P5-S1).
type SecurityAlertConfig struct {
	Window               time.Duration
	Cooldown             time.Duration
	AuthFailureThreshold int
	RateLimitThreshold   int
	TurnstileThreshold   int
	CSRFOriginThreshold  int
}

// APIConfig contains all validated settings required to run cmd/api.
// It intentionally excludes DATABASE_MIGRATION_URL so runtime processes never
// require or receive elevated migration credentials.
type APIConfig struct {
	Env            Env
	LogLevel       string
	DB             DBConfig
	HTTP           HTTPConfig
	Security       SecurityConfig
	Auth           AuthConfig
	Turnstile      TurnstileConfig
	WS             WSConfig
	SMTP           SMTPConfig
	SecurityAlerts SecurityAlertConfig
}

// MigrateConfig contains all validated settings required to run cmd/migrate.
// It strictly uses DATABASE_MIGRATION_URL targeting PostgreSQL's direct endpoint.
type MigrateConfig struct {
	Env            Env
	LogLevel       string
	MigrationURL   string
	ConnectTimeout time.Duration
}

// LoadAPI reads and validates runtime API configuration using the provided
// environment lookup function (typically os.Getenv).
func LoadAPI(getenv func(string) string) (APIConfig, error) {
	env, err := parseEnv(getenv("APP_ENV"))
	if err != nil {
		return APIConfig{}, err
	}

	logLevel, err := parseLogLevel(getenv("LOG_LEVEL"))
	if err != nil {
		return APIConfig{}, err
	}

	port, err := parseIntInRange("PORT", getenv("PORT"), 8080, 1, 65535)
	if err != nil {
		return APIConfig{}, err
	}

	dbURL := strings.TrimSpace(getenv("DATABASE_URL"))
	if dbURL == "" {
		return APIConfig{}, errors.New("DATABASE_URL is required")
	}
	if env == EnvProduction {
		if err := validateProductionTLS("DATABASE_URL", dbURL); err != nil {
			return APIConfig{}, err
		}
	}

	maxConns, err := parseIntInRange("DB_MAX_CONNS", getenv("DB_MAX_CONNS"), 8, 1, 32)
	if err != nil {
		return APIConfig{}, err
	}
	minConns, err := parseIntInRange("DB_MIN_CONNS", getenv("DB_MIN_CONNS"), 0, 0, maxConns)
	if err != nil {
		return APIConfig{}, err
	}

	maxIdle, err := parsePositiveDuration("DB_MAX_CONN_IDLE_TIME", getenv("DB_MAX_CONN_IDLE_TIME"), 2*time.Minute)
	if err != nil {
		return APIConfig{}, err
	}
	maxLifetime, err := parsePositiveDuration("DB_MAX_CONN_LIFETIME", getenv("DB_MAX_CONN_LIFETIME"), 30*time.Minute)
	if err != nil {
		return APIConfig{}, err
	}
	connectTimeout, err := parsePositiveDuration("DB_CONNECT_TIMEOUT", getenv("DB_CONNECT_TIMEOUT"), 10*time.Second)
	if err != nil {
		return APIConfig{}, err
	}
	healthTimeout, err := parsePositiveDuration("DB_HEALTH_TIMEOUT", getenv("DB_HEALTH_TIMEOUT"), 3*time.Second)
	if err != nil {
		return APIConfig{}, err
	}

	execMode, err := parseQueryExecMode(getenv("DB_QUERY_EXEC_MODE"))
	if err != nil {
		return APIConfig{}, err
	}

	readHeaderTimeout, err := parsePositiveDuration("HTTP_READ_HEADER_TIMEOUT", getenv("HTTP_READ_HEADER_TIMEOUT"), 5*time.Second)
	if err != nil {
		return APIConfig{}, err
	}
	readTimeout, err := parsePositiveDuration("HTTP_READ_TIMEOUT", getenv("HTTP_READ_TIMEOUT"), 15*time.Second)
	if err != nil {
		return APIConfig{}, err
	}
	writeTimeout, err := parsePositiveDuration("HTTP_WRITE_TIMEOUT", getenv("HTTP_WRITE_TIMEOUT"), 30*time.Second)
	if err != nil {
		return APIConfig{}, err
	}
	idleTimeout, err := parsePositiveDuration("HTTP_IDLE_TIMEOUT", getenv("HTTP_IDLE_TIMEOUT"), 60*time.Second)
	if err != nil {
		return APIConfig{}, err
	}
	shutdownTimeout, err := parsePositiveDuration("SHUTDOWN_TIMEOUT", getenv("SHUTDOWN_TIMEOUT"), 10*time.Second)
	if err != nil {
		return APIConfig{}, err
	}

	allowedOrigins, err := parseAllowedOrigins(getenv("ALLOWED_ORIGINS"), env)
	if err != nil {
		return APIConfig{}, err
	}
	trustedProxyHops, err := parseIntInRange("TRUSTED_PROXY_HOPS", getenv("TRUSTED_PROXY_HOPS"), 1, 0, 5)
	if err != nil {
		return APIConfig{}, err
	}
	maxBodyBytes, err := parseIntInRange("MAX_BODY_BYTES", getenv("MAX_BODY_BYTES"), 65536, 1024, 1048576)
	if err != nil {
		return APIConfig{}, err
	}
	rateLimitIPPerMin, err := parseIntInRange("RATE_LIMIT_IP_PER_MIN", getenv("RATE_LIMIT_IP_PER_MIN"), 120, 1, 10000)
	if err != nil {
		return APIConfig{}, err
	}
	rateLimitIPBurst, err := parseIntInRange("RATE_LIMIT_IP_BURST", getenv("RATE_LIMIT_IP_BURST"), 30, 1, 1000)
	if err != nil {
		return APIConfig{}, err
	}
	rateLimitUserPerMin, err := parseIntInRange("RATE_LIMIT_USER_PER_MIN", getenv("RATE_LIMIT_USER_PER_MIN"), 180, 1, 10000)
	if err != nil {
		return APIConfig{}, err
	}
	rateLimitUserBurst, err := parseIntInRange("RATE_LIMIT_USER_BURST", getenv("RATE_LIMIT_USER_BURST"), 45, 1, 1000)
	if err != nil {
		return APIConfig{}, err
	}
	rateLimitMaxBuckets, err := parseIntInRange("RATE_LIMIT_MAX_BUCKETS", getenv("RATE_LIMIT_MAX_BUCKETS"), 10000, 100, 100000)
	if err != nil {
		return APIConfig{}, err
	}
	rateLimitAuditCooldown, err := parseNonNegativeDuration("RATE_LIMIT_AUDIT_COOLDOWN", getenv("RATE_LIMIT_AUDIT_COOLDOWN"), 30*time.Second)
	if err != nil {
		return APIConfig{}, err
	}

	authCfg, err := loadAuthConfig(getenv, env)
	if err != nil {
		return APIConfig{}, err
	}

	turnstileCfg, err := loadTurnstileConfig(getenv, env)
	if err != nil {
		return APIConfig{}, err
	}

	wsCfg, err := loadWSConfig(getenv, env)
	if err != nil {
		return APIConfig{}, err
	}

	smtpCfg, err := loadSMTPConfig(getenv, env, allowedOrigins, authCfg)
	if err != nil {
		return APIConfig{}, err
	}

	securityAlertCfg, err := loadSecurityAlertConfig(getenv)
	if err != nil {
		return APIConfig{}, err
	}

	return APIConfig{
		Env:      env,
		LogLevel: logLevel,
		DB: DBConfig{
			Env:             env,
			URL:             dbURL,
			MaxConns:        int32(maxConns), // #nosec G115 -- parseIntInRange bounds maxConns to [1, 32]
			MinConns:        int32(minConns), // #nosec G115 -- parseIntInRange bounds minConns to [0, maxConns <= 32]
			MaxConnIdleTime: maxIdle,
			MaxConnLifetime: maxLifetime,
			ConnectTimeout:  connectTimeout,
			HealthTimeout:   healthTimeout,
			QueryExecMode:   execMode,
		},
		HTTP: HTTPConfig{
			Port:              port,
			ReadHeaderTimeout: readHeaderTimeout,
			ReadTimeout:       readTimeout,
			WriteTimeout:      writeTimeout,
			IdleTimeout:       idleTimeout,
			ShutdownTimeout:   shutdownTimeout,
		},
		Security: SecurityConfig{
			AllowedOrigins:         allowedOrigins,
			TrustedProxyHops:       trustedProxyHops,
			MaxBodyBytes:           int64(maxBodyBytes),
			RateLimitIPPerMin:      rateLimitIPPerMin,
			RateLimitIPBurst:       rateLimitIPBurst,
			RateLimitUserPerMin:    rateLimitUserPerMin,
			RateLimitUserBurst:     rateLimitUserBurst,
			RateLimitMaxBuckets:    rateLimitMaxBuckets,
			RateLimitAuditCooldown: rateLimitAuditCooldown,
		},
		Auth:           authCfg,
		Turnstile:      turnstileCfg,
		WS:             wsCfg,
		SMTP:           smtpCfg,
		SecurityAlerts: securityAlertCfg,
	}, nil
}

// LoadMigrate reads and validates schema migration CLI configuration using the
// provided environment lookup function (typically os.Getenv).
func LoadMigrate(getenv func(string) string) (MigrateConfig, error) {
	env, err := parseEnv(getenv("APP_ENV"))
	if err != nil {
		return MigrateConfig{}, err
	}

	logLevel, err := parseLogLevel(getenv("LOG_LEVEL"))
	if err != nil {
		return MigrateConfig{}, err
	}

	migrationURL := strings.TrimSpace(getenv("DATABASE_MIGRATION_URL"))
	if migrationURL == "" {
		return MigrateConfig{}, errors.New("DATABASE_MIGRATION_URL is required")
	}
	if env == EnvProduction {
		if err := validateProductionTLS("DATABASE_MIGRATION_URL", migrationURL); err != nil {
			return MigrateConfig{}, err
		}
	}

	connectTimeout, err := parsePositiveDuration("DB_CONNECT_TIMEOUT", getenv("DB_CONNECT_TIMEOUT"), 10*time.Second)
	if err != nil {
		return MigrateConfig{}, err
	}

	return MigrateConfig{
		Env:            env,
		LogLevel:       logLevel,
		MigrationURL:   migrationURL,
		ConnectTimeout: connectTimeout,
	}, nil
}

// SafeSummary returns a sanitized map of non-secret configuration fields
// suitable for structured startup logging.
func (c APIConfig) SafeSummary() map[string]any {
	return map[string]any{
		"env":                                   string(c.Env),
		"log_level":                             c.LogLevel,
		"port":                                  c.HTTP.Port,
		"db_min_conns":                          c.DB.MinConns,
		"db_max_conns":                          c.DB.MaxConns,
		"db_max_conn_idle":                      c.DB.MaxConnIdleTime.String(),
		"db_max_conn_lifetime":                  c.DB.MaxConnLifetime.String(),
		"db_query_exec_mode":                    string(c.DB.QueryExecMode),
		"db_health_timeout":                     c.DB.HealthTimeout.String(),
		"allowed_origins":                       c.Security.AllowedOrigins,
		"trusted_proxy_hops":                    c.Security.TrustedProxyHops,
		"max_body_bytes":                        c.Security.MaxBodyBytes,
		"rate_limit_ip_per_min":                 c.Security.RateLimitIPPerMin,
		"rate_limit_ip_burst":                   c.Security.RateLimitIPBurst,
		"rate_limit_user_per_min":               c.Security.RateLimitUserPerMin,
		"rate_limit_user_burst":                 c.Security.RateLimitUserBurst,
		"rate_limit_max_buckets":                c.Security.RateLimitMaxBuckets,
		"rate_limit_audit_cooldown":             c.Security.RateLimitAuditCooldown.String(),
		"google_oauth_configured":               c.Auth.GoogleClientID != "" && c.Auth.GoogleClientSecret != "",
		"owner_email_configured":                c.Auth.OwnerEmail != "",
		"session_absolute_ttl":                  c.Auth.SessionAbsoluteTTL.String(),
		"session_idle_ttl":                      c.Auth.SessionIdleTTL.String(),
		"session_last_seen_interval":            c.Auth.SessionLastSeenUpdateInterval.String(),
		"rate_limit_auth_ip_per_min":            c.Auth.RateLimitAuthIPPerMin,
		"rate_limit_auth_ip_burst":              c.Auth.RateLimitAuthIPBurst,
		"test_oauth_stub_enabled":               c.Auth.EnableTestOAuthStub,
		"turnstile_configured":                  c.Turnstile.SiteKey != "" && c.Turnstile.SecretKey != "",
		"turnstile_allowed_hostnames":           c.Turnstile.AllowedHostnames,
		"rate_limit_invite_ip_per_min":          c.Turnstile.RateLimitInviteIPPerMin,
		"rate_limit_invite_ip_burst":            c.Turnstile.RateLimitInviteIPBurst,
		"ws_public_endpoint_configured":         c.WS.PublicURL != "",
		"ws_ticket_ttl":                         c.WS.TicketTTL.String(),
		"ws_ping_interval":                      c.WS.PingInterval.String(),
		"ws_pong_timeout":                       c.WS.PongTimeout.String(),
		"ws_write_timeout":                      c.WS.WriteTimeout.String(),
		"ws_max_message_bytes":                  c.WS.MaxMessageBytes,
		"ws_send_queue_size":                    c.WS.SendQueueSize,
		"ws_max_conns_per_user":                 c.WS.MaxConnsPerUser,
		"ws_max_total_conns":                    c.WS.MaxTotalConns,
		"ws_max_subscriptions_per_conn":         c.WS.MaxSubscriptionsPerConn,
		"ws_inbound_rate_per_sec":               c.WS.InboundRatePerSec,
		"ws_inbound_burst":                      c.WS.InboundBurst,
		"rate_limit_ws_ticket_per_min":          c.WS.RateLimitTicketPerMin,
		"rate_limit_ws_ticket_burst":            c.WS.RateLimitTicketBurst,
		"email_transport":                       string(c.SMTP.ResolvedTransport()),
		"gmail_api_configured":                  c.SMTP.ResolvedTransport() == EmailTransportGmailAPI,
		"smtp_configured":                       c.SMTP.Enabled(),
		"smtp_port":                             c.SMTP.Port,
		"smtp_tls_mode":                         string(c.SMTP.TLSMode),
		"smtp_timeout":                          c.SMTP.Timeout.String(),
		"smtp_debounce_window":                  c.SMTP.DebounceWindow.String(),
		"smtp_worker_concurrency":               c.SMTP.WorkerConcurrency,
		"smtp_queue_size":                       c.SMTP.QueueSize,
		"smtp_max_retries":                      c.SMTP.MaxRetries,
		"app_public_endpoint_configured":        c.SMTP.AppPublicURL != "",
		"security_alert_window":                 c.SecurityAlerts.Window.String(),
		"security_alert_cooldown":               c.SecurityAlerts.Cooldown.String(),
		"security_alert_auth_failure_threshold": c.SecurityAlerts.AuthFailureThreshold,
		"security_alert_rate_limit_threshold":   c.SecurityAlerts.RateLimitThreshold,
		"security_alert_turnstile_threshold":    c.SecurityAlerts.TurnstileThreshold,
		"security_alert_csrf_origin_threshold":  c.SecurityAlerts.CSRFOriginThreshold,
	}
}

// loadSecurityAlertConfig reads and validates sliding-window thresholds and
// cooldown timings for suspicious-activity Owner alerts (P5-S1).
func loadSecurityAlertConfig(getenv func(string) string) (SecurityAlertConfig, error) {
	window, err := parseDurationInRange("SECURITY_ALERT_WINDOW", getenv("SECURITY_ALERT_WINDOW"), 5*time.Minute, 10*time.Second, 24*time.Hour)
	if err != nil {
		return SecurityAlertConfig{}, err
	}
	cooldown, err := parseDurationInRange("SECURITY_ALERT_COOLDOWN", getenv("SECURITY_ALERT_COOLDOWN"), 15*time.Minute, 10*time.Second, 24*time.Hour)
	if err != nil {
		return SecurityAlertConfig{}, err
	}
	authFailures, err := parseIntInRange("SECURITY_ALERT_AUTH_FAILURE_THRESHOLD", getenv("SECURITY_ALERT_AUTH_FAILURE_THRESHOLD"), 10, 1, 10000)
	if err != nil {
		return SecurityAlertConfig{}, err
	}
	rateLimits, err := parseIntInRange("SECURITY_ALERT_RATE_LIMIT_THRESHOLD", getenv("SECURITY_ALERT_RATE_LIMIT_THRESHOLD"), 15, 1, 10000)
	if err != nil {
		return SecurityAlertConfig{}, err
	}
	turnstileFailures, err := parseIntInRange("SECURITY_ALERT_TURNSTILE_THRESHOLD", getenv("SECURITY_ALERT_TURNSTILE_THRESHOLD"), 10, 1, 10000)
	if err != nil {
		return SecurityAlertConfig{}, err
	}
	csrfOriginFailures, err := parseIntInRange("SECURITY_ALERT_CSRF_ORIGIN_THRESHOLD", getenv("SECURITY_ALERT_CSRF_ORIGIN_THRESHOLD"), 15, 1, 10000)
	if err != nil {
		return SecurityAlertConfig{}, err
	}

	return SecurityAlertConfig{
		Window:               window,
		Cooldown:             cooldown,
		AuthFailureThreshold: authFailures,
		RateLimitThreshold:   rateLimits,
		TurnstileThreshold:   turnstileFailures,
		CSRFOriginThreshold:  csrfOriginFailures,
	}, nil
}

// loadSMTPConfig reads and validates provider-agnostic SMTP_* variables,
// optional Gmail REST API HTTPS settings, offline debounce window, bounded
// async queue/retry settings, and APP_PUBLIC_URL. When neither Gmail API nor
// SMTP_HOST is configured, email delivery runs cleanly in disabled no-op mode.
func loadSMTPConfig(getenv func(string) string, env Env, allowedOrigins []string, authCfg AuthConfig) (SMTPConfig, error) {
	transport, err := parseEmailTransportMode(getenv("EMAIL_TRANSPORT"))
	if err != nil {
		return SMTPConfig{}, err
	}

	host := strings.TrimSpace(getenv("SMTP_HOST"))
	if host != "" && strings.ContainsAny(host, "/:@ \t\r\n") {
		return SMTPConfig{}, errors.New("invalid SMTP_HOST: must be a bare hostname without scheme, path, or port")
	}

	port, err := parseIntInRange("SMTP_PORT", getenv("SMTP_PORT"), 587, 1, 65535)
	if err != nil {
		return SMTPConfig{}, err
	}

	username := strings.TrimSpace(getenv("SMTP_USER"))
	password := strings.TrimSpace(getenv("SMTP_PASS"))
	if (username == "") != (password == "") {
		return SMTPConfig{}, errors.New("SMTP_USER and SMTP_PASS must either both be set or both be empty")
	}

	gmailRefreshToken := strings.TrimSpace(getenv("GMAIL_REFRESH_TOKEN"))
	gmailClientID := strings.TrimSpace(getenv("GMAIL_CLIENT_ID"))
	if gmailClientID == "" {
		gmailClientID = strings.TrimSpace(authCfg.GoogleClientID)
	}
	gmailClientSecret := strings.TrimSpace(getenv("GMAIL_CLIENT_SECRET"))
	if gmailClientSecret == "" {
		gmailClientSecret = strings.TrimSpace(authCfg.GoogleClientSecret)
	}
	gmailTokenURL := strings.TrimSpace(getenv("GMAIL_TOKEN_URL"))
	if gmailTokenURL == "" {
		gmailTokenURL = DefaultGmailTokenURL
	}
	if err := validateHTTPURL("GMAIL_TOKEN_URL", gmailTokenURL, env == EnvProduction); err != nil {
		return SMTPConfig{}, err
	}
	gmailSendURL := strings.TrimSpace(getenv("GMAIL_SEND_URL"))
	if gmailSendURL == "" {
		gmailSendURL = DefaultGmailSendURL
	}
	if err := validateHTTPURL("GMAIL_SEND_URL", gmailSendURL, env == EnvProduction); err != nil {
		return SMTPConfig{}, err
	}

	fromAddr := strings.TrimSpace(getenv("SMTP_FROM"))
	if fromAddr != "" && !isValidEmailAddress(fromAddr) {
		return SMTPConfig{}, errors.New("SMTP_FROM must be a valid email address")
	}

	// Validate explicit transport modes and active credentials.
	if transport == EmailTransportGmailAPI {
		if gmailRefreshToken == "" {
			return SMTPConfig{}, errors.New("GMAIL_REFRESH_TOKEN is required when EMAIL_TRANSPORT=gmail_api")
		}
	}
	if transport == EmailTransportSMTP {
		if host == "" {
			return SMTPConfig{}, errors.New("SMTP_HOST is required when EMAIL_TRANSPORT=smtp")
		}
	}

	usesGmailAPI := (transport == EmailTransportGmailAPI) || (transport == EmailTransportAuto && gmailRefreshToken != "")
	usesSMTP := (transport == EmailTransportSMTP) || (transport == EmailTransportAuto && host != "")

	if usesGmailAPI {
		if gmailClientID == "" || gmailClientSecret == "" {
			return SMTPConfig{}, errors.New("GMAIL_CLIENT_ID/GMAIL_CLIENT_SECRET (or GOOGLE_CLIENT_ID/GOOGLE_CLIENT_SECRET) are required for gmail_api transport")
		}
		if fromAddr == "" {
			return SMTPConfig{}, errors.New("SMTP_FROM is required when gmail_api email transport is enabled")
		}
	}
	if usesSMTP && host != "" {
		if fromAddr == "" {
			return SMTPConfig{}, errors.New("SMTP_FROM is required when SMTP_HOST is set")
		}
	}

	fromName := strings.TrimSpace(getenv("SMTP_FROM_NAME"))
	if fromName == "" {
		fromName = "Reqora"
	}
	if len(fromName) > 100 || strings.ContainsAny(fromName, "\r\n") {
		return SMTPConfig{}, errors.New("invalid SMTP_FROM_NAME: must be <= 100 chars without newlines")
	}

	tlsMode, err := parseSMTPTLSMode(getenv("SMTP_TLS_MODE"), env)
	if err != nil {
		return SMTPConfig{}, err
	}

	timeout, err := parseDurationInRange("SMTP_TIMEOUT", getenv("SMTP_TIMEOUT"), 10*time.Second, 2*time.Second, 30*time.Second)
	if err != nil {
		return SMTPConfig{}, err
	}

	debounceWindow, err := parseDurationInRange("SMTP_DEBOUNCE_WINDOW", getenv("SMTP_DEBOUNCE_WINDOW"), 15*time.Minute, time.Minute, 24*time.Hour)
	if err != nil {
		return SMTPConfig{}, err
	}

	workerConcurrency, err := parseIntInRange("SMTP_WORKER_CONCURRENCY", getenv("SMTP_WORKER_CONCURRENCY"), 2, 1, 8)
	if err != nil {
		return SMTPConfig{}, err
	}

	queueSize, err := parseIntInRange("SMTP_QUEUE_SIZE", getenv("SMTP_QUEUE_SIZE"), 128, 16, 1024)
	if err != nil {
		return SMTPConfig{}, err
	}

	maxRetries, err := parseIntInRange("SMTP_MAX_RETRIES", getenv("SMTP_MAX_RETRIES"), 3, 1, 5)
	if err != nil {
		return SMTPConfig{}, err
	}

	appPublicURL := strings.TrimRight(strings.TrimSpace(getenv("APP_PUBLIC_URL")), "/")
	if appPublicURL == "" && len(allowedOrigins) > 0 {
		appPublicURL = allowedOrigins[0]
	}
	if appPublicURL != "" {
		if err := validateHTTPURL("APP_PUBLIC_URL", appPublicURL, env == EnvProduction); err != nil {
			return SMTPConfig{}, err
		}
	}

	return SMTPConfig{
		Transport:         transport,
		Host:              host,
		Port:              port,
		Username:          username,
		Password:          password,
		FromAddress:       fromAddr,
		FromName:          fromName,
		TLSMode:           tlsMode,
		Timeout:           timeout,
		DebounceWindow:    debounceWindow,
		WorkerConcurrency: workerConcurrency,
		QueueSize:         queueSize,
		MaxRetries:        maxRetries,
		AppPublicURL:      appPublicURL,
		GmailClientID:     gmailClientID,
		GmailClientSecret: gmailClientSecret,
		GmailRefreshToken: gmailRefreshToken,
		GmailTokenURL:     gmailTokenURL,
		GmailSendURL:      gmailSendURL,
	}, nil
}

// parseEmailTransportMode parses EMAIL_TRANSPORT (auto | gmail_api | smtp | noop).
func parseEmailTransportMode(raw string) (EmailTransportMode, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return EmailTransportAuto, nil
	}
	switch EmailTransportMode(v) {
	case EmailTransportAuto, EmailTransportGmailAPI, EmailTransportSMTP, EmailTransportNoop:
		return EmailTransportMode(v), nil
	default:
		return "", errors.New("invalid EMAIL_TRANSPORT: must be auto, gmail_api, smtp, or noop")
	}
}

// parseSMTPTLSMode parses SMTP_TLS_MODE (starttls | ssl | none) and blocks
// plaintext SMTP ("none") in production environments.
func parseSMTPTLSMode(raw string, env Env) (SMTPTLSMode, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return SMTPTLSModeStartTLS, nil
	}
	switch SMTPTLSMode(v) {
	case SMTPTLSModeStartTLS:
		return SMTPTLSModeStartTLS, nil
	case SMTPTLSModeSSL:
		return SMTPTLSModeSSL, nil
	case SMTPTLSModeNone:
		if env == EnvProduction {
			return "", errors.New("SMTP_TLS_MODE=none is not allowed in production")
		}
		return SMTPTLSModeNone, nil
	default:
		return "", errors.New("invalid SMTP_TLS_MODE: must be starttls, ssl, or none")
	}
}

// loadWSConfig reads and validates WebSocket ticket, heartbeat, rate-limit,
// and Render-friendly connection cap settings.
func loadWSConfig(getenv func(string) string, env Env) (WSConfig, error) {
	publicURL := strings.TrimSpace(getenv("WS_PUBLIC_URL"))
	if publicURL != "" {
		if err := validateWSURL("WS_PUBLIC_URL", publicURL, env == EnvProduction); err != nil {
			return WSConfig{}, err
		}
	}

	ticketTTL, err := parseDurationInRange("WS_TICKET_TTL", getenv("WS_TICKET_TTL"), 30*time.Second, 10*time.Second, 120*time.Second)
	if err != nil {
		return WSConfig{}, err
	}
	pingInterval, err := parseDurationInRange("WS_PING_INTERVAL", getenv("WS_PING_INTERVAL"), 25*time.Second, 5*time.Second, 120*time.Second)
	if err != nil {
		return WSConfig{}, err
	}
	pongTimeout, err := parseDurationInRange("WS_PONG_TIMEOUT", getenv("WS_PONG_TIMEOUT"), 60*time.Second, 10*time.Second, 300*time.Second)
	if err != nil {
		return WSConfig{}, err
	}
	if pongTimeout <= pingInterval {
		return WSConfig{}, errors.New("invalid WS_PONG_TIMEOUT: must be greater than WS_PING_INTERVAL")
	}
	writeTimeout, err := parseDurationInRange("WS_WRITE_TIMEOUT", getenv("WS_WRITE_TIMEOUT"), 10*time.Second, time.Second, 60*time.Second)
	if err != nil {
		return WSConfig{}, err
	}

	maxMessageBytes, err := parseIntInRange("WS_MAX_MESSAGE_BYTES", getenv("WS_MAX_MESSAGE_BYTES"), 8192, 1024, 65536)
	if err != nil {
		return WSConfig{}, err
	}
	sendQueueSize, err := parseIntInRange("WS_SEND_QUEUE_SIZE", getenv("WS_SEND_QUEUE_SIZE"), 64, 8, 512)
	if err != nil {
		return WSConfig{}, err
	}
	maxConnsPerUser, err := parseIntInRange("WS_MAX_CONNS_PER_USER", getenv("WS_MAX_CONNS_PER_USER"), 8, 1, 32)
	if err != nil {
		return WSConfig{}, err
	}
	maxTotalConns, err := parseIntInRange("WS_MAX_TOTAL_CONNS", getenv("WS_MAX_TOTAL_CONNS"), 500, 10, 5000)
	if err != nil {
		return WSConfig{}, err
	}
	maxSubsPerConn, err := parseIntInRange("WS_MAX_SUBSCRIPTIONS_PER_CONN", getenv("WS_MAX_SUBSCRIPTIONS_PER_CONN"), 20, 1, 100)
	if err != nil {
		return WSConfig{}, err
	}
	inboundRate, err := parseIntInRange("WS_INBOUND_RATE_PER_SEC", getenv("WS_INBOUND_RATE_PER_SEC"), 20, 1, 200)
	if err != nil {
		return WSConfig{}, err
	}
	inboundBurst, err := parseIntInRange("WS_INBOUND_BURST", getenv("WS_INBOUND_BURST"), 40, 1, 400)
	if err != nil {
		return WSConfig{}, err
	}
	ticketRatePerMin, err := parseIntInRange("RATE_LIMIT_WS_TICKET_USER_PER_MIN", getenv("RATE_LIMIT_WS_TICKET_USER_PER_MIN"), 30, 1, 600)
	if err != nil {
		return WSConfig{}, err
	}
	ticketBurst, err := parseIntInRange("RATE_LIMIT_WS_TICKET_USER_BURST", getenv("RATE_LIMIT_WS_TICKET_USER_BURST"), 10, 1, 100)
	if err != nil {
		return WSConfig{}, err
	}

	return WSConfig{
		PublicURL:               publicURL,
		TicketTTL:               ticketTTL,
		PingInterval:            pingInterval,
		PongTimeout:             pongTimeout,
		WriteTimeout:            writeTimeout,
		MaxMessageBytes:         int64(maxMessageBytes),
		SendQueueSize:           sendQueueSize,
		MaxConnsPerUser:         maxConnsPerUser,
		MaxTotalConns:           maxTotalConns,
		MaxSubscriptionsPerConn: maxSubsPerConn,
		InboundRatePerSec:       inboundRate,
		InboundBurst:            inboundBurst,
		RateLimitTicketPerMin:   ticketRatePerMin,
		RateLimitTicketBurst:    ticketBurst,
	}, nil
}

// validateWSURL verifies raw is an absolute ws(s) URL without userinfo,
// query parameters, or fragments, requiring wss:// in production.
func validateWSURL(name, raw string, requireWSS bool) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid %s: malformed URL", name)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if requireWSS {
		if scheme != "wss" {
			return fmt.Errorf("invalid %s: must use wss in production", name)
		}
	} else if scheme != "ws" && scheme != "wss" {
		return fmt.Errorf("invalid %s: must use ws or wss", name)
	}
	if parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("invalid %s: must include a host without credentials, query, or fragment", name)
	}
	return nil
}

const (
	// DefaultTurnstileVerifyURL is Cloudflare's production Turnstile Siteverify endpoint.
	DefaultTurnstileVerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
	// CloudflareDummyTurnstileSiteKey is Cloudflare's official always-pass test
	// site key used strictly as a local development/test default.
	CloudflareDummyTurnstileSiteKey = "1x00000000000000000000AA"
	// CloudflareDummyTurnstileSecretKey is Cloudflare's official always-pass test
	// secret key used strictly as a local development/test default.
	CloudflareDummyTurnstileSecretKey = "1x0000000000000000000000000000000AA"
)

// isKnownDummyTurnstileKey reports whether key matches any of Cloudflare's
// publicly documented test-only Turnstile site or secret keys.
func isKnownDummyTurnstileKey(key string) bool {
	switch strings.TrimSpace(key) {
	case "1x00000000000000000000AA",
		"2x00000000000000000000AB",
		"3x00000000000000000000FF",
		"1x0000000000000000000000000000000AA",
		"2x0000000000000000000000000000000AA",
		"3x0000000000000000000000000000000AA":
		return true
	default:
		return false
	}
}

// loadTurnstileConfig reads and validates Cloudflare Turnstile settings and
// invite-endpoint IP rate limits. Production requires real non-dummy keys and
// an HTTPS verification URL.
func loadTurnstileConfig(getenv func(string) string, env Env) (TurnstileConfig, error) {
	siteKey := strings.TrimSpace(getenv("TURNSTILE_SITE_KEY"))
	secretKey := strings.TrimSpace(getenv("TURNSTILE_SECRET_KEY"))

	if env == EnvProduction {
		if siteKey == "" {
			return TurnstileConfig{}, errors.New("TURNSTILE_SITE_KEY is required in production")
		}
		if secretKey == "" {
			return TurnstileConfig{}, errors.New("TURNSTILE_SECRET_KEY is required in production")
		}
		if isKnownDummyTurnstileKey(siteKey) {
			return TurnstileConfig{}, errors.New("TURNSTILE_SITE_KEY cannot use a Cloudflare test dummy key in production")
		}
		if isKnownDummyTurnstileKey(secretKey) {
			return TurnstileConfig{}, errors.New("TURNSTILE_SECRET_KEY cannot use a Cloudflare test dummy key in production")
		}
	} else {
		if siteKey == "" {
			siteKey = CloudflareDummyTurnstileSiteKey
		}
		if secretKey == "" {
			secretKey = CloudflareDummyTurnstileSecretKey
		}
	}

	verifyURL := strings.TrimSpace(getenv("TURNSTILE_VERIFY_URL"))
	if verifyURL == "" {
		verifyURL = DefaultTurnstileVerifyURL
	}
	if err := validateHTTPURL("TURNSTILE_VERIFY_URL", verifyURL, env == EnvProduction); err != nil {
		return TurnstileConfig{}, err
	}

	var allowedHostnames []string
	if rawHosts := strings.TrimSpace(getenv("TURNSTILE_ALLOWED_HOSTNAMES")); rawHosts != "" {
		for _, part := range strings.Split(rawHosts, ",") {
			host := strings.ToLower(strings.TrimSpace(part))
			if host == "" {
				continue
			}
			if strings.ContainsAny(host, "/:@ \t\r\n") {
				return TurnstileConfig{}, errors.New("TURNSTILE_ALLOWED_HOSTNAMES must contain bare hostnames without scheme, path, or port")
			}
			allowedHostnames = append(allowedHostnames, host)
		}
	}

	ratePerMin, err := parseIntInRange("RATE_LIMIT_INVITE_IP_PER_MIN", getenv("RATE_LIMIT_INVITE_IP_PER_MIN"), 30, 1, 1000)
	if err != nil {
		return TurnstileConfig{}, err
	}
	rateBurst, err := parseIntInRange("RATE_LIMIT_INVITE_IP_BURST", getenv("RATE_LIMIT_INVITE_IP_BURST"), 10, 1, 200)
	if err != nil {
		return TurnstileConfig{}, err
	}

	return TurnstileConfig{
		SiteKey:                 siteKey,
		SecretKey:               secretKey,
		VerifyURL:               verifyURL,
		AllowedHostnames:        allowedHostnames,
		RateLimitInviteIPPerMin: ratePerMin,
		RateLimitInviteIPBurst:  rateBurst,
	}, nil
}

const (
	defaultGoogleAuthURL  = "https://accounts.google.com/o/oauth2/v2/auth"
	defaultGoogleTokenURL = "https://oauth2.googleapis.com/token"
	defaultGoogleJWKSURL  = "https://www.googleapis.com/oauth2/v3/certs"
	// devFallbackOAuthStateSecret is used strictly in development/test when
	// OAUTH_STATE_SECRET is not explicitly provided. Production requires an
	// explicit secret of at least 32 characters.
	devFallbackOAuthStateSecret = "reqora-dev-only-oauth-state-secret-do-not-use-in-prod"
)

// loadAuthConfig reads and validates authentication, OAuth 2.0, session
// lifetime, auth rate-limiting, and non-production OAuth stub settings.
func loadAuthConfig(getenv func(string) string, env Env) (AuthConfig, error) {
	googleClientID := strings.TrimSpace(getenv("GOOGLE_CLIENT_ID"))
	googleClientSecret := strings.TrimSpace(getenv("GOOGLE_CLIENT_SECRET"))

	googleRedirectURL := strings.TrimSpace(getenv("GOOGLE_REDIRECT_URL"))
	if googleRedirectURL == "" {
		if env == EnvProduction {
			return AuthConfig{}, errors.New("GOOGLE_REDIRECT_URL is required in production")
		}
		googleRedirectURL = "http://localhost:5173/api/auth/google/callback"
	}
	if err := validateHTTPURL("GOOGLE_REDIRECT_URL", googleRedirectURL, env == EnvProduction); err != nil {
		return AuthConfig{}, err
	}

	if env == EnvProduction {
		if googleClientID == "" {
			return AuthConfig{}, errors.New("GOOGLE_CLIENT_ID is required in production")
		}
		if googleClientSecret == "" {
			return AuthConfig{}, errors.New("GOOGLE_CLIENT_SECRET is required in production")
		}
	}

	oauthStateSecret := strings.TrimSpace(getenv("OAUTH_STATE_SECRET"))
	if oauthStateSecret == "" {
		if env == EnvProduction {
			return AuthConfig{}, errors.New("OAUTH_STATE_SECRET is required in production")
		}
		oauthStateSecret = devFallbackOAuthStateSecret
	} else if len(oauthStateSecret) < 32 {
		return AuthConfig{}, errors.New("OAUTH_STATE_SECRET must be at least 32 characters")
	}

	ownerEmail := strings.ToLower(strings.TrimSpace(getenv("OWNER_EMAIL")))
	if ownerEmail == "" {
		if env == EnvProduction {
			return AuthConfig{}, errors.New("OWNER_EMAIL is required in production")
		}
	} else if !isValidEmailAddress(ownerEmail) {
		return AuthConfig{}, errors.New("OWNER_EMAIL must be a valid email address")
	}

	sessionAbsoluteTTL, err := parseDurationInRange("SESSION_ABSOLUTE_TTL", getenv("SESSION_ABSOLUTE_TTL"), 168*time.Hour, time.Hour, 720*time.Hour)
	if err != nil {
		return AuthConfig{}, err
	}
	sessionIdleTTL, err := parseDurationInRange("SESSION_IDLE_TTL", getenv("SESSION_IDLE_TTL"), 24*time.Hour, 5*time.Minute, sessionAbsoluteTTL)
	if err != nil {
		return AuthConfig{}, err
	}
	sessionLastSeenInterval, err := parseDurationInRange("SESSION_LAST_SEEN_UPDATE_INTERVAL", getenv("SESSION_LAST_SEEN_UPDATE_INTERVAL"), 5*time.Minute, 10*time.Second, sessionIdleTTL)
	if err != nil {
		return AuthConfig{}, err
	}

	rateLimitAuthIPPerMin, err := parseIntInRange("RATE_LIMIT_AUTH_IP_PER_MIN", getenv("RATE_LIMIT_AUTH_IP_PER_MIN"), 20, 1, 1000)
	if err != nil {
		return AuthConfig{}, err
	}
	rateLimitAuthIPBurst, err := parseIntInRange("RATE_LIMIT_AUTH_IP_BURST", getenv("RATE_LIMIT_AUTH_IP_BURST"), 10, 1, 200)
	if err != nil {
		return AuthConfig{}, err
	}

	enableTestStub, err := parseBool("ENABLE_TEST_OAUTH_STUB", getenv("ENABLE_TEST_OAUTH_STUB"), false)
	if err != nil {
		return AuthConfig{}, err
	}
	testStubSecret := strings.TrimSpace(getenv("TEST_OAUTH_STUB_SECRET"))

	if env == EnvProduction && enableTestStub {
		return AuthConfig{}, errors.New("ENABLE_TEST_OAUTH_STUB cannot be enabled in production")
	}
	if enableTestStub && len(testStubSecret) < 16 {
		return AuthConfig{}, errors.New("TEST_OAUTH_STUB_SECRET must be at least 16 characters when ENABLE_TEST_OAUTH_STUB is enabled")
	}
	if env == EnvProduction {
		// Never retain a stub secret in production config even if accidentally present.
		testStubSecret = ""
	}

	return AuthConfig{
		GoogleClientID:                googleClientID,
		GoogleClientSecret:            googleClientSecret,
		GoogleRedirectURL:             googleRedirectURL,
		GoogleAuthURL:                 defaultGoogleAuthURL,
		GoogleTokenURL:                defaultGoogleTokenURL,
		GoogleJWKSURL:                 defaultGoogleJWKSURL,
		OAuthStateSecret:              oauthStateSecret,
		OwnerEmail:                    ownerEmail,
		SessionAbsoluteTTL:            sessionAbsoluteTTL,
		SessionIdleTTL:                sessionIdleTTL,
		SessionLastSeenUpdateInterval: sessionLastSeenInterval,
		RateLimitAuthIPPerMin:         rateLimitAuthIPPerMin,
		RateLimitAuthIPBurst:          rateLimitAuthIPBurst,
		EnableTestOAuthStub:           enableTestStub,
		TestOAuthStubSecret:           testStubSecret,
	}, nil
}

// validateHTTPURL verifies raw is an absolute http(s) URL with a non-empty host
// and enforces https when requireHTTPS is true.
func validateHTTPURL(name, raw string, requireHTTPS bool) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid %s: malformed URL", name)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if requireHTTPS {
		if scheme != "https" {
			return fmt.Errorf("invalid %s: must use https in production", name)
		}
	} else if scheme != "http" && scheme != "https" {
		return fmt.Errorf("invalid %s: must use http or https", name)
	}
	if parsed.Host == "" || parsed.User != nil {
		return fmt.Errorf("invalid %s: must include a host without embedded credentials", name)
	}
	return nil
}

// isValidEmailAddress performs strict structural email validation suitable for
// OWNER_EMAIL configuration.
func isValidEmailAddress(email string) bool {
	if len(email) < 3 || len(email) > 320 || strings.ContainsAny(email, " \t\r\n") {
		return false
	}
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" || domain == "" || strings.Contains(domain, "@") {
		return false
	}
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return false
	}
	return true
}

// parseDurationInRange parses an optional Go duration string and checks that
// it lies within [minVal, maxVal].
func parseDurationInRange(name, raw string, defaultVal, minVal, maxVal time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return defaultVal, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("invalid %s: must be a valid duration", name)
	}
	if d < minVal || d > maxVal {
		return 0, fmt.Errorf("invalid %s: must be between %s and %s", name, minVal, maxVal)
	}
	return d, nil
}

// parseBool parses an optional boolean environment variable ("true"/"false").
func parseBool(name, raw string, defaultVal bool) (bool, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return defaultVal, nil
	}
	switch v {
	case "true", "1":
		return true, nil
	case "false", "0":
		return false, nil
	default:
		return false, fmt.Errorf("invalid %s: must be true or false", name)
	}
}

// NormalizeOrigin validates and canonicalizes a browser origin string into
// lowercase "scheme://host[:port]" form, stripping default ports (80/443).
// It rejects wildcards, "null", credentials, paths, query strings, and fragments.
func NormalizeOrigin(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("origin cannot be empty")
	}
	if strings.Contains(trimmed, "*") || strings.EqualFold(trimmed, "null") {
		return "", fmt.Errorf("disallowed origin %q", trimmed)
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("malformed origin %q", trimmed)
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("invalid origin scheme %q: must be http or https", parsed.Scheme)
	}
	if parsed.User != nil || parsed.Opaque != "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("origin %q must contain only scheme, host, and optional port", trimmed)
	}

	hostname := strings.ToLower(parsed.Hostname())
	if hostname == "" {
		return "", fmt.Errorf("origin %q is missing a host", trimmed)
	}

	port := parsed.Port()
	if port != "" {
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 {
			return "", fmt.Errorf("origin %q has an invalid port", trimmed)
		}
		if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
			port = ""
		}
	}

	// Preserve IPv6 literal brackets when reconstructing the canonical host.
	host := hostname
	if strings.Contains(hostname, ":") {
		host = "[" + hostname + "]"
	}
	if port != "" {
		return fmt.Sprintf("%s://%s:%s", scheme, host, port), nil
	}
	return fmt.Sprintf("%s://%s", scheme, host), nil
}

// parseAllowedOrigins parses comma-separated browser origins, applying safe
// local defaults in development/test and enforcing non-empty HTTPS-only
// origins in production.
func parseAllowedOrigins(raw string, env Env) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if env == EnvProduction {
			return nil, errors.New("ALLOWED_ORIGINS is required in production")
		}
		return []string{"http://localhost:5173", "http://localhost:8080"}, nil
	}

	parts := strings.Split(trimmed, ",")
	seen := make(map[string]struct{}, len(parts))
	origins := make([]string, 0, len(parts))

	for _, part := range parts {
		candidate := strings.TrimSpace(part)
		if candidate == "" {
			continue
		}
		norm, err := NormalizeOrigin(candidate)
		if err != nil {
			return nil, fmt.Errorf("invalid ALLOWED_ORIGINS entry: %w", err)
		}
		if env == EnvProduction && !strings.HasPrefix(norm, "https://") {
			return nil, fmt.Errorf("invalid ALLOWED_ORIGINS entry %q: production origins must use https", norm)
		}
		if _, dup := seen[norm]; !dup {
			seen[norm] = struct{}{}
			origins = append(origins, norm)
		}
	}

	if len(origins) == 0 {
		return nil, errors.New("ALLOWED_ORIGINS must contain at least one valid origin")
	}
	return origins, nil
}

// parseNonNegativeDuration parses an optional Go duration string and guarantees
// it is zero or positive.
func parseNonNegativeDuration(name, raw string, defaultVal time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return defaultVal, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("invalid %s: must be a non-negative duration", name)
	}
	return d, nil
}

// parseEnv validates APP_ENV against the allowed environment modes.
func parseEnv(raw string) (Env, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return EnvDevelopment, nil
	}
	switch Env(v) {
	case EnvDevelopment, EnvTest, EnvProduction:
		return Env(v), nil
	default:
		return "", fmt.Errorf("invalid APP_ENV %q: must be one of development, test, production", raw)
	}
}

// parseLogLevel validates LOG_LEVEL against supported slog severities.
func parseLogLevel(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return "info", nil
	}
	switch v {
	case "debug", "info", "warn", "error":
		return v, nil
	default:
		return "", fmt.Errorf("invalid LOG_LEVEL %q: must be one of debug, info, warn, error", raw)
	}
}

// parseQueryExecMode validates DB_QUERY_EXEC_MODE for PgBouncer compatibility.
func parseQueryExecMode(raw string) (QueryExecMode, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return QueryExecModeCacheDescribe, nil
	}
	switch QueryExecMode(v) {
	case QueryExecModeCacheDescribe, QueryExecModeSimpleProtocol:
		return QueryExecMode(v), nil
	default:
		return "", fmt.Errorf("invalid DB_QUERY_EXEC_MODE %q: must be cache_describe or simple_protocol", raw)
	}
}

// parseIntInRange parses an optional integer environment variable and verifies
// it falls within [minVal, maxVal].
func parseIntInRange(name, raw string, defaultVal, minVal, maxVal int) (int, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return defaultVal, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("invalid %s: must be an integer", name)
	}
	if n < minVal || n > maxVal {
		return 0, fmt.Errorf("invalid %s: must be between %d and %d", name, minVal, maxVal)
	}
	return n, nil
}

// parsePositiveDuration parses an optional Go duration string and guarantees it
// is strictly greater than zero.
func parsePositiveDuration(name, raw string, defaultVal time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return defaultVal, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid %s: must be a positive duration", name)
	}
	return d, nil
}

// validateProductionTLS verifies that a PostgreSQL connection string explicitly
// requires TLS (sslmode=require, verify-ca, or verify-full) without ever
// returning the raw DSN in error messages.
func validateProductionTLS(varName, dsn string) error {
	sslMode, err := extractSSLMode(dsn)
	if err != nil {
		return fmt.Errorf("%s is invalid: %w", varName, err)
	}
	switch strings.ToLower(sslMode) {
	case "require", "verify-ca", "verify-full":
		return nil
	default:
		return fmt.Errorf("%s must enforce TLS in production (sslmode=require, verify-ca, or verify-full)", varName)
	}
}

// extractSSLMode extracts the sslmode option from either a postgres:// URL or
// a libpq keyword=value connection string.
func extractSSLMode(dsn string) (string, error) {
	lower := strings.ToLower(dsn)
	if strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://") {
		parsed, err := url.Parse(dsn)
		if err != nil {
			return "", errors.New("malformed PostgreSQL URL")
		}
		return strings.TrimSpace(parsed.Query().Get("sslmode")), nil
	}

	for _, field := range strings.Fields(dsn) {
		k, v, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k), "sslmode") {
			return strings.Trim(strings.TrimSpace(v), `"'`), nil
		}
	}
	return "", nil
}
