// Package database manages Neon PostgreSQL connection pooling (pgxpool),
// bounded-timeout health checks, and embedded SQL schema migrations.
package database

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/config"
)

type diagnosticEnvContextKey struct{}

// wsaeConnRefused is the Windows Winsock error code for WSAECONNREFUSED
// (10061), matched numerically so connection-refused classification works
// cleanly across Windows and Unix builds without platform-specific files.
const wsaeConnRefused syscall.Errno = 10061

// WithDiagnosticEnv attaches env to ctx so connection helpers (such as
// migrations) know whether non-secret host:port diagnostics are permitted.
// Production and unset environments fail safely by omitting host:port.
func WithDiagnosticEnv(ctx context.Context, env config.Env) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, diagnosticEnvContextKey{}, env)
}

// diagnosticEnvFromContext extracts any config.Env stored via WithDiagnosticEnv.
func diagnosticEnvFromContext(ctx context.Context) config.Env {
	if ctx == nil {
		return ""
	}
	env, _ := ctx.Value(diagnosticEnvContextKey{}).(config.Env)
	return env
}

// isLocalDiagnosticEnv reports whether env permits including non-secret
// host:port targets in sanitized database startup errors (development and test
// only; production and unset values default fail-safely to false).
func isLocalDiagnosticEnv(env config.Env) bool {
	return env == config.EnvDevelopment || env == config.EnvTest
}

// HealthChecker defines the minimal database connectivity check contract used
// by HTTP health handlers and tests.
type HealthChecker interface {
	// Check verifies that the backing database responds within the context deadline.
	Check(ctx context.Context) error
}

// PoolPinger adapts a *pgxpool.Pool to the HealthChecker interface using a
// lightweight `SELECT 1` query.
type PoolPinger struct {
	pool *pgxpool.Pool
}

// NewPoolPinger wraps pool as a HealthChecker.
func NewPoolPinger(pool *pgxpool.Pool) *PoolPinger {
	return &PoolPinger{pool: pool}
}

// Check executes a lightweight `SELECT 1` query against the pool.
func (p *PoolPinger) Check(ctx context.Context) error {
	if p == nil || p.pool == nil {
		return errors.New("database pool is not initialized")
	}
	var one int
	if err := p.pool.QueryRow(ctx, "SELECT 1").Scan(&one); err != nil {
		return fmt.Errorf("database health query failed: %w", err)
	}
	return nil
}

// NewPool creates a Neon-safe, PgBouncer-compatible pgxpool.Pool and verifies
// connectivity within cfg.ConnectTimeout. Error messages are sanitized so raw
// database credentials are never returned to callers.
func NewPool(ctx context.Context, cfg config.DBConfig) (*pgxpool.Pool, error) {
	poolCfg, err := BuildPoolConfig(cfg)
	if err != nil {
		return nil, err
	}

	connectCtx, cancel := context.WithTimeout(ctx, cfg.ConnectTimeout)
	defer cancel()

	pool, err := pgxpool.NewWithConfig(connectCtx, poolCfg)
	if err != nil {
		return nil, errors.New("failed to initialize PostgreSQL connection pool")
	}

	if err := pool.Ping(connectCtx); err != nil {
		pool.Close()
		return nil, formatConnectError(
			"failed to connect to PostgreSQL database",
			poolCfg.ConnConfig.Host,
			poolCfg.ConnConfig.Port,
			isLocalDiagnosticEnv(cfg.Env),
			err,
		)
	}

	return pool, nil
}

// BuildPoolConfig translates DBConfig into a pgxpool.Config tuned for Neon
// PostgreSQL auto-suspend and PgBouncer transaction pooling (-pooler).
func BuildPoolConfig(cfg config.DBConfig) (*pgxpool.Config, error) {
	poolCfg, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL connection string")
	}

	poolCfg.MaxConns = cfg.MaxConns
	poolCfg.MinConns = cfg.MinConns
	poolCfg.MaxConnIdleTime = cfg.MaxConnIdleTime
	poolCfg.MaxConnLifetime = cfg.MaxConnLifetime
	poolCfg.ConnConfig.ConnectTimeout = cfg.ConnectTimeout

	switch cfg.QueryExecMode {
	case "", config.QueryExecModeCacheDescribe:
		poolCfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	case config.QueryExecModeSimpleProtocol:
		poolCfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	default:
		return nil, fmt.Errorf("unsupported DB_QUERY_EXEC_MODE %q", cfg.QueryExecMode)
	}

	return poolCfg, nil
}

// CheckHealth runs checker.Check bounded by timeout.
func CheckHealth(ctx context.Context, checker HealthChecker, timeout time.Duration) error {
	if checker == nil {
		return errors.New("health checker is nil")
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	healthCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return checker.Check(healthCtx)
}

// formatConnectError produces a sanitized, credential-free database connection
// error combining prefix, optional non-secret host:port (development/test only),
// and a strictly allowlisted failure classification from classifyConnectError.
// Raw underlying error strings, DSNs, usernames, passwords, and query strings
// are never interpolated into the returned error.
func formatConnectError(prefix, host string, port uint16, includeTarget bool, err error) error {
	reason := classifyConnectError(err)
	trimmedHost := strings.TrimSpace(host)
	if includeTarget && trimmedHost != "" {
		target := trimmedHost
		if port > 0 {
			target = net.JoinHostPort(trimmedHost, strconv.Itoa(int(port)))
		}
		return fmt.Errorf("%s at %s: %s", prefix, target, reason)
	}
	return fmt.Errorf("%s: %s", prefix, reason)
}

// classifyConnectError maps a PostgreSQL or network connection failure into a
// static, credential-free diagnostic reason using a strict allowlist. It never
// echoes raw error text, DSNs, credentials, or server messages.
func classifyConnectError(err error) string {
	if err == nil {
		return "network or driver error"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "connection timed out"
	}
	if errors.Is(err, context.Canceled) {
		return "connection canceled"
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr != nil {
		code := strings.ToUpper(strings.TrimSpace(pgErr.Code))
		switch code {
		case "28P01", "28000":
			return fmt.Sprintf("authentication failed (SQLSTATE %s)", code)
		case "3D000":
			return "database does not exist (SQLSTATE 3D000)"
		case "53300":
			return "too many connections (SQLSTATE 53300)"
		default:
			if isValidSQLState(code) {
				return fmt.Sprintf("PostgreSQL rejected connection (SQLSTATE %s)", code)
			}
			return "PostgreSQL rejected connection"
		}
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "DNS lookup failed"
	}

	if isConnectionRefused(err) {
		return "connection refused (is PostgreSQL running and listening on the configured host/port?)"
	}

	if isTLSError(err) {
		return "TLS handshake failed"
	}

	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "connection timed out"
	}

	return "network or driver error"
}

// isConnectionRefused detects TCP connection refusal across Unix (ECONNREFUSED)
// and Windows (WSAECONNREFUSED / Winsock dial refusal) without echoing raw errors.
func isConnectionRefused(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var errno syscall.Errno
	if errors.As(err, &errno) && errno == wsaeConnRefused {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr != nil && opErr.Op == "dial" && opErr.Err != nil {
		lower := strings.ToLower(opErr.Err.Error())
		if strings.Contains(lower, "connection refused") || strings.Contains(lower, "actively refused") {
			return true
		}
	}
	return false
}

// isTLSError detects TLS/SSL negotiation and X.509 certificate validation
// failures without echoing raw driver or certificate error strings.
func isTLSError(err error) bool {
	var recErr tls.RecordHeaderError
	if errors.As(err, &recErr) {
		return true
	}
	var alertErr tls.AlertError
	if errors.As(err, &alertErr) {
		return true
	}
	var unknownAuth x509.UnknownAuthorityError
	if errors.As(err, &unknownAuth) {
		return true
	}
	var certInvalid x509.CertificateInvalidError
	if errors.As(err, &certInvalid) {
		return true
	}
	var hostErr x509.HostnameError
	if errors.As(err, &hostErr) {
		return true
	}
	var sysRoots x509.SystemRootsError
	if errors.As(err, &sysRoots) {
		return true
	}
	var weakAlg x509.InsecureAlgorithmError
	if errors.As(err, &weakAlg) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "tls:") ||
		strings.Contains(lower, "x509:") ||
		strings.Contains(lower, "server refused tls connection")
}

// isValidSQLState verifies code is a canonical 5-character PostgreSQL SQLSTATE
// token ([0-9A-Z]{5}) before interpolating it into a sanitized error message.
func isValidSQLState(code string) bool {
	if len(code) != 5 {
		return false
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

// parseSafeTarget extracts only the non-secret host and port from a PostgreSQL
// connection string (URI or keyword/value syntax) for dev/test diagnostics.
func parseSafeTarget(dsn string) (string, uint16) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg == nil {
		return "", 0
	}
	return cfg.Host, cfg.Port
}
