package database

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"reqora/backend/internal/config"
)

type funcChecker func(ctx context.Context) error

func (f funcChecker) Check(ctx context.Context) error {
	return f(ctx)
}

func TestBuildPoolConfig_NeonDefaultsAndPgBouncerModes(t *testing.T) {
	cfg := config.DBConfig{
		URL:             "postgres://reqora_app:secret@ep-demo-pooler.aws.neon.tech/neondb?sslmode=require",
		MinConns:        0,
		MaxConns:        8,
		MaxConnIdleTime: 2 * time.Minute,
		MaxConnLifetime: 30 * time.Minute,
		ConnectTimeout:  10 * time.Second,
		QueryExecMode:   config.QueryExecModeCacheDescribe,
	}

	poolCfg, err := BuildPoolConfig(cfg)
	if err != nil {
		t.Fatalf("BuildPoolConfig() failed: %v", err)
	}
	if poolCfg.MinConns != 0 || poolCfg.MaxConns != 8 {
		t.Fatalf("expected MinConns=0 MaxConns=8, got %d / %d", poolCfg.MinConns, poolCfg.MaxConns)
	}
	if poolCfg.MaxConnIdleTime != 2*time.Minute || poolCfg.MaxConnLifetime != 30*time.Minute {
		t.Fatalf("unexpected pool idle/lifetime: %v / %v", poolCfg.MaxConnIdleTime, poolCfg.MaxConnLifetime)
	}
	if poolCfg.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeCacheDescribe {
		t.Fatalf("expected QueryExecModeCacheDescribe, got %v", poolCfg.ConnConfig.DefaultQueryExecMode)
	}

	cfg.QueryExecMode = config.QueryExecModeSimpleProtocol
	poolCfg, err = BuildPoolConfig(cfg)
	if err != nil {
		t.Fatalf("BuildPoolConfig(simple_protocol) failed: %v", err)
	}
	if poolCfg.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeSimpleProtocol {
		t.Fatalf("expected QueryExecModeSimpleProtocol, got %v", poolCfg.ConnConfig.DefaultQueryExecMode)
	}
}

func TestCheckHealth_EnforcesTimeout(t *testing.T) {
	err := CheckHealth(context.Background(), funcChecker(func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}), 25*time.Millisecond)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
}

type fakeTimeoutNetError struct{}

func (fakeTimeoutNetError) Error() string   { return "i/o timeout for postgres://user:secret@host/db" }
func (fakeTimeoutNetError) Timeout() bool   { return true }
func (fakeTimeoutNetError) Temporary() bool { return true }

func TestClassifyConnectError_AllowlistedCategories(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		want      string
		forbidden []string
	}{
		{
			name: "context deadline exceeded",
			err:  fmt.Errorf("ping failed: %w", context.DeadlineExceeded),
			want: "connection timed out",
		},
		{
			name: "net timeout error",
			err:  fakeTimeoutNetError{},
			want: "connection timed out",
			forbidden: []string{
				"secret",
				"postgres://",
			},
		},
		{
			name: "context canceled",
			err:  fmt.Errorf("aborted: %w", context.Canceled),
			want: "connection canceled",
		},
		{
			name: "unix econnrefused",
			err:  &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED},
			want: "connection refused (is PostgreSQL running and listening on the configured host/port?)",
		},
		{
			name: "windows wsaeconnrefused",
			err:  &net.OpError{Op: "dial", Net: "tcp", Err: wsaeConnRefused},
			want: "connection refused (is PostgreSQL running and listening on the configured host/port?)",
		},
		{
			name: "winsock actively refused text",
			err:  &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connectex: No connection could be made because the target machine actively refused it.")},
			want: "connection refused (is PostgreSQL running and listening on the configured host/port?)",
			forbidden: []string{
				"connectex",
			},
		},
		{
			name: "dns lookup failure",
			err:  &net.DNSError{Err: "no such host", Name: "private-neon.internal"},
			want: "DNS lookup failed",
			forbidden: []string{
				"private-neon.internal",
			},
		},
		{
			name: "tls record header error",
			err:  tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"},
			want: "TLS handshake failed",
		},
		{
			name: "x509 unknown authority",
			err:  x509.UnknownAuthorityError{},
			want: "TLS handshake failed",
		},
		{
			name: "pgx server refused tls",
			err:  errors.New("failed to connect to host: server refused TLS connection"),
			want: "TLS handshake failed",
		},
		{
			name: "pg auth failed 28P01",
			err:  &pgconn.PgError{Code: "28P01", Message: `password authentication failed for user "reqora_app"`},
			want: "authentication failed (SQLSTATE 28P01)",
			forbidden: []string{
				"reqora_app",
			},
		},
		{
			name: "pg auth failed 28000",
			err:  &pgconn.PgError{Code: "28000", Message: `role "secret_role" does not exist`},
			want: "authentication failed (SQLSTATE 28000)",
			forbidden: []string{
				"secret_role",
			},
		},
		{
			name: "pg database missing 3D000",
			err:  &pgconn.PgError{Code: "3D000", Message: `database "reqora_dev" does not exist`},
			want: "database does not exist (SQLSTATE 3D000)",
			forbidden: []string{
				"reqora_dev",
			},
		},
		{
			name: "pg too many connections 53300",
			err:  &pgconn.PgError{Code: "53300", Message: "sorry, too many clients already"},
			want: "too many connections (SQLSTATE 53300)",
		},
		{
			name: "pg other valid sqlstate",
			err:  &pgconn.PgError{Code: "08006", Message: "internal connection failure"},
			want: "PostgreSQL rejected connection (SQLSTATE 08006)",
			forbidden: []string{
				"internal connection failure",
			},
		},
		{
			name: "pg malformed sqlstate rejected",
			err:  &pgconn.PgError{Code: "LEAK_SECRET", Message: "raw"},
			want: "PostgreSQL rejected connection",
			forbidden: []string{
				"LEAK_SECRET",
			},
		},
		{
			name: "unknown fallback strips raw dsn and password",
			err:  errors.New("driver failure on postgres://reqora_app:SuperSecretPass99@ep-demo.neon.tech:5432/neondb?sslmode=require"),
			want: "network or driver error",
			forbidden: []string{
				"SuperSecretPass99",
				"reqora_app",
				"ep-demo.neon.tech",
				"postgres://",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyConnectError(tc.err)
			if got != tc.want {
				t.Fatalf("classifyConnectError() = %q, want %q", got, tc.want)
			}
			for _, bad := range tc.forbidden {
				if strings.Contains(got, bad) {
					t.Fatalf("sanitized reason %q leaked forbidden token %q", got, bad)
				}
			}
		})
	}
}

func TestFormatConnectError_EnvScopingAndContext(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}

	devErr := formatConnectError("failed to connect to PostgreSQL database", "localhost", 5432, isLocalDiagnosticEnv(config.EnvDevelopment), refused)
	if !strings.Contains(devErr.Error(), "at localhost:5432: connection refused") {
		t.Fatalf("expected dev error to include host:port and reason, got %q", devErr.Error())
	}

	testErr := formatConnectError("failed to connect to PostgreSQL database", "127.0.0.1", 5432, isLocalDiagnosticEnv(config.EnvTest), refused)
	if !strings.Contains(testErr.Error(), "at 127.0.0.1:5432: connection refused") {
		t.Fatalf("expected test error to include host:port and reason, got %q", testErr.Error())
	}

	prodErr := formatConnectError("failed to connect to PostgreSQL database", "ep-prod-pooler.aws.neon.tech", 5432, isLocalDiagnosticEnv(config.EnvProduction), refused)
	if strings.Contains(prodErr.Error(), "ep-prod-pooler") || strings.Contains(prodErr.Error(), "5432") {
		t.Fatalf("production error must omit host:port, got %q", prodErr.Error())
	}
	if !strings.HasPrefix(prodErr.Error(), "failed to connect to PostgreSQL database: connection refused") {
		t.Fatalf("unexpected production error format: %q", prodErr.Error())
	}

	unsetErr := formatConnectError("failed to connect to PostgreSQL database", "localhost", 5432, isLocalDiagnosticEnv(""), refused)
	if strings.Contains(unsetErr.Error(), "localhost") {
		t.Fatalf("unset env must fail safely and omit host:port, got %q", unsetErr.Error())
	}

	if got := diagnosticEnvFromContext(WithDiagnosticEnv(context.Background(), config.EnvDevelopment)); got != config.EnvDevelopment {
		t.Fatalf("WithDiagnosticEnv round-trip = %q, want development", got)
	}
	if got := diagnosticEnvFromContext(nil); got != "" {
		t.Fatalf("nil context diagnostic env = %q, want empty", got)
	}
}

func closedLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve ephemeral loopback port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatalf("close reserved loopback port: %v", err)
	}
	return port
}

func TestNewPoolAndMigrate_ClosedLoopbackPortDiagnosticsAndNoSecretLeak(t *testing.T) {
	port := closedLoopbackPort(t)
	secretPass := "SuperSecretPass987654"
	secretUser := "reqora_secret_user"
	dsn := fmt.Sprintf("postgres://%s:%s@127.0.0.1:%d/reqora_dev?sslmode=disable", secretUser, secretPass, port)
	wantTarget := fmt.Sprintf("127.0.0.1:%d", port)

	// 1. Development NewPool includes non-secret host:port + connection refused, zero secrets.
	_, err := NewPool(context.Background(), config.DBConfig{
		Env:             config.EnvDevelopment,
		URL:             dsn,
		MinConns:        0,
		MaxConns:        2,
		MaxConnIdleTime: time.Minute,
		MaxConnLifetime: 5 * time.Minute,
		ConnectTimeout:  2 * time.Second,
		QueryExecMode:   config.QueryExecModeCacheDescribe,
	})
	if err == nil {
		t.Fatalf("expected NewPool against closed port %d to fail", port)
	}
	if !strings.Contains(err.Error(), "at "+wantTarget+": connection refused") {
		t.Fatalf("expected dev NewPool error to include target and connection refused, got %q", err.Error())
	}
	if strings.Contains(err.Error(), secretPass) || strings.Contains(err.Error(), secretUser) {
		t.Fatalf("dev NewPool error leaked credentials: %q", err.Error())
	}

	// 2. Production NewPool omits host:port, retains connection refused, zero secrets.
	_, err = NewPool(context.Background(), config.DBConfig{
		Env:             config.EnvProduction,
		URL:             dsn,
		MinConns:        0,
		MaxConns:        2,
		MaxConnIdleTime: time.Minute,
		MaxConnLifetime: 5 * time.Minute,
		ConnectTimeout:  2 * time.Second,
		QueryExecMode:   config.QueryExecModeCacheDescribe,
	})
	if err == nil {
		t.Fatalf("expected prod NewPool against closed port %d to fail", port)
	}
	if strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), fmt.Sprintf("%d", port)) {
		t.Fatalf("prod NewPool error must omit host:port, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("expected prod NewPool error to include connection refused, got %q", err.Error())
	}
	if strings.Contains(err.Error(), secretPass) || strings.Contains(err.Error(), secretUser) {
		t.Fatalf("prod NewPool error leaked credentials: %q", err.Error())
	}

	// 3. MigrateUp respects WithDiagnosticEnv and strips credentials.
	devCtx, devCancel := context.WithTimeout(WithDiagnosticEnv(context.Background(), config.EnvDevelopment), 2*time.Second)
	defer devCancel()
	_, err = MigrateUp(devCtx, dsn)
	if err == nil {
		t.Fatalf("expected MigrateUp against closed port %d to fail", port)
	}
	if !strings.Contains(err.Error(), "at "+wantTarget+": connection refused") {
		t.Fatalf("expected dev MigrateUp error to include target and connection refused, got %q", err.Error())
	}
	if strings.Contains(err.Error(), secretPass) || strings.Contains(err.Error(), secretUser) {
		t.Fatalf("dev MigrateUp error leaked credentials: %q", err.Error())
	}

	prodCtx, prodCancel := context.WithTimeout(WithDiagnosticEnv(context.Background(), config.EnvProduction), 2*time.Second)
	defer prodCancel()
	_, err = MigrateUp(prodCtx, dsn)
	if err == nil {
		t.Fatalf("expected prod MigrateUp against closed port %d to fail", port)
	}
	if strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), secretPass) || strings.Contains(err.Error(), secretUser) {
		t.Fatalf("prod MigrateUp error leaked target or credentials: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("expected prod MigrateUp error to include connection refused, got %q", err.Error())
	}
}
