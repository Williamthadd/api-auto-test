// Package migrations embeds the numbered golang-migrate SQL files so the
// binaries can apply them without the files being present on disk.
//
// Naming: NNNNNN_description.up.sql / NNNNNN_description.down.sql.
// Create a new pair with `make migrate-create NAME=description`.
package migrations

import "embed"

// FS holds every *.sql migration in this directory.
//
//go:embed *.sql
var FS embed.FS
