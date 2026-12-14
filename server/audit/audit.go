// Package audit records who did what. Every write handler records one row, in its own
// transaction when it has one. Details name things and never hold a secret value.
package audit

import (
	"context"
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

// Target is what it was done to; the zero Target is nothing in particular.
type Target struct {
	Kind      string
	ID        *uuid.UUID
	ProjectID *uuid.UUID
}

func NewTarget(kind string, id uuid.UUID) Target {
	return Target{Kind: kind, ID: &id}
}

// Project is a project as a target, in itself.
func Project(id uuid.UUID) Target {
	return Target{Kind: "project", ID: &id, ProjectID: &id}
}

// Record records one row; details is a map or struct that marshals to JSON, never nil.
func Record(ctx context.Context, db store.DB, actor Actor, action string, target Target, details any) error {
	_, err := db.Exec(ctx,
		`INSERT INTO audit_log (at, user_id, actor, action, target_kind, target_id, project_id, details)
         VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, $7, $8)`,
		store.Now(), actor.UserID, actor.Label, action, target.Kind, target.ID, target.ProjectID, details)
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
	projectID, err := lookupProject(ctx, db, "SELECT project_id FROM services WHERE id = $1", id)
	if err != nil {
		return Target{}, err
	}
	return Target{Kind: "service", ID: &id, ProjectID: projectID}, nil
}

// Deployment is a deployment as a target, with the project of its service.
func Deployment(ctx context.Context, db store.DB, id uuid.UUID) (Target, error) {
	projectID, err := lookupProject(ctx, db,
		`SELECT services.project_id FROM deployments
         JOIN services ON services.id = deployments.service_id WHERE deployments.id = $1`, id)
	if err != nil {
		return Target{}, err
	}
	return Target{Kind: "deployment", ID: &id, ProjectID: projectID}, nil
}

func lookupProject(ctx context.Context, db store.DB, query string, id uuid.UUID) (*uuid.UUID, error) {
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
