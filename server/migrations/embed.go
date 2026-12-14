package migrations

import "embed"

// Files is server/migrations, built in: the store runs what Postgres hasn't had yet.
//
//go:embed *.sql
var Files embed.FS
