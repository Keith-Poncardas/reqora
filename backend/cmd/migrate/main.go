// Command migrate applies, rolls back, or inspects versioned PostgreSQL schema
// migrations using DATABASE_MIGRATION_URL (Neon's direct migration endpoint).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"reqora/backend/internal/config"
	"reqora/backend/internal/database"
	"reqora/backend/internal/logger"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "reqora migrate error: %v\n", err)
		os.Exit(1)
	}
}

// run parses CLI subcommands (up, down, status) and executes embedded SQL
// migrations against DATABASE_MIGRATION_URL.
func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: migrate <up|down|status> [flags]")
	}

	cfg, err := config.LoadMigrate(os.Getenv)
	if err != nil {
		return fmt.Errorf("load migrate config: %w", err)
	}

	log, err := logger.New(cfg.LogLevel, os.Stdout)
	if err != nil {
		return fmt.Errorf("init logger: %w", err)
	}

	ctx, cancel := context.WithTimeout(database.WithDiagnosticEnv(context.Background(), cfg.Env), cfg.ConnectTimeout*3)
	defer cancel()

	switch args[0] {
	case "up":
		results, err := database.MigrateUp(ctx, cfg.MigrationURL)
		if err != nil {
			return err
		}
		log.Info("migrations up completed", "applied_count", len(results), "env", string(cfg.Env))
		return nil

	case "down":
		fs := flag.NewFlagSet("down", flag.ContinueOnError)
		all := fs.Bool("all", false, "roll back all applied migrations (blocked in production)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *all {
			if cfg.Env == config.EnvProduction {
				return errors.New("refusing to execute 'migrate down -all' when APP_ENV=production")
			}
			results, err := database.MigrateDownAll(ctx, cfg.MigrationURL)
			if err != nil {
				return err
			}
			log.Info("all migrations rolled back", "rolled_back_count", len(results), "env", string(cfg.Env))
			return nil
		}

		res, err := database.MigrateDown(ctx, cfg.MigrationURL)
		if err != nil {
			return err
		}
		version := int64(0)
		if res != nil && res.Source != nil {
			version = res.Source.Version
		}
		log.Info("migration down completed", "version", version, "env", string(cfg.Env))
		return nil

	case "status":
		_, err := database.MigrateStatus(ctx, cfg.MigrationURL, os.Stdout)
		return err

	default:
		return fmt.Errorf("unknown subcommand %q: expected up, down, or status", args[0])
	}
}
