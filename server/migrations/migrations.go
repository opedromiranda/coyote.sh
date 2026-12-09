// Package migrations embeds the SQL migrations, so the server and tests can
// apply them without the goose command.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
