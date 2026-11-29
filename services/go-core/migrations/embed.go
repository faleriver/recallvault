// Package migrations embeds RecallVault PostgreSQL SQL migrations into the Go binary.
package migrations

import "embed"

// Files embeds all SQL migrations into the Go binary for zero-config startup.
//
//go:embed *.sql
var Files embed.FS
