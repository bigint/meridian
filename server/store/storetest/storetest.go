// Package storetest opens a real Postgres database for a test.
package storetest

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/store"
)

// URLEnv names a Postgres server the tests may make databases on. Without it they are skipped.
const URLEnv = "MERIDIAN_TEST_DATABASE_URL"

// Open is a store on a new database, migrated and dropped after the test.
func Open(t *testing.T) *store.Store {
	t.Helper()
	server := os.Getenv(URLEnv)
	if server == "" {
		t.Skip(URLEnv + " isn't set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, server)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(ctx) })
	name := "test_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	at, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	at.Path = "/" + name
	opened, err := store.Open(ctx, at.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(opened.Close)
	return opened
}
