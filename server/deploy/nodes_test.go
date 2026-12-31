package deploy_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/store/storetest"
	"github.com/bigint/meridian/server/vault"
)

// moving is a service that runs on one node, with a deployment on its way that moves it to another.
type moving struct {
	st       *store.Store
	vault    *vault.Vault
	actor    uuid.UUID
	service  uuid.UUID
	old      uuid.UUID
	picked   uuid.UUID
	deployed deploy.Deployment
}

func newMoving(t *testing.T) *moving {
	t.Helper()
	st := storetest.Open(t)
	m := &moving{st: st, vault: vault.New([32]byte{1})}
	m.actor = storetest.One[uuid.UUID](t, st, "SELECT uuidv7()")
	storetest.Exec(t, st,
		`INSERT INTO users (id, email_address, password_hash, role, created_at, updated_at)
         VALUES ($1, 'owner@example.com', '$argon2id$v=19$x', 'owner', now(), now())`, m.actor)
	settings := service.DefaultSettings(service.SourceKindRepo)
	repo, branch := "acme/shop", "main"
	settings.Source.Repo, settings.Source.Branch = &repo, &branch
	m.service = storetest.Service(t, st, "shop", settings)
	m.old, m.picked = storetest.Node(t, st, "old"), storetest.Node(t, st, "new")
	storetest.Exec(t, st, "INSERT INTO service_nodes (service_id, server_id) VALUES ($1, $2)", m.service, m.old)
	storetest.Exec(t, st, "UPDATE services SET last_head = 'a' WHERE id = $1", m.service)
	m.stage(t, m.picked)
	m.deployed = m.apply(t)
	m.runsOn(t, m.deployed, m.picked)
	return m
}

func (m *moving) write(t *testing.T, run func(tx store.Tx) (deploy.Deployment, error)) deploy.Deployment {
	t.Helper()
	ctx := context.Background()
	tx, err := m.st.Write(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	d, err := run(tx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return d
}

func (m *moving) apply(t *testing.T) deploy.Deployment {
	t.Helper()
	return m.write(t, func(tx store.Tx) (deploy.Deployment, error) {
		return deploy.Apply(context.Background(), tx, m.vault, m.service, m.actor, nil, nil, nil, store.Now())
	})
}

func (m *moving) stage(t *testing.T, node uuid.UUID) {
	t.Helper()
	storetest.Exec(t, m.st, "UPDATE services SET draft_nodes = ARRAY[$1::uuid] WHERE id = $2", node, m.service)
}

func (m *moving) finish(t *testing.T, status string) {
	t.Helper()
	storetest.Exec(t, m.st, "UPDATE deployments SET status = $1 WHERE id = $2", status, m.deployed.ID)
}

func (m *moving) push(t *testing.T) deploy.Deployment {
	t.Helper()
	sha := "b"
	return m.write(t, func(tx store.Tx) (deploy.Deployment, error) {
		return deploy.Queue(context.Background(), tx, m.vault,
			deploy.Request{ServiceID: m.service, Kind: deploy.KindPush, SHA: &sha}, store.Now())
	})
}

func (m *moving) runsOn(t *testing.T, d deploy.Deployment, want ...uuid.UUID) {
	t.Helper()
	if !slices.Equal(d.Nodes, want) {
		t.Fatalf("runs on %v, not %v", d.Nodes, want)
	}
}

func TestRetryKeepsPick(t *testing.T) {
	m := newMoving(t)
	m.finish(t, "failed")
	d := m.write(t, func(tx store.Tx) (deploy.Deployment, error) {
		return deploy.Retry(context.Background(), tx, m.vault, m.deployed.ID, m.actor, store.Now())
	})
	m.runsOn(t, d, m.picked)
	// And the one after that.
	m.runsOn(t, m.push(t), m.picked)
}

func TestPushKeepsPickOnItsWay(t *testing.T) {
	m := newMoving(t)
	m.runsOn(t, m.push(t), m.picked)
}

func TestRedeployKeepsPick(t *testing.T) {
	m := newMoving(t)
	storetest.Exec(t, m.st, "UPDATE deployments SET status = 'building' WHERE id = $1", m.deployed.ID)
	storetest.Exec(t, m.st, "UPDATE deployments SET status = 'deploying', image = 'shop@sha256:1' WHERE id = $1", m.deployed.ID)
	d := m.write(t, func(tx store.Tx) (deploy.Deployment, error) {
		return deploy.Redeploy(context.Background(), tx, m.vault, m.service, m.actor, nil, store.Now())
	})
	if d.ID == m.deployed.ID {
		t.Fatal("made no new deployment")
	}
	m.runsOn(t, d, m.picked)
}

// The user has since picked another node: that waits for its own deploy, and the old pick is dropped.
func TestStagedPickWins(t *testing.T) {
	m := newMoving(t)
	m.finish(t, "failed")
	m.stage(t, m.old)
	m.runsOn(t, m.push(t))
	m.runsOn(t, m.apply(t), m.old)
}

// Once live, or gone back from, the pick is no longer carried on: the service's own nodes are.
func TestPickEndsWithItsMove(t *testing.T) {
	m := newMoving(t)
	storetest.Exec(t, m.st, "UPDATE deployments SET status = 'building' WHERE id = $1", m.deployed.ID)
	storetest.Exec(t, m.st, "UPDATE deployments SET status = 'deploying', image = 'shop@sha256:1' WHERE id = $1", m.deployed.ID)
	m.finish(t, "active")
	m.runsOn(t, m.push(t))
}

func TestDeletedPickIsDropped(t *testing.T) {
	m := newMoving(t)
	m.finish(t, "failed")
	storetest.Exec(t, m.st, "UPDATE servers SET deleted_at = now(), node_index = NULL WHERE id = $1", m.picked)
	m.runsOn(t, m.push(t))
}

// What the service is set to is the pick until it goes live, so the user sees it and can undo it.
func TestSetTo(t *testing.T) {
	m := newMoving(t)
	setTo := func(want uuid.UUID) {
		t.Helper()
		ctx := context.Background()
		svc, err := service.Get(ctx, m.st.Read(), m.service)
		if err != nil {
			t.Fatal(err)
		}
		nodes, err := deploy.SetTo(ctx, m.st.Read(), svc)
		if err != nil || !slices.Equal(nodes, []uuid.UUID{want}) {
			t.Fatalf("set to %v (%v), not %v", nodes, err, want)
		}
	}
	setTo(m.picked)
	m.finish(t, "failed")
	setTo(m.picked)
	storetest.Exec(t, m.st, "DELETE FROM deployments")
	setTo(m.old)
}
