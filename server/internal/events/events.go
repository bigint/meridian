// Package events writes the audit trail, in the rows v0.1 wrote too.
package events

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// Subject is the record an event is about.
type Subject struct {
	Type string // what it is: "Project", "Service", "Server", "AgentToken", "Account" or "User"
	ID   int64
}

// Event is one entry of the audit trail.
type Event struct {
	Action  string
	ActorID int64         // 0: nobody (Git, or Meridian itself)
	Subject *Subject      // nil: none
	Details store.Details // carries "summary"
	At      time.Time
}

// Record writes e. Pass the queries of a write transaction to record the
// event atomically with the change it describes.
func Record(ctx context.Context, q *db.Queries, e Event) error {
	arg := db.CreateEventParams{
		Action:    e.Action,
		Details:   e.Details,
		CreatedAt: store.Time{Time: e.At},
	}
	if e.ActorID != 0 {
		arg.ActorID = sql.NullInt64{Int64: e.ActorID, Valid: true}
	}
	if e.Subject != nil {
		arg.SubjectType = sql.NullString{String: e.Subject.Type, Valid: true}
		arg.SubjectID = sql.NullInt64{Int64: e.Subject.ID, Valid: true}
	}
	if err := q.CreateEvent(ctx, arg); err != nil {
		return fmt.Errorf("record event %s: %w", e.Action, err)
	}
	return nil
}
