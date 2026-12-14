package deploy

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/registry"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
)

// Head is a branch's newest commit.
type Head struct {
	SHA     string
	Message *string
}

// staged is the settings the next apply deploys, and whether it builds.
type staged struct {
	Next  service.Settings
	Build bool
}

func stage(ctx context.Context, db store.DB, v *vault.Vault, svc *service.Service) (staged, error) {
	pending, err := PendingVariables(ctx, db, v, svc)
	if err != nil {
		return staged{}, err
	}
	old := svc.Settings
	var next service.Settings
	switch {
	case svc.Draft != nil:
		next = *svc.Draft
	case pending || svc.DraftNodes != nil:
		next = old
	default:
		return staged{}, ErrNothingToApply
	}
	active, err := Active(ctx, db, svc.ID)
	if err != nil {
		return staged{}, wrap(err)
	}
	hasImage := active != nil && active.Image != nil
	build := next.Source.Kind == service.SourceKindRepo && (old.NeedsBuild(next) || !hasImage)
	return staged{Next: next, Build: build}, nil
}

// BuildSource is the source the next apply deploys, and whether it builds.
func BuildSource(ctx context.Context, db store.DB, v *vault.Vault, serviceID uuid.UUID) (service.Source, bool, error) {
	svc, err := service.Get(ctx, db, serviceID)
	if err != nil {
		return service.Source{}, false, wrap(err)
	}
	if svc == nil {
		return service.Source{}, false, ErrNotFound
	}
	staged, err := stage(ctx, db, v, svc)
	if err != nil {
		return service.Source{}, false, err
	}
	return staged.Next.Source, staged.Build, nil
}

// Apply: a variable change alone rebuilds, since a build sees the variables. source and
// head are both given or both nil.
func Apply(ctx context.Context, st *store.Store, v *vault.Vault, serviceID uuid.UUID, actor uuid.UUID, source *service.Source, head *Head, image *string, now time.Time) (Deployment, error) {
	tx, err := st.Write(ctx)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	defer tx.Rollback(ctx)
	svc, err := service.Get(ctx, tx, serviceID)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	if svc == nil {
		return Deployment{}, ErrNotFound
	}
	staged, err := stage(ctx, tx, v, svc)
	if err != nil {
		return Deployment{}, err
	}
	var useHead *Head
	if source != nil && head != nil && staged.Build {
		if !staged.Next.Source.SameBranch(*source) {
			return Deployment{}, ErrSourceChanged
		}
		useHead = head
	}
	if svc.Draft != nil {
		draft := *svc.Draft
		svc.Draft = nil
		if err := service.SetSettings(ctx, tx, svc.ID, draft, now); err != nil {
			return Deployment{}, wrap(err)
		}
		svc.Settings = draft
	}
	var nodes []uuid.UUID
	if svc.DraftNodes != nil {
		staging := svc.DraftNodes
		svc.DraftNodes = nil
		if _, err := tx.Exec(ctx, "UPDATE services SET draft_nodes = NULL WHERE id = $1", svc.ID); err != nil {
			return Deployment{}, wrap(err)
		}
		live, err := servers.LiveNodes(ctx, tx)
		if err != nil {
			return Deployment{}, wrap(err)
		}
		for _, id := range staging {
			isLive := slices.ContainsFunc(live, func(n servers.Server) bool { return n.ID == id })
			if isLive {
				nodes = append(nodes, id)
			}
		}
	}
	deployment, err := redeployTx(ctx, tx, v, svc, redeploy{
		Kind:  KindManual,
		Actor: actor,
		Build: staged.Build,
		Head:  useHead,
		Image: image,
	}, now)
	if err != nil {
		return Deployment{}, err
	}
	if len(nodes) > 0 {
		_, err := tx.Exec(ctx, "UPDATE deployments SET nodes = $1 WHERE id = $2", nodes, deployment.ID)
		if err != nil {
			return Deployment{}, wrap(err)
		}
		deployment.Nodes = nodes
	}
	if err := tx.Commit(ctx); err != nil {
		return Deployment{}, wrap(err)
	}
	return deployment, nil
}

// Redeploy deploys the service again as set.
func Redeploy(ctx context.Context, st *store.Store, v *vault.Vault, serviceID uuid.UUID, actor uuid.UUID, image *string, now time.Time) (Deployment, error) {
	tx, err := st.Write(ctx)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	defer tx.Rollback(ctx)
	svc, err := service.Get(ctx, tx, serviceID)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	if svc == nil {
		return Deployment{}, ErrNotFound
	}
	deployment, err := redeployTx(ctx, tx, v, svc, redeploy{
		Kind:  KindRedeploy,
		Actor: actor,
		Image: image,
	}, now)
	if err != nil {
		return Deployment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Deployment{}, wrap(err)
	}
	return deployment, nil
}

// DeployLatest builds and deploys head, the branch's newest commit.
func DeployLatest(ctx context.Context, st *store.Store, v *vault.Vault, serviceID uuid.UUID, actor uuid.UUID, source service.Source, head Head, now time.Time) (Deployment, error) {
	tx, err := st.Write(ctx)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	defer tx.Rollback(ctx)
	svc, err := service.Get(ctx, tx, serviceID)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	if svc == nil {
		return Deployment{}, ErrNotFound
	}
	if svc.Settings.Source.Kind != service.SourceKindRepo {
		return Deployment{}, ErrNotRepository
	}
	if !svc.Settings.Source.SameBranch(source) {
		return Deployment{}, ErrSourceChanged
	}
	deployment, err := redeployTx(ctx, tx, v, svc, redeploy{
		Kind:  KindManual,
		Actor: actor,
		Build: true,
		Head:  &head,
	}, now)
	if err != nil {
		return Deployment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Deployment{}, wrap(err)
	}
	return deployment, nil
}

// PullLatest deploys the pinned image; made is false when the deployment going out or live
// already runs it, and d is that one.
func PullLatest(ctx context.Context, st *store.Store, v *vault.Vault, serviceID uuid.UUID, actor uuid.UUID, pinned string, now time.Time) (d Deployment, made bool, err error) {
	tx, err := st.Write(ctx)
	if err != nil {
		return Deployment{}, false, wrap(err)
	}
	defer tx.Rollback(ctx)
	svc, err := service.Get(ctx, tx, serviceID)
	if err != nil {
		return Deployment{}, false, wrap(err)
	}
	if svc == nil {
		return Deployment{}, false, ErrNotFound
	}
	image, ok := svc.Settings.Source.ImageRef()
	if !ok {
		return Deployment{}, false, ErrNotImage
	}
	if !registry.Pins(image, pinned) {
		return Deployment{}, false, ErrSourceChanged
	}
	running, err := current(ctx, tx, serviceID)
	if err != nil {
		return Deployment{}, false, wrap(err)
	}
	if running != nil && running.Image != nil && *running.Image == pinned {
		return *running, false, nil
	}
	d, err = redeployTx(ctx, tx, v, svc, redeploy{
		Kind:  KindManual,
		Actor: actor,
		Image: &pinned,
	}, now)
	if err != nil {
		return Deployment{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Deployment{}, false, wrap(err)
	}
	return d, true, nil
}

// redeploy is how redeployTx makes its deployment.
type redeploy struct {
	Kind  Kind
	Actor uuid.UUID
	Build bool
	Head  *Head
	Image *string
}

// redeployTx: a deployment on its way is reused if made as set now, else cancelled, so
// two never both land.
func redeployTx(ctx context.Context, db store.DB, v *vault.Vault, svc *service.Service, how redeploy, now time.Time) (Deployment, error) {
	active, err := Active(ctx, db, svc.ID)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	isRepo := svc.Settings.Source.Kind == service.SourceKindRepo
	// An image service's last head is an image, not a commit.
	var last *string
	if isRepo {
		last = svc.LastHead
	}
	next, err := comingOnBranch(ctx, db, svc, active)
	if err != nil {
		return Deployment{}, err
	}
	if next != nil {
		var sha *string
		switch {
		case how.Head != nil:
			sha = &how.Head.SHA
		case how.Build:
			sha = last
		}
		reuse, err := unbuiltAsSet(ctx, db, v, svc, *next, sha, now)
		if err != nil {
			return Deployment{}, err
		}
		if reuse {
			return *next, nil
		}
	}
	var newest *Deployment
	if !how.Build {
		switch {
		case next != nil:
			newest = next
		case active != nil && onBranch(svc, *active):
			newest = active
		}
	}
	running, err := builtAsSet(ctx, db, v, svc, newest)
	if err != nil {
		return Deployment{}, err
	}
	if running == nil {
		var sha, message *string
		var branchHead bool
		switch {
		case how.Head != nil && isRepo:
			sha, message, branchHead = &how.Head.SHA, how.Head.Message, true
		case newest != nil:
			sha, message, branchHead = newest.CommitSHA, newest.CommitMessage, false
		default:
			if active != nil && last != nil && active.CommitSHA != nil && *active.CommitSHA == *last {
				message = active.CommitMessage
			}
			sha, branchHead = last, true
		}
		actor := how.Actor
		request := Request{
			ServiceID: svc.ID,
			Kind:      how.Kind,
			SHA:       sha,
			Message:   message,
			Image:     how.Image,
			Actor:     &actor,
		}
		return enqueue(ctx, db, v, request, branchHead, now)
	}
	return deployBuilt(ctx, db, v, svc, how.Kind, how.Actor, *running, now)
}

// deployBuilt deploys running's image again with the service's settings and variables now.
func deployBuilt(ctx context.Context, db store.DB, v *vault.Vault, svc *service.Service, kind Kind, actor uuid.UUID, running Deployment, now time.Time) (Deployment, error) {
	variables, err := snapshot(ctx, db, v, svc.ID)
	if err != nil {
		return Deployment{}, err
	}
	if err := cancelQueued(ctx, db, svc.ID, nil, now); err != nil {
		return Deployment{}, wrap(err)
	}
	deployment, err := create(ctx, db, newDeployment{
		ServiceID:     svc.ID,
		ActorID:       &actor,
		Kind:          kind,
		CommitSHA:     running.CommitSHA,
		CommitMessage: running.CommitMessage,
		Image:         running.Image,
		Settings:      svc.Settings,
		Variables:     variables,
		Status:        StatusDeploying,
		CreatedAt:     now,
	})
	if err != nil {
		return Deployment{}, wrap(err)
	}
	if err := CancelOlderDeploying(ctx, db, svc.ID, deployment.ID, now); err != nil {
		return Deployment{}, wrap(err)
	}
	return deployment, nil
}

// onBranch is false for another branch's commit, which would deploy under this one's settings.
func onBranch(svc *service.Service, d Deployment) bool {
	return d.CommitSHA != nil && d.Settings.Source.SameBranch(svc.Settings.Source)
}

// comingOnBranch is a repository service's deployment on its way after active, on its branch;
// nil when there is none.
func comingOnBranch(ctx context.Context, db store.DB, svc *service.Service, active *Deployment) (*Deployment, error) {
	if svc.Settings.Source.Kind != service.SourceKindRepo {
		return nil, nil
	}
	var after *uuid.UUID
	if active != nil {
		after = &active.ID
	}
	d, err := coming(ctx, db, svc.ID, after)
	if err != nil {
		return nil, wrap(err)
	}
	if d == nil || !onBranch(svc, *d) {
		return nil, nil
	}
	return d, nil
}

// builtAsSet is newest when its image was built as the service is set now, else nil.
func builtAsSet(ctx context.Context, db store.DB, v *vault.Vault, svc *service.Service, newest *Deployment) (*Deployment, error) {
	if newest == nil {
		return nil, nil
	}
	if newest.Image == nil || newest.Settings.NeedsBuild(svc.Settings) {
		return nil, nil
	}
	same, err := sealedAsNow(ctx, db, v, svc.ID, newest.Variables)
	if err != nil {
		return nil, err
	}
	if !same {
		return nil, nil
	}
	return newest, nil
}

// unbuiltAsSet: one not made as set now is cancelled, else it would land and go out
// before the new one.
func unbuiltAsSet(ctx context.Context, db store.DB, v *vault.Vault, svc *service.Service, d Deployment, sha *string, now time.Time) (bool, error) {
	if d.Status != StatusQueued && d.Status != StatusBuilding {
		return false, nil
	}
	sameCommit := sha == nil || (d.CommitSHA != nil && *d.CommitSHA == *sha)
	if sameCommit && d.Settings.Equal(svc.Settings) {
		same, err := sealedAsNow(ctx, db, v, svc.ID, d.Variables)
		if err != nil {
			return false, err
		}
		if same {
			return true, nil
		}
	}
	if _, err := cancelUnbuilt(ctx, db, d.ID, now); err != nil {
		return false, wrap(err)
	}
	return false, nil
}
