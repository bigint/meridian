package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

// blankToNil drops a text that is only spaces.
func blankToNil(text **string) {
	if *text != nil && strings.TrimSpace(**text) == "" {
		*text = nil
	}
}

func trimSource(source service.Source) service.Source {
	for _, text := range []**string{
		&source.Repo,
		&source.Branch,
		&source.RootDir,
		&source.DockerfilePath,
		&source.Image,
	} {
		blankToNil(text)
	}
	return source
}

func trimSettings(settings service.Settings) service.Settings {
	settings.Source = trimSource(settings.Source)
	for _, text := range []**string{
		&settings.BuildCommand,
		&settings.StartCommand,
		&settings.HealthPath,
	} {
		blankToNil(text)
	}
	return settings
}

// countChanges counts the settings that differ. Each part of the source counts on its own.
func countChanges(old service.Settings, next service.Settings) int {
	o, n := old.Source, next.Source
	count := 0
	for _, differ := range []bool{
		o.Kind != n.Kind,
		!service.SameText(o.Repo, n.Repo),
		!service.SameText(o.Branch, n.Branch),
		!service.SameText(o.RootDir, n.RootDir),
		!service.SameText(o.DockerfilePath, n.DockerfilePath),
		!service.SameText(o.Image, n.Image),
		!service.SameText(old.BuildCommand, next.BuildCommand),
		!service.SameText(old.StartCommand, next.StartCommand),
		old.Port != next.Port,
		!service.SameText(old.HealthPath, next.HealthPath),
		old.HealthTimeout != next.HealthTimeout,
		old.Restart != next.Restart,
		old.AutoDeploy != next.AutoDeploy,
		!service.SameVolume(old.Volume, next.Volume),
		old.MemoryMib != next.MemoryMib,
		old.CPUMillicores != next.CPUMillicores,
		!slices.Equal(old.WatchPaths, next.WatchPaths),
	} {
		if differ {
			count++
		}
	}
	return count
}

// deploymentRow is a deployment as the web sees it: deploymentColumns read from
// `deployments d`, its actor `u` joined.
type deploymentRow struct {
	ID             uuid.UUID
	ServiceID      uuid.UUID
	Kind           deploy.Kind
	CommitSHA      *string
	CommitMessage  *string
	Repo           *string
	Branch         *string
	Image          *string
	ImageAvailable bool
	Status         deploy.Status
	Error          *string
	CreatedAt      time.Time
	StartedAt      *time.Time
	FinishedAt     *time.Time
	ActorName      *string
	ActorEmail     *string
}

const deploymentColumns = `d.id, d.service_id, d.kind, d.commit_sha, d.commit_message,
         d.settings -> 'source' ->> 'repo' AS repo, d.settings -> 'source' ->> 'branch' AS branch,
         d.image, d.image IS NOT NULL AND d.image_removed_at IS NULL AS image_available,
         d.status, d.error, d.created_at, d.started_at, d.finished_at,
         u.name AS actor_name, u.email_address AS actor_email`

// Fields are where a row of deploymentColumns scans to, in order.
func (r *deploymentRow) Fields() []any {
	return []any{
		&r.ID, &r.ServiceID, &r.Kind, &r.CommitSHA, &r.CommitMessage, &r.Repo, &r.Branch,
		&r.Image, &r.ImageAvailable, &r.Status, &r.Error, &r.CreatedAt, &r.StartedAt,
		&r.FinishedAt, &r.ActorName, &r.ActorEmail,
	}
}

// Deployment is the row as the API answers it.
func (r deploymentRow) Deployment() model.Deployment {
	var actor *string
	if r.ActorEmail != nil {
		name := auth.DisplayName(r.ActorName, *r.ActorEmail)
		actor = &name
	}
	return model.Deployment{
		ID:             r.ID,
		ServiceID:      r.ServiceID,
		Kind:           r.Kind,
		CommitSHA:      r.CommitSHA,
		CommitMessage:  r.CommitMessage,
		Repo:           r.Repo,
		Branch:         r.Branch,
		Image:          r.Image,
		ImageAvailable: r.ImageAvailable,
		Status:         r.Status,
		Error:          r.Error,
		Actor:          actor,
		ActorEmail:     r.ActorEmail,
		CreatedAt:      r.CreatedAt,
		StartedAt:      r.StartedAt,
		FinishedAt:     r.FinishedAt,
	}
}

// loadDeployment is one deployment as the web sees it; nil when there is none.
func loadDeployment(ctx context.Context, db store.DB, id uuid.UUID) (*model.Deployment, error) {
	var row deploymentRow
	err := db.QueryRow(ctx, "SELECT "+deploymentColumns+
		" FROM deployments d LEFT JOIN users u ON u.id = d.actor_id WHERE d.id = $1", id).
		Scan(row.Fields()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d := row.Deployment()
	return &d, nil
}
