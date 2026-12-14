package builds

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

const replacedLine = "A newer deployment replaced this one.\n"

// outcome is what a finish did to its build.
type outcome int

const (
	// repeated is a retry whose first answer the builder never got.
	repeated outcome = iota
	failed
	replaced
	deploying
)

// landed is the image a build pushed, or, when Image is empty, why it failed.
type landed struct {
	Image string
	Error string
}

// handleFinish: a retried finish answers 200 when its result is the one recorded, 409 when the
// build stopped some other way first.
func (s *Handler) handleFinish(w http.ResponseWriter, r *http.Request, builder builder) error {
	ctx := r.Context()
	d, err := s.claimed(r, builder)
	if err != nil {
		return err
	}
	result, err := readJSON[proto.BuildResult](r, proto.MaxFinishBytes)
	if err != nil {
		return err
	}

	now := store.Now()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	current, err := deploy.Get(ctx, tx, d.ID)
	if err != nil {
		return err
	}
	if current == nil {
		return httpapi.ErrInternal(pgx.ErrNoRows)
	}
	svc, err := service.Get(ctx, tx, current.ServiceID)
	if err != nil {
		return err
	}
	if svc == nil {
		return httpapi.ErrInternal(pgx.ErrNoRows)
	}
	var l landed
	switch {
	case result.Pushed != nil && strings.HasPrefix(strings.TrimSpace(result.Pushed.Digest), "sha256:"):
		l.Image = fmt.Sprintf("%s@%s",
			imageRef(builder.Address, svc.ProjectID, svc.ID, current.ID),
			strings.TrimSpace(result.Pushed.Digest))
	case result.Pushed != nil:
		l.Error = withoutNul("The build finished without an image digest.")
	case result.Failed != nil:
		l.Error = withoutNul(result.Failed.Error)
	default:
		return errUnreadable
	}
	done, err := settle(ctx, tx, *current, l, now)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.tell(ctx, d, done)
	w.WriteHeader(http.StatusOK)
	return nil
}

// settle records the result, or answers 409 when the build had already stopped another way.
func settle(ctx context.Context, tx store.Tx, current deploy.Deployment, l landed, now time.Time) (outcome, error) {
	if current.Status == deploy.StatusBuilding {
		if l.Image != "" {
			return land(ctx, tx, current, l.Image, now)
		}
		if err := deploy.SetStatus(ctx, tx, current.ID, deploy.StatusFailed, &l.Error, now); err != nil {
			return 0, err
		}
		return failed, nil
	}
	// Only a finish sets an image or a builder's error, so either one recorded came from an earlier try.
	var again bool
	if l.Image != "" {
		again = current.Image != nil && *current.Image == l.Image
	} else {
		again = current.Status == deploy.StatusFailed && current.Error != nil && *current.Error == l.Error
	}
	if !again {
		return 0, httpapi.ErrMessage(http.StatusConflict, fmt.Sprintf("This build was %s.", current.Status))
	}
	return repeated, nil
}

// tell passes the outcome on: to the pages, and to placement once the build deploys.
func (s *Handler) tell(ctx context.Context, d deploy.Deployment, done outcome) {
	switch done {
	case failed:
		s.Live.Publish(s.World.DeploymentTopics(d.ID, d.ServiceID))
	case replaced:
		s.Live.BuildLog(d.ID, replacedLine)
		s.Live.Publish(s.World.DeploymentTopics(d.ID, d.ServiceID))
	case deploying:
		if _, err := placement.Place(ctx, s.Store, d.ServiceID); err != nil {
			slog.Warn("place a service", "service", d.ServiceID, "error", err.Error())
		}
		s.Live.Changed(s.World.DeploymentTopics(d.ID, d.ServiceID))
	}
}

// land deploys the image, unless a newer rollback, redeploy or build already did: an older build
// never deploys over it.
func land(ctx context.Context, tx store.Tx, current deploy.Deployment, image string, now time.Time) (outcome, error) {
	var newer int64
	err := tx.QueryRow(ctx,
		`SELECT COUNT(*) FROM deployments
         WHERE service_id = $1 AND id > $2 AND status IN ('deploying', 'active')`,
		current.ServiceID, current.ID).Scan(&newer)
	if err != nil {
		return 0, err
	}
	if newer > 0 {
		// It never ran, so it is no rollback target and its image isn't kept.
		cancelled, err := tx.Exec(ctx,
			`UPDATE deployments SET status = 'cancelled', image = $1, finished_at = $2
             WHERE id = $3 AND status = 'building'`,
			image, now, current.ID)
		if err != nil {
			return 0, err
		}
		if cancelled.RowsAffected() > 0 {
			if err := deploy.Append(ctx, tx, []uuid.UUID{current.ID}, replacedLine); err != nil {
				return 0, err
			}
		}
		return replaced, nil
	}
	_, err = tx.Exec(ctx,
		// On the nodes an apply gave it, else on its service's current ones.
		// Heard now: its nodes' wait to start it counts from here.
		`UPDATE deployments SET status = 'deploying', image = $1, heard_at = $3,
           nodes = COALESCE(nodes, (SELECT array_agg(server_id ORDER BY server_id)
             FROM service_nodes WHERE service_id = deployments.service_id))
         WHERE id = $2 AND status = 'building'`,
		image, current.ID, now)
	if err != nil {
		return 0, err
	}
	err = deploy.CancelOlderDeploying(ctx, tx, current.ServiceID, current.ID, now)
	if err != nil {
		return 0, err
	}
	return deploying, nil
}
