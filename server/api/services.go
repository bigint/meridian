package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/githost"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/registry"
	"github.com/bigint/meridian/server/service"
)

func (s *AppState) servicesRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "POST /api/projects/{id}/services", Handler: s.handleServiceCreate},
		{Pattern: "GET /api/services/{id}", Handler: s.handleServiceGet},
		{Pattern: "DELETE /api/services/{id}", Handler: s.handleServiceDelete},
		{Pattern: "PATCH /api/services/{id}/draft", Handler: s.handleServiceDraftUpdate},
		{Pattern: "DELETE /api/services/{id}/draft", Handler: s.handleServiceDraftDiscard},
		{Pattern: "POST /api/services/{id}/apply", Handler: s.handleServiceApply},
		{Pattern: "POST /api/services/{id}/redeploy", Handler: s.handleServiceRedeploy},
		{Pattern: "POST /api/services/{id}/deploy-latest", Handler: s.handleServiceDeployLatest},
		{Pattern: "GET /api/services/{id}/variables", Handler: s.handleServiceVariablesGet},
		{Pattern: "PUT /api/services/{id}/variables", Handler: s.handleServiceVariablesPut},
		{Pattern: "PUT /api/services/{id}/registry", Handler: s.handleServiceRegistryPut},
		{Pattern: "DELETE /api/services/{id}/registry", Handler: s.handleServiceRegistryDelete},
		{Pattern: "GET /api/services/{id}/deployments", Handler: s.handleServiceDeploymentsList},
		{Pattern: "POST /api/services/{id}/auto-deploy", Handler: s.handleServiceAutoDeploy},
		{Pattern: "PUT /api/services/{id}/nodes", Handler: s.handleServiceNodesPut},
		{Pattern: "PUT /api/services/{id}/project", Handler: s.handleServiceProjectPut},
		{Pattern: "PUT /api/services/{id}/volume", Handler: s.handleServiceVolumePut},
		{Pattern: "DELETE /api/services/{id}/volume", Handler: s.handleServiceVolumeDelete},
		{Pattern: "POST /api/deployments/{id}/rollback", Handler: s.handleDeploymentRollback},
		{Pattern: "POST /api/deployments/{id}/cancel", Handler: s.handleDeploymentCancel},
		{Pattern: "POST /api/deployments/{id}/retry", Handler: s.handleDeploymentRetry},
		{Pattern: "GET /api/deployments/{id}/build-log", Handler: s.handleDeploymentBuildLog},
	}
}

const msgBadName = "use lower case letters, digits and dashes, starting with a letter, at most 31"

// deployError is the answer for what deployments refused; kind names what was not found.
func deployError(err error, kind string) error {
	conflict := func(message string) error {
		return httpapi.ErrMessage(http.StatusConflict, message)
	}
	switch {
	case errors.Is(err, deploy.ErrNotFound):
		return httpapi.ErrNotFound(kind)
	case errors.Is(err, deploy.ErrNothingToApply):
		return conflict("There are no changes to deploy.")
	case errors.Is(err, deploy.ErrNoImage):
		return conflict("This deployment has no image to roll back to: it never went live, or the image was cleaned up.")
	case errors.Is(err, deploy.ErrNotCancellable):
		return conflict("Only a queued or building deployment can be cancelled.")
	case errors.Is(err, deploy.ErrNotRetryable):
		return conflict("Only a failed or cancelled build of the service's repository and branch, with nothing newer on its way or live, can be retried.")
	case errors.Is(err, deploy.ErrNotRepository):
		return conflict("This service runs an image: it has no commits to build.")
	case errors.Is(err, deploy.ErrNotImage):
		return conflict("This service is built from a repository: it has no image to pull.")
	case errors.Is(err, deploy.ErrSourceChanged):
		return conflict("The source changed; try again.")
	}
	return httpapi.ErrInternal(err)
}

// isUnique says whether Postgres refused a row that would repeat a unique value.
func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// isForeignKey says whether Postgres refused a row that names one that isn't there.
func isForeignKey(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// readHead is the newest commit of the source's branch.
func (s *AppState) readHead(ctx context.Context, source service.Source) (deploy.Head, error) {
	repo, branch, ok := source.RepoBranch()
	if !ok {
		return deploy.Head{}, githost.ErrNoBranch
	}
	commit, err := s.Git.Head(ctx, repo, branch)
	if err != nil {
		return deploy.Head{}, err
	}
	message := commit.Message
	return deploy.Head{SHA: commit.SHA, Message: &message}, nil
}

// deployTarget is what a deployment runs: a commit to build (Commit set), or an image.
type deployTarget struct {
	Commit *deploy.Head
	Image  string
}

func (t deployTarget) Request(serviceID uuid.UUID, kind deploy.Kind, actor uuid.UUID) deploy.Request {
	request := deploy.Request{ServiceID: serviceID, Kind: kind, Actor: &actor}
	if t.Commit != nil {
		sha := t.Commit.SHA
		request.SHA = &sha
		request.Message = t.Commit.Message
		return request
	}
	image := t.Image
	request.Image = &image
	return request
}

func (t deployTarget) Runs(d deploy.Deployment) bool {
	if t.Commit != nil {
		return d.CommitSHA != nil && *d.CommitSHA == t.Commit.SHA
	}
	return d.Image != nil && *d.Image == t.Image
}

func registryFailure(err error) error {
	var refused *registry.Error
	if !errors.As(err, &refused) {
		return httpapi.ErrInternal(err)
	}
	if errors.Is(err, registry.ErrNotFound) || errors.Is(err, registry.ErrDenied) {
		return httpapi.ErrMessage(http.StatusConflict, refused.Message)
	}
	return httpapi.ErrUnavailable(refused.Message)
}

func (s *AppState) pinWith(ctx context.Context, image string, auth *proto.RegistryAuth) (string, error) {
	pinned, err := registry.Pin(ctx, s.HTTP, image, auth)
	if err != nil {
		slog.Warn("pin an image", "image", image, "error", err.Error())
		return "", registryFailure(err)
	}
	return pinned, nil
}

// pin pins an image source's image; nil for a repository source. Credentials go only when they
// are for the image's registry.
func (s *AppState) pin(ctx context.Context, id uuid.UUID, source service.Source) (*string, error) {
	image, ok := source.ImageRef()
	if !ok {
		return nil, nil
	}
	auth, err := service.Credentials(ctx, s.Store.Read(), s.Vault, id, image)
	if err != nil {
		return nil, httpapi.ErrInternal(err)
	}
	pinned, err := s.pinWith(ctx, image, auth)
	if err != nil {
		return nil, err
	}
	return &pinned, nil
}

// deployed places a deployment that is deploying. The deployment stands whatever placing
// does: with no node it waits for the sweep or next deployment.
func (s *AppState) deployed(ctx context.Context, d deploy.Deployment) {
	if d.Status == deploy.StatusDeploying {
		if _, err := placement.Place(ctx, s.Store, d.ServiceID); err != nil {
			slog.Warn("place a service", "service", d.ServiceID, "error", err.Error())
		}
	}
	s.Live.Changed(s.World.DeploymentTopics(d.ID, d.ServiceID))
}
