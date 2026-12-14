package cloudflare

// A pass, a token being kept and a disconnect take turns, on every replica, so none sees the
// tunnel half made. Only the leader runs passes; a kick reaches it as a signal.

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/notify"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/tasks"
	"github.com/bigint/meridian/server/vault"
	"github.com/bigint/meridian/server/world"
)

const minGap = 5 * time.Second

// turnLock is the advisory lock every replica takes its turn with: "mericlfl".
const turnLock int64 = 0x6d65_7269_636c_666c

// Reconciler keeps the tunnel and the domains' DNS records as the services want them.
type Reconciler struct {
	store *store.Store
	vault *vault.Vault
	http  *http.Client
	world *world.Worlds
	kick  chan struct{}
	// Meridian's own address, for links in emails.
	site url.URL
	// Held across Cloudflare's answers. Guards unreported: when each unreported connector was first
	// found.
	mu         sync.Mutex
	unreported unreported
}

func NewReconciler(s *store.Store, v *vault.Vault, h *http.Client, w *world.Worlds, kick chan struct{}, site url.URL) *Reconciler {
	return &Reconciler{
		store:      s,
		vault:      v,
		http:       h,
		world:      w,
		kick:       kick,
		site:       site,
		unreported: unreported{},
	}
}

func (r *Reconciler) Kick() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// Last is the leader's last pass, as it saved it.
func (r *Reconciler) Last(ctx context.Context) (Status, error) {
	return savedStatus(ctx, r.store.Read())
}

// setLast saves the status only when it differs from what is saved, which another leader may have
// written. A domain whose problem is new, or new to it, is emailed to whoever listens in its project.
func (r *Reconciler) setLast(ctx context.Context, status Status) {
	saved, savedErr := savedStatus(ctx, r.store.Read())
	if savedErr == nil && saved.Equal(status) {
		return
	}
	var fresh []notify.DomainProblem
	if savedErr == nil {
		for _, name := range sortedKeys(status.Domains) {
			message := status.Domains[name]
			if old, ok := saved.Domains[name]; ok && old == message {
				continue
			}
			fresh = append(fresh, notify.DomainProblem{Domain: name, Message: message})
		}
	}
	if err := r.saveStatus(ctx, status); err != nil {
		slog.Warn("cloudflare: couldn't save the status", "error", err.Error())
		return
	}
	if len(fresh) == 0 {
		return
	}
	go func() {
		err := notify.DomainProblems(context.Background(), r.store, r.vault, &r.site, fresh)
		if err != nil {
			slog.Warn("email domain problems", "error", err.Error())
		}
	}()
}

func (r *Reconciler) saveStatus(ctx context.Context, status Status) error {
	tx, err := r.store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := putStatus(ctx, tx, status); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// turn takes the turn of every replica, and this one's unreported connectors; release lets go of
// both.
func (r *Reconciler) turn(ctx context.Context) (release func(), err error) {
	r.mu.Lock()
	held, err := r.store.Hold(ctx, turnLock)
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	return func() {
		held.Release(context.Background())
		r.mu.Unlock()
	}, nil
}

func (r *Reconciler) run(ctx context.Context, live *hub.Hub) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		moved, err := r.pass(ctx)
		if ctx.Err() != nil {
			return
		}
		if moved {
			live.Publish([]hub.Topic{hub.TopicSettings})
		}
		if err != nil {
			slog.Warn("cloudflare", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(minGap):
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-r.kick:
		}
	}
}

// pass looks at Cloudflare once; moved is whether anything shown changed.
func (r *Reconciler) pass(ctx context.Context) (moved bool, err error) {
	release, err := r.turn(ctx)
	if err != nil {
		return false, storeError(err)
	}
	defer release()
	return r.passHeld(ctx)
}

// passHeld runs while the turn is held.
func (r *Reconciler) passHeld(ctx context.Context) (bool, error) {
	settings, err := load(ctx, r.store, r.vault)
	if err != nil {
		return false, err
	}
	if settings == nil {
		r.setLast(ctx, Status{})
		return false, nil
	}
	p := newPass(r.store, r.vault, r.world.Now(), *settings, newClient(settings.Token, r.http), r.unreported)
	err = p.run(ctx)
	r.setLast(ctx, Status{
		Problems: p.problems,
		Domains:  p.domains,
		Targets:  p.targets,
		Outside:  sortedKeys(p.outside),
	})
	return p.moved, err
}

func (r *Reconciler) SaveToken(ctx context.Context, token string) error {
	release, err := r.turn(ctx)
	if err != nil {
		return storeError(err)
	}
	defer release()
	return checkAndKeep(ctx, r.store, r.vault, newClient(token, r.http), token, store.Now())
}

// Disconnect leaves services their domains; it returns what must be deleted by hand.
func (r *Reconciler) Disconnect(ctx context.Context) ([]string, error) {
	release, err := r.turn(ctx)
	if err != nil {
		return nil, storeError(err)
	}
	defer release()
	return r.disconnectHeld(ctx)
}

func (r *Reconciler) disconnectHeld(ctx context.Context) ([]string, error) {
	records, err := DNSRecords(ctx, r.store.Read())
	if err != nil {
		return nil, storeError(err)
	}
	tunnel, err := SavedTunnel(ctx, r.store.Read())
	if err != nil {
		return nil, storeError(err)
	}
	made := tunnel != nil && tunnel.TunnelID != nil
	left := []string{}
	token, err := token(ctx, r.store, r.vault)
	if err != nil {
		return nil, err
	}
	if token == "" {
		for _, record := range records {
			left = append(left, "DNS record "+record.Name)
		}
		if made {
			left = append(left, "tunnel "+tunnel.Name)
		}
	} else {
		cf := newClient(token, r.http)
		for _, record := range records {
			if err := cf.deleteRecord(ctx, record.ZoneID, record.RecordID); err != nil {
				left = append(left, "DNS record "+record.Name+": "+err.Error())
			}
		}
		if made {
			if err := cf.deleteTunnel(ctx, tunnel.AccountID, *tunnel.TunnelID); err != nil {
				left = append(left, "tunnel "+tunnel.Name+": "+err.Error())
			}
		}
	}
	if err := r.forgetAll(ctx); err != nil {
		return nil, storeError(err)
	}
	r.setLast(ctx, Status{})
	return left, nil
}

func (r *Reconciler) forgetAll(ctx context.Context) error {
	tx, err := r.store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "DELETE FROM dns_records"); err != nil {
		return err
	}
	if err := deleteTunnelRow(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM cloudflare"); err != nil {
		return err
	}
	if err := vault.DeleteSecret(ctx, tx, vault.SecretCloudflareAPIToken); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Spawn runs the reconciler's passes until the tasks stop.
func Spawn(reconciler *Reconciler, live *hub.Hub, t *tasks.Tasks) {
	group := t.Group("cloudflare")
	ctx := group.Context()
	group.Go(func() { reconciler.run(ctx, live) })
}
