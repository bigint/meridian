// Package github connects Meridian to GitHub with a personal access token:
// the token kept in settings, and a poll that notices each pushed branch.
package github

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/bigint/meridian/server/internal/deployments"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/service"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// PollInterval is how often Poll runs.
const PollInterval = 60 * time.Second

// Deps is what the poll uses.
type Deps struct {
	Store *store.Store
	Vault *vault.Vault
	Git   githost.Host
	Now   func() time.Time
	// Changed is called after a deployment is queued; may be nil.
	Changed func()
}

// consider is one service's answer to a new head. The head is always
// recorded; it deploys only with auto-deploy on and not paused, unless the
// commit asks to skip.
func (d *Deps) consider(ctx context.Context, svc db.Service, sha, message string) error {
	var s service.Settings
	if err := json.Unmarshal(svc.Settings, &s); err != nil {
		return err
	}
	if s.Source.Kind != service.KindRepo || svc.LastHead.String == sha {
		return nil
	}
	now := d.Now()
	if !s.AutoDeploy || svc.AutoDeployPausedAt.Valid || deployments.SkipCI(message) {
		return d.Store.WriteTx(ctx, func(tx *sql.Tx) error {
			return db.New(tx).SetServiceHead(ctx, db.SetServiceHeadParams{LastHead: sql.NullString{String: sha, Valid: true}, UpdatedAt: store.Time{Time: now}, ID: svc.ID})
		})
	}
	if _, err := deployments.Queue(ctx, d.Store, d.Vault, deployments.Request{
		ServiceID: svc.ID, Kind: deployments.KindPush, SHA: sha, Message: message,
	}, now); err != nil {
		return err
	}
	if d.Changed != nil {
		d.Changed()
	}
	return nil
}

// Poll reads the branch head of every service with auto-deploy on, and
// answers it as a push when it moved. A paused service only records the
// head, for when auto-deploy is turned back on.
func (d *Deps) Poll(ctx context.Context) error {
	services, err := db.New(d.Store.ReadDB()).ListAutoDeployServices(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, svc := range services {
		var s service.Settings
		if err := json.Unmarshal(svc.Settings, &s); err != nil {
			errs = append(errs, err)
			continue
		}
		repo := githost.Repo{FullName: s.Source.Repo, Branch: s.Source.Branch}
		sha, err := d.Git.HeadSHA(ctx, repo)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if sha == "" || sha == svc.LastHead.String {
			continue
		}
		message := ""
		if cs, err := d.Git.Commits(ctx, repo, 1); err == nil && len(cs) > 0 && cs[0].SHA == sha {
			message = cs[0].Message
		}
		if err := d.consider(ctx, svc, sha, message); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
