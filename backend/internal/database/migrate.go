package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"reqora/backend/migrations"
)

// MigrationStatusSummary represents the state of a single versioned migration.
type MigrationStatusSummary struct {
	Version int64
	Path    string
	State   string
}

// MigrateUp applies all pending up migrations against the direct PostgreSQL
// connection string in migrationURL.
func MigrateUp(ctx context.Context, migrationURL string) ([]*goose.MigrationResult, error) {
	provider, db, err := newMigrationProvider(ctx, migrationURL)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	results, err := provider.Up(ctx)
	if err != nil {
		return nil, fmt.Errorf("apply migrations up: %w", err)
	}
	return results, nil
}

// MigrateDown rolls back the most recently applied migration.
func MigrateDown(ctx context.Context, migrationURL string) (*goose.MigrationResult, error) {
	provider, db, err := newMigrationProvider(ctx, migrationURL)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	result, err := provider.Down(ctx)
	if err != nil {
		return nil, fmt.Errorf("rollback latest migration: %w", err)
	}
	return result, nil
}

// MigrateDownAll rolls back all applied migrations to version 0.
// Callers must enforce environment guards before invoking this in production.
func MigrateDownAll(ctx context.Context, migrationURL string) ([]*goose.MigrationResult, error) {
	provider, db, err := newMigrationProvider(ctx, migrationURL)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	results, err := provider.DownTo(ctx, 0)
	if err != nil {
		return nil, fmt.Errorf("rollback all migrations: %w", err)
	}
	return results, nil
}

// MigrateStatus reports the applied/pending status of every embedded migration
// and writes a human-readable summary to out when non-nil.
func MigrateStatus(ctx context.Context, migrationURL string, out io.Writer) ([]MigrationStatusSummary, error) {
	provider, db, err := newMigrationProvider(ctx, migrationURL)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	statuses, err := provider.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("query migration status: %w", err)
	}

	summaries := make([]MigrationStatusSummary, 0, len(statuses))
	for _, st := range statuses {
		summary := MigrationStatusSummary{
			Version: st.Source.Version,
			Path:    st.Source.Path,
			State:   string(st.State),
		}
		summaries = append(summaries, summary)
		if out != nil {
			fmt.Fprintf(out, "%05d  %-8s  %s\n", summary.Version, summary.State, summary.Path)
		}
	}
	return summaries, nil
}

// newMigrationProvider opens a direct database/sql connection via pgx/stdlib
// and constructs an isolated goose.Provider backed by embedded SQL migrations.
func newMigrationProvider(ctx context.Context, migrationURL string) (*goose.Provider, *sql.DB, error) {
	if migrationURL == "" {
		return nil, nil, errors.New("migration database URL is required")
	}

	host, port := parseSafeTarget(migrationURL)
	includeTarget := isLocalDiagnosticEnv(diagnosticEnvFromContext(ctx))

	db, err := sql.Open("pgx", migrationURL)
	if err != nil {
		return nil, nil, errors.New("failed to open PostgreSQL migration connection")
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, nil, formatConnectError(
			"failed to connect to PostgreSQL for migrations",
			host,
			port,
			includeTarget,
			err,
		)
	}

	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		db.Close()
		return nil, nil, fmt.Errorf("initialize migration provider: %w", err)
	}
	return provider, db, nil
}
