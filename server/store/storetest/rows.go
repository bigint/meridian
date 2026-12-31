package storetest

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/store"
)

// Exec runs one statement in a write transaction.
func Exec(t *testing.T, st *store.Store, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	tx, err := st.Write(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

// One is the one value the query reads.
func One[T any](t *testing.T, st *store.Store, sql string, args ...any) T {
	t.Helper()
	var value T
	if err := st.Read().QueryRow(context.Background(), sql, args...).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

// Service is a new service with these settings, in a project of its own.
func Service(t *testing.T, st *store.Store, name string, settings any) uuid.UUID {
	t.Helper()
	project, id := newID(t), newID(t)
	Exec(t, st, "INSERT INTO projects (id, name, created_at, updated_at) VALUES ($1, $2, now(), now())",
		project, name)
	Exec(t, st,
		`INSERT INTO services (id, project_id, name, settings, created_at, updated_at)
         VALUES ($1, $2, $3, $4, now(), now())`,
		id, project, name, settings)
	return id
}

// Node is a new server that runs containers, heard from now.
func Node(t *testing.T, st *store.Store, name string) uuid.UUID {
	t.Helper()
	id := newID(t)
	Exec(t, st,
		`INSERT INTO servers (id, name, hostname, machine_id, roles, server_key, node_index,
           last_seen_at, node_seen_at, created_at, updated_at)
         VALUES ($1, $2, $2, $2, '["node"]', $2,
           (SELECT COALESCE(max(node_index), 0) + 1 FROM servers), now(), now(), now(), now())`,
		id, name)
	return id
}

func newID(t *testing.T) uuid.UUID {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	return id
}
