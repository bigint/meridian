package builds

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
)

// handleClaim lets go of the builds this builder holds but no longer runs, so one whose answer
// it never got goes out again at once. A builder asks every few seconds; with nothing for it to
// take and nothing to let go, that writes nothing.
func (s *Handler) handleClaim(w http.ResponseWriter, r *http.Request, builder builder) error {
	ctx := r.Context()
	req, err := readJSON[proto.ClaimRequest](r, proto.MaxPruneBytes)
	if err != nil {
		return err
	}
	running := req.Running
	if running == nil {
		running = []uuid.UUID{}
	}
	limit := builder.Server.BuildConcurrency
	work, err := workFor(ctx, s.Store, builder.Server.ID, int64(limit), running)
	if err != nil {
		return err
	}
	if !work {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	now := store.Now()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	released, err := letGo(ctx, tx, builder.Server.ID, running, now)
	if err != nil {
		return err
	}
	holding, err := held(ctx, tx, builder.Server.ID)
	if err != nil {
		return err
	}
	var d *deploy.Deployment
	if holding < int64(limit) {
		d, err = deploy.OldestQueued(ctx, tx, running)
		if err != nil {
			return err
		}
	}
	if d == nil {
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		if released {
			// The feed tells the pages: deployments are in it.
			s.Live.Publish([]hub.Topic{hub.TopicProjects})
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	svc, err := service.Get(ctx, tx, d.ServiceID)
	if err != nil {
		return err
	}
	if svc == nil {
		return httpapi.ErrInternal(pgx.ErrNoRows)
	}
	repo, branch, hasBranch := d.Settings.Source.RepoBranch()
	var args map[string]string
	err = errNothingToBuild
	if hasBranch && d.CommitSHA != nil {
		args, err = buildArgs(s.Vault, *d, *svc, repo, branch, *d.CommitSHA)
	}
	if err != nil {
		// Claiming it again won't change that, so it fails and the next claim takes the next one.
		why := err.Error()
		slog.Warn("build variables", "deployment", d.ID, "error", why)
		if err := deploy.SetStatus(ctx, tx, d.ID, deploy.StatusFailed, &why, now); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		s.Live.Publish(s.World.DeploymentTopics(d.ID, d.ServiceID))
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	_, err = tx.Exec(ctx,
		`UPDATE deployments SET status = 'building', started_at = $1, builder_id = $2
         WHERE id = $3 AND status = 'queued'`,
		now, builder.Server.ID, d.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	settings := d.Settings
	job := proto.BuildJob{
		ID:             d.ID,
		Service:        svc.ID,
		Repo:           repo,
		Commit:         *d.CommitSHA,
		RootDir:        settings.Source.RootDir,
		DockerfilePath: settings.Source.DockerfilePath,
		BuildCommand:   settings.BuildCommand,
		StartCommand:   settings.StartCommand,
		Image:          imageRef(builder.Address, svc.ProjectID, svc.ID, d.ID),
		BuildArgs:      args,
	}
	s.Live.Publish(s.World.DeploymentTopics(d.ID, d.ServiceID))
	return httpapi.WriteJSON(w, http.StatusOK, job)
}

// workFor says whether a build is queued and the builder has room for it, or it holds one it
// no longer runs.
func workFor(ctx context.Context, st *store.Store, builder uuid.UUID, limit int64, running []uuid.UUID) (bool, error) {
	var work bool
	err := st.Read().QueryRow(ctx,
		`SELECT (EXISTS (SELECT 1 FROM deployments WHERE status = 'queued' AND NOT (id = ANY($3)))
                 AND (SELECT count(*) FROM deployments
                      WHERE status = 'building' AND builder_id = $1) < $2)
             OR EXISTS (SELECT 1 FROM deployments
                        WHERE status = 'building' AND builder_id = $1 AND NOT (id = ANY($3)))`,
		builder, limit, running).Scan(&work)
	return work, err
}

// held is how many builds the builder holds.
func held(ctx context.Context, db store.DB, builder uuid.UUID) (int64, error) {
	var held int64
	err := db.QueryRow(ctx,
		"SELECT count(*) FROM deployments WHERE status = 'building' AND builder_id = $1",
		builder).Scan(&held)
	return held, err
}

// The reasons a build fails at its claim; each is kept as the deployment's error.
var (
	errNothingToBuild = errors.New("it names no repository, branch and commit to build")
	errSealed         = errors.New("its variables can't be opened with this MERIDIAN_SECRETS_KEY")
)

// buildArgs is the build's variables. Meridian's names win over any the user set, as in the
// container's environment.
func buildArgs(v *vault.Vault, d deploy.Deployment, svc service.Service, repo, branch, commit string) (map[string]string, error) {
	args, err := service.OpenDeploymentVariables(v, svc.ID, d.Variables)
	if err != nil {
		return nil, errSealed
	}
	args[proto.CommitSHAArg] = commit
	args["MERIDIAN_GIT_BRANCH"] = branch
	args["MERIDIAN_GIT_REPO"] = repo
	args[proto.DeploymentIDArg] = d.ID.String()
	args["MERIDIAN_SERVICE_NAME"] = svc.Name
	return args, nil
}
