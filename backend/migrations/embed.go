// Package migrations holds the database schema changes, compiled into the server so one image
// carries both the program and the schema it needs.
package migrations

import "embed"

// Files is every migration, NNNN_name.up.sql and NNNN_name.down.sql.
//
//go:embed *.sql
var Files embed.FS
