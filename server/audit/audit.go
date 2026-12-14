// Package audit records who did what. Every write handler records one row, in its own
// transaction when it has one. Details name things and never hold a secret value.
package audit

import (
	"context"
	"encoding/json/v2"
	"errors"

	"github.com/bigint/meridian/server/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Actor is who did it.
type Actor struct {
	UserID *uuid.UUID
	Label  string
}

func ActorGithub() Actor {
	return Actor{Label: "GitHub"}
}

// Target is what it was done to; the zero Target is nothing in particular.
type Target struct {
	Kind      string
	ID        *uuid.UUID
	ProjectID *uuid.UUID
}

func NewTarget(kind string, id uuid.UUID) Target {
	return Target{Kind: kind, ID: &id}
}

func TargetInProject(kind string, id uuid.UUID, projectID uuid.UUID) Target {
	return Target{Kind: kind, ID: &id, ProjectID: &projectID}
}

// Record records one row; details is any value that marshals to JSON.
func Record(ctx context.Context, db store.DB, actor Actor, action string, target Target, details any) error {
	encoded, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx,
		`INSERT INTO audit_log (at, user_id, actor, action, target_kind, target_id, project_id, details)
         VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, $7, $8)`,
		store.Now(), actor.UserID, actor.Label, action, target.Kind, target.ID, target.ProjectID, string(encoded))
	return err
}

// RecordAlone is for a handler that holds no transaction: its own, after the change went
// through.
func RecordAlone(ctx context.Context, st *store.Store, actor Actor, action string, target Target, details any) error {
	tx, err := st.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := Record(ctx, tx, actor, action, target, details); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Service is a service as a target, with the project it sits in (none if it is gone).
func Service(ctx context.Context, db store.DB, id uuid.UUID) (Target, error) {
	projectID, err := project(ctx, db, "SELECT project_id FROM services WHERE id = $1", id)
	if err != nil {
		return Target{}, err
	}
	return Target{Kind: "service", ID: &id, ProjectID: projectID}, nil
}

// Deployment is a deployment as a target, with the project of its service.
func Deployment(ctx context.Context, db store.DB, id uuid.UUID) (Target, error) {
	projectID, err := project(ctx, db,
		`SELECT services.project_id FROM deployments
         JOIN services ON services.id = deployments.service_id WHERE deployments.id = $1`, id)
	if err != nil {
		return Target{}, err
	}
	return Target{Kind: "deployment", ID: &id, ProjectID: projectID}, nil
}

func project(ctx context.Context, db store.DB, query string, id uuid.UUID) (*uuid.UUID, error) {
	var projectID uuid.UUID
	err := db.QueryRow(ctx, query, id).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &projectID, nil
}
