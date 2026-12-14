package api

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/auth"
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

// deploymentColumns is a deployment as the web sees it, read from `deployments d` with its actor
// `u` joined; scanDeployment reads them.
const deploymentColumns = `d.id, d.service_id, d.kind, d.commit_sha, d.commit_message,
         d.settings -> 'source' ->> 'repo' AS repo, d.settings -> 'source' ->> 'branch' AS branch,
         d.image, d.image IS NOT NULL AND d.image_removed_at IS NULL AS image_available,
         d.status, d.error, d.created_at, d.started_at, d.finished_at,
         u.name AS actor_name, u.email_address AS actor_email`

// scanDeployment reads a row of deploymentColumns, then any columns after them into more.
func scanDeployment(row pgx.Row, more ...any) (model.Deployment, error) {
	var d model.Deployment
	var actorName *string
	fields := []any{
		&d.ID, &d.ServiceID, &d.Kind, &d.CommitSHA, &d.CommitMessage, &d.Repo, &d.Branch,
		&d.Image, &d.ImageAvailable, &d.Status, &d.Error, &d.CreatedAt, &d.StartedAt,
		&d.FinishedAt, &actorName, &d.ActorEmail,
	}
	if err := row.Scan(append(fields, more...)...); err != nil {
		return model.Deployment{}, err
	}
	if d.ActorEmail != nil {
		d.Actor = new(auth.DisplayName(actorName, *d.ActorEmail))
	}
	return d, nil
}

// loadDeployment is one deployment as the web sees it; nil when there is none.
func loadDeployment(ctx context.Context, db store.DB, id uuid.UUID) (*model.Deployment, error) {
	d, err := scanDeployment(db.QueryRow(ctx, "SELECT "+deploymentColumns+
		" FROM deployments d LEFT JOIN users u ON u.id = d.actor_id WHERE d.id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}
