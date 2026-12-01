package events_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

type row struct {
	actorID     sql.NullInt64
	subjectType sql.NullString
	subjectID   sql.NullInt64
	details     string
	createdAt   string
}

func record(t *testing.T, s *store.Store, e events.Event) row {
	t.Helper()
	ctx := context.Background()
	err := s.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if _, err := q.CreateUser(ctx, db.CreateUserParams{
			Name:           sql.NullString{String: "Ada", Valid: true},
			EmailAddress:   "ada@example.com",
			PasswordDigest: "digest",
			CreatedAt:      store.Time{Time: e.At},
			UpdatedAt:      store.Time{Time: e.At},
		}); err != nil {
			return err
		}
		return events.Record(ctx, q, e)
	})
	if err != nil {
		t.Fatal(err)
	}
	var r row
	err = s.ReadDB().QueryRow(`SELECT actor_id, subject_type, subject_id, details, created_at FROM events`).
		Scan(&r.actorID, &r.subjectType, &r.subjectID, &r.details, &r.createdAt)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRecordWritesTheRowRailsWrites(t *testing.T) {
	s := storetest.NewMigrated(t)
	r := record(t, s, events.Event{
		Action:  "project.created",
		ActorID: 1,
		Subject: &events.Subject{Type: "Project", ID: 3},
		Details: store.Details{"summary": "Added example/infra"},
		At:      time.Date(2026, 12, 1, 9, 0, 0, 500_000_000, time.UTC),
	})
	if r.actorID != (sql.NullInt64{Int64: 1, Valid: true}) {
		t.Errorf("actor_id = %v", r.actorID)
	}
	if r.subjectType != (sql.NullString{String: "Project", Valid: true}) {
		t.Errorf("subject_type = %v", r.subjectType)
	}
	if r.subjectID != (sql.NullInt64{Int64: 3, Valid: true}) {
		t.Errorf("subject_id = %v", r.subjectID)
	}
	if want := `{"summary":"Added example/infra"}`; r.details != want {
		t.Errorf("details = %s, want %s", r.details, want)
	}
	if want := "2026-12-01 09:00:00.500000"; r.createdAt != want {
		t.Errorf("created_at = %s, want %s", r.createdAt, want)
	}
}

func TestRecordWithoutActorOrSubject(t *testing.T) {
	s := storetest.NewMigrated(t)
	r := record(t, s, events.Event{Action: "app.deploy.success", At: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)})
	if r.actorID.Valid || r.subjectType.Valid || r.subjectID.Valid {
		t.Errorf("want NULL, NULL, NULL; got %v, %v, %v", r.actorID, r.subjectType, r.subjectID)
	}
	if r.details != "{}" {
		t.Errorf("details = %s, want {}", r.details)
	}
}
