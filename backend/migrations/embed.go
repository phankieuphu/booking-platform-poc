// Package migrations embeds the ordered SQL migrations applied by cmd/migrate.
package migrations

import "embed"

// FS holds NNNN_name.up.sql and NNNN_name.down.sql files.
//
//go:embed *.sql
var FS embed.FS
