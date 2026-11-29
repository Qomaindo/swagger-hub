// Package migrations embeds the SQL migration files applied by db.Migrate.
package migrations

import "embed"

// FS holds every *.sql migration, applied in file-name order.
//
//go:embed *.sql
var FS embed.FS
