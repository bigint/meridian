package join

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

var now = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

func token(t *testing.T, st *store.Store, roles ...string) string {
	t.Helper()
	tok, err := CreateToken(context.Background(), st, roles, now)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func joinAs(t *testing.T, st *store.Store, machine string, roles ...string) nodeapi.JoinResult {
	t.Helper()
	key := fmt.Sprintf("key-of-%s-%040d", machine, 0)
	res, err := Join(context.Background(), st, nodeapi.JoinRequest{
		Token: token(t, st, roles...), Hostname: machine + ".example.com", MachineID: machine,
		PublicIP: "203.0.113." + machine[len(machine)-1:], WGPublicKey: key,
	}, now)
	if err != nil {
		t.Fatalf("join %s: %v", machine, err)
	}
	return res
}

func TestJoinOnce(t *testing.T) {
	st := storetest.NewMigrated(t)
	ctx := context.Background()
	tok := token(t, st, "node")
	req := nodeapi.JoinRequest{Token: tok, Hostname: "n1.example.com", MachineID: "m1", PublicIP: "203.0.113.1", WGPublicKey: "k"}
	res, err := Join(ctx, st, req, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.ServerID == 0 || res.AgentToken == "" || res.MeshAddress != "10.210.0.1" || !slices.Equal(res.Roles, []string{"node"}) {
		t.Fatalf("result = %+v", res)
	}
	// The agent token works and is bound to the new server.
	row, ok, err := agents.Find(ctx, db.New(st.ReadDB()), res.AgentToken)
	if err != nil || !ok || row.ServerID.Int64 != res.ServerID {
		t.Fatalf("agent token: %+v %v %v", row, ok, err)
	}
	if _, err := Join(ctx, st, req, now); !errors.Is(err, ErrGone) {
		t.Fatalf("second join: %v, want ErrGone", err)
	}
	late := token(t, st, "node")
	req.Token = late
	if _, err := Join(ctx, st, req, now.Add(TokenTTL+time.Second)); !errors.Is(err, ErrGone) {
		t.Fatalf("join after an hour: %v, want ErrGone", err)
	}
	req.Token = "nope"
	if _, err := Join(ctx, st, req, now); !errors.Is(err, ErrGone) {
		t.Fatalf("an unknown token: %v, want ErrGone", err)
	}
}

func TestCreateTokenChecksRoles(t *testing.T) {
	st := storetest.NewMigrated(t)
	for _, roles := range [][]string{nil, {"gardener"}, {"node", "node"}} {
		if _, err := CreateToken(context.Background(), st, roles, now); err == nil {
			t.Errorf("roles %v were taken", roles)
		}
	}
}

func TestJoinAllocatesIndexes(t *testing.T) {
	st := storetest.NewMigrated(t)
	ctx := context.Background()
	control := joinAs(t, st, "m1", "control")
	node1 := joinAs(t, st, "m2", "builder", "node")
	node2 := joinAs(t, st, "m3", "node")
	q := db.New(st.ReadDB())
	idx := func(id int64) (mesh, node int64) {
		s, err := q.GetServer(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return s.MeshIndex.Int64, s.NodeIndex.Int64
	}
	for i, c := range []struct {
		id         int64
		mesh, node int64
	}{{control.ServerID, 1, 0}, {node1.ServerID, 2, 1}, {node2.ServerID, 3, 2}} {
		if m, n := idx(c.id); m != c.mesh || n != c.node {
			t.Errorf("server %d: mesh %d node %d, want %d %d", i, m, n, c.mesh, c.node)
		}
	}
	if err := Delete(ctx, st, node1.ServerID, now); err != nil {
		t.Fatal(err)
	}
	// The deleted server's agent token stops working.
	if _, ok, _ := agents.Find(ctx, q, node1.AgentToken); ok {
		t.Fatal("a deleted server's agent token still works")
	}
	node3 := joinAs(t, st, "m4", "node")
	if m, n := idx(node3.ServerID); m != 2 || n != 1 {
		t.Fatalf("after a delete: mesh %d node %d, want 2 1", m, n)
	}
	if node3.MeshAddress != "10.210.0.2" {
		t.Fatalf("mesh address = %q", node3.MeshAddress)
	}
	// A node learns its container subnet; a server that isn't one gets none.
	if node3.Subnet != "10.211.1.0/24" || node2.Subnet != "10.211.2.0/24" || control.Subnet != "" {
		t.Fatalf("subnets = %q %q %q", node3.Subnet, node2.Subnet, control.Subnet)
	}
}

func TestJoinAgainKeepsTheRow(t *testing.T) {
	st := storetest.NewMigrated(t)
	first := joinAs(t, st, "m1", "node")
	again := joinAs(t, st, "m1", "node")
	if again.ServerID != first.ServerID || again.MeshAddress != first.MeshAddress {
		t.Fatalf("first %+v, again %+v", first, again)
	}
}

func TestJoinRefusesAnotherMachinesID(t *testing.T) {
	st := storetest.NewMigrated(t)
	first := joinAs(t, st, "m1", "node")
	// Someone holding a join line claims m1's machine-id with a key of
	// their own: they must not get m1's row, its units or its tokens.
	_, err := Join(context.Background(), st, nodeapi.JoinRequest{
		Token: token(t, st, "builder"), Hostname: "evil", MachineID: "m1",
		PublicIP: "198.51.100.9", WGPublicKey: fmt.Sprintf("key-of-evil-%040d", 0),
	}, now)
	if !errors.Is(err, ErrTaken) {
		t.Fatalf("join with m1's id and another key: %v, want ErrTaken", err)
	}
	if again := joinAs(t, st, "m1", "node"); again.ServerID != first.ServerID {
		t.Fatalf("m1 rejoining with its own key got server %d, want %d", again.ServerID, first.ServerID)
	}
}

func TestJoinAfterRemoveTakesAnyKey(t *testing.T) {
	st := storetest.NewMigrated(t)
	first := joinAs(t, st, "m1", "node")
	if err := Delete(context.Background(), st, first.ServerID, now); err != nil {
		t.Fatal(err)
	}
	joinAs(t, st, "m2", "node") // takes the freed indexes
	res, err := Join(context.Background(), st, nodeapi.JoinRequest{
		Token: token(t, st, "node"), Hostname: "m1", MachineID: "m1",
		PublicIP: "203.0.113.1", WGPublicKey: fmt.Sprintf("key-of-wiped-%040d", 0),
	}, now)
	if err != nil {
		t.Fatalf("a removed, wiped server joining again: %v", err)
	}
	if res.MeshAddress == first.MeshAddress {
		t.Fatalf("it got back %s, which m2 holds now", res.MeshAddress)
	}
}

func TestMeshPeersExcludeSelfAndDeleted(t *testing.T) {
	st := storetest.NewMigrated(t)
	ctx := context.Background()
	control := joinAs(t, st, "m1", "control", "builder")
	node1 := joinAs(t, st, "m2", "node")
	node2 := joinAs(t, st, "m3", "node")
	gone := joinAs(t, st, "m4", "node")
	if err := Delete(ctx, st, gone.ServerID, now); err != nil {
		t.Fatal(err)
	}
	m, err := Mesh(ctx, st, node1.ServerID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Address != "10.210.0.2/16" || m.Subnet != "10.211.1.0/24" || m.ListenPort != 51820 {
		t.Fatalf("mesh = %+v", m)
	}
	if len(m.Peers) != 2 {
		t.Fatalf("peers = %+v", m.Peers)
	}
	if p := m.Peers[0]; p.Endpoint != "203.0.113.1:51820" || !slices.Equal(p.AllowedIPs, []string{"10.210.0.1/32"}) {
		t.Fatalf("control peer = %+v", p)
	}
	if p := m.Peers[1]; p.Endpoint != "203.0.113.3:51820" || !slices.Equal(p.AllowedIPs, []string{"10.210.0.3/32", "10.211.2.0/24"}) {
		t.Fatalf("node peer = %+v", p)
	}
	cm, err := Mesh(ctx, st, control.ServerID)
	if err != nil {
		t.Fatal(err)
	}
	if cm.Subnet != "" || len(cm.Peers) != 2 {
		t.Fatalf("control's mesh = %+v", cm)
	}
	_ = node2
}

func TestAddress(t *testing.T) {
	if Address(1) != "10.210.0.1" || Address(256) != "10.210.1.0" || Address(300) != "10.210.1.44" {
		t.Fatal(Address(1), Address(256), Address(300))
	}
}

// deploymentOn makes a deployment of a new service with status, claimed by
// server when it is building.
func deploymentOn(t *testing.T, st *store.Store, server int64, name, status string) int64 {
	t.Helper()
	var id int64
	err := st.WriteTx(context.Background(), func(tx *sql.Tx) error {
		q := db.New(tx)
		ts := store.Time{Time: now}
		p, err := q.CreateProject(context.Background(), db.CreateProjectParams{Name: name, CreatedAt: ts, UpdatedAt: ts})
		if err != nil {
			return err
		}
		svc, err := q.CreateService(context.Background(), db.CreateServiceParams{ProjectID: p.ID, Name: name, Settings: []byte("{}"), CreatedAt: ts, UpdatedAt: ts})
		if err != nil {
			return err
		}
		d, err := q.CreateDeployment(context.Background(), db.CreateDeploymentParams{ServiceID: svc.ID, Kind: "push", Settings: []byte("{}"), Status: status, CreatedAt: ts})
		if err != nil {
			return err
		}
		id = d.ID
		_, err = tx.ExecContext(context.Background(), "UPDATE deployments SET server_id = ?, build_log = 'step 1\n' WHERE id = ?", server, id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Deleting a builder fails the builds it had claimed; another builder's
// build and an active deployment are left alone.
func TestDeleteFailsItsBuilds(t *testing.T) {
	st := storetest.NewMigrated(t)
	ctx := context.Background()
	gone := joinAs(t, st, "m1", "builder")
	other := joinAs(t, st, "m2", "builder")
	mine := deploymentOn(t, st, gone.ServerID, "web", "building")
	theirs := deploymentOn(t, st, other.ServerID, "api", "building")
	active := deploymentOn(t, st, gone.ServerID, "db", "active")
	if err := Delete(ctx, st, gone.ServerID, now); err != nil {
		t.Fatal(err)
	}
	q := db.New(st.ReadDB())
	d, err := q.GetDeployment(ctx, mine)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != "failed" || d.Error.String != "The builder was removed." || d.BuildLog != "step 1\nThe builder was removed.\n" || !d.FinishedAt.Valid {
		t.Fatalf("its build = %s %q, log %q", d.Status, d.Error.String, d.BuildLog)
	}
	for id, want := range map[int64]string{theirs: "building", active: "active"} {
		if d, _ := q.GetDeployment(ctx, id); d.Status != want {
			t.Fatalf("deployment %d is %s, want %s", id, d.Status, want)
		}
	}
}
