// Package migrations embeds Reqora's versioned PostgreSQL SQL migration files
// so both cmd/migrate and integration tests execute the exact same schema.
package migrations

import "embed"

// FS holds all embedded SQL migration files in this directory.
//
//go:embed *.sql
var FS embed.FS
