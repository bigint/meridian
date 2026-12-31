package store_test

import (
	"context"
	"testing"

	"github.com/bigint/meridian/server/store/storetest"
)

// Every migration applies to an empty Postgres.
func TestMigrates(t *testing.T) {
	opened := storetest.Open(t)
	var applied int
	if err := opened.Read().QueryRow(context.Background(), "SELECT count(*) FROM schema_migrations").Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied == 0 {
		t.Fatal("no migration was applied")
	}
}
