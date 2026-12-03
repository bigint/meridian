package desired_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/deployments"
	"github.com/bigint/meridian/server/internal/desired"
	"github.com/bigint/meridian/server/internal/join"
	"github.com/bigint/meridian/server/internal/placement"
	"github.com/bigint/meridian/server/internal/service"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
	"github.com/bigint/meridian/server/internal/vault"
)

var now = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

type env struct {
	t  *testing.T
	st *store.Store
	v  *vault.Vault
}

func newEnv(t *testing.T) *env {
	v, err := vault.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, st: storetest.NewMigrated(t), v: v}
}

func (e *env) write(f func(q *db.Queries) error) {
	e.t.Helper()
	if err := e.st.WriteTx(context.Background(), func(tx *sql.Tx) error { return f(db.New(tx)) }); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) node(name, ip string) int64 {
	e.t.Helper()
	tok, err := join.CreateToken(context.Background(), e.st, []string{"node"}, now)
	if err != nil {
		e.t.Fatal(err)
	}
	res, err := join.Join(context.Background(), e.st, nodeapi.JoinRequest{Token: tok, Hostname: name, MachineID: name, PublicIP: ip}, now)
	if err != nil {
		e.t.Fatal(err)
	}
	return res.ServerID
}

// imageService makes an image service with a start command and a variable.
func (e *env) imageService() int64 {
	e.t.Helper()
	s := service.Defaults(service.KindImage)
	s.Source.Image = "ghcr.io/example/web:1"
	s.StartCommand = "./serve --port $PORT"
	s.HealthPath = "/up"
	raw, _ := json.Marshal(s)
	var id int64
	e.write(func(q *db.Queries) error {
		p, err := q.CreateProject(context.Background(), db.CreateProjectParams{Name: "shop", CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		if err != nil {
			return err
		}
		svc, err := q.CreateService(context.Background(), db.CreateServiceParams{ProjectID: p.ID, Name: "web", Settings: raw, CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		if err != nil {
			return err
		}
		id = svc.ID
		return deployments.SetVariables(context.Background(), q, e.v, id, map[string]string{"TOKEN": "s3cret", "PORT": "1"}, now)
	})
	return id
}

func (e *env) deploy(serviceID int64, at time.Time) db.Deployment {
	e.t.Helper()
	d, err := deployments.Queue(context.Background(), e.st, e.v, deployments.Request{ServiceID: serviceID, Kind: deployments.KindManual}, at)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := placement.Place(context.Background(), e.st, serviceID); err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *env) status(id int64) string {
	e.t.Helper()
	d, err := db.New(e.st.ReadDB()).GetDeployment(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return d.Status
}

func (e *env) report(server int64, d db.Deployment, status, msg string) {
	e.t.Helper()
	if _, err := desired.Record(context.Background(), e.st, server, nodeapi.Report{Units: []nodeapi.UnitReport{
		{Key: desired.Key(d.ServiceID), Deployment: d.ID, Status: status, Error: msg, At: now},
	}}, now); err != nil {
		e.t.Fatal(err)
	}
}

func TestDesiredEnvHasMeridianNames(t *testing.T) {
	e := newEnv(t)
	n := e.node("node1", "203.0.113.5")
	id := e.imageService()
	d := e.deploy(id, now)
	got, err := desired.For(context.Background(), e.st, e.v, n)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Units) != 1 {
		t.Fatalf("units = %+v", got.Units)
	}
	u := got.Units[0]
	svc, _ := db.New(e.st.ReadDB()).GetService(context.Background(), id)
	if u.Key != desired.Key(id) || u.Deployment != d.ID || u.Image != "ghcr.io/example/web:1" || u.Port != 8080 || u.HealthPath != "/up" ||
		!slices.Equal(u.Command, []string{"sh", "-c", "./serve --port $PORT"}) || !slices.Equal(u.Domains, []string{svc.Domain.String}) ||
		u.Restart != (nodeapi.Restart{Policy: "on-failure", MaxRetries: 10}) || u.Fingerprint != nodeapi.Fingerprint(u) {
		t.Fatalf("unit = %+v", u)
	}
	want := map[string]string{"TOKEN": "s3cret", "PORT": "8080", "MERIDIAN_SERVICE_NAME": "web", "MERIDIAN_PROJECT_NAME": "shop", "MERIDIAN_PUBLIC_DOMAIN": svc.Domain.String}
	for k, v := range want {
		if u.Env[k] != v {
			t.Errorf("env %s = %q, want %q", k, u.Env[k], v)
		}
	}
	if got.Mesh.Address == "" || len(got.Remove) != 0 {
		t.Fatalf("mesh %+v, remove %v", got.Mesh, got.Remove)
	}
}

func TestReportSucceededPromotes(t *testing.T) {
	e := newEnv(t)
	n := e.node("node1", "203.0.113.5")
	id := e.imageService()
	first := e.deploy(id, now)
	e.report(n, first, "succeeded", "")
	second := e.deploy(id, now.Add(time.Minute))
	e.report(n, second, "applying", "")
	if e.status(second.ID) != "deploying" {
		t.Fatal("applying settled the deployment")
	}
	e.report(n, second, "succeeded", "")
	if e.status(first.ID) != "removed" || e.status(second.ID) != "active" {
		t.Fatalf("first %s, second %s", e.status(first.ID), e.status(second.ID))
	}
}

func TestReportFailedKeepsPreviousActive(t *testing.T) {
	e := newEnv(t)
	n := e.node("node1", "203.0.113.5")
	id := e.imageService()
	first := e.deploy(id, now)
	e.report(n, first, "succeeded", "")
	second := e.deploy(id, now.Add(time.Minute))
	e.report(n, second, "failed", "health check failed")
	if e.status(first.ID) != "active" || e.status(second.ID) != "failed" {
		t.Fatalf("first %s, second %s", e.status(first.ID), e.status(second.ID))
	}
	// The node goes back to the active deployment.
	got, err := desired.For(context.Background(), e.st, e.v, n)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Units) != 1 || got.Units[0].Deployment != first.ID {
		t.Fatalf("units = %+v", got.Units)
	}
}

func TestPlacementSkipsDeletedNode(t *testing.T) {
	e := newEnv(t)
	old := e.node("old", "203.0.113.5")
	id := e.imageService()
	first := e.deploy(id, now)
	e.report(old, first, "succeeded", "")
	other := e.node("other", "203.0.113.6")
	if err := join.Delete(context.Background(), e.st, old, now); err != nil {
		t.Fatal(err)
	}
	e.deploy(id, now.Add(time.Minute))
	svc, _ := db.New(e.st.ReadDB()).GetService(context.Background(), id)
	if svc.ServerID.Int64 != other {
		t.Fatalf("placed on %d, want %d", svc.ServerID.Int64, other)
	}
	got, err := desired.For(context.Background(), e.st, e.v, old)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Remove, []string{desired.Key(id)}) || len(got.Units) != 0 {
		t.Fatalf("old node: units %+v, remove %v", got.Units, got.Remove)
	}
}

// An older deployment that succeeds under a newer active one never becomes
// a second active deployment.
func TestReportSucceededUnderNewerActive(t *testing.T) {
	e := newEnv(t)
	n := e.node("node1", "203.0.113.5")
	id := e.imageService()
	first := e.deploy(id, now)
	second := e.deploy(id, now.Add(time.Minute))
	e.report(n, second, "succeeded", "")
	// Say first was left deploying, as a late build once was.
	e.write(func(q *db.Queries) error {
		return q.SetDeploymentStatus(context.Background(), db.SetDeploymentStatusParams{Status: "deploying", ID: first.ID})
	})
	e.report(n, first, "succeeded", "")
	if e.status(first.ID) != "removed" || e.status(second.ID) != "active" {
		t.Fatalf("first %s, second %s", e.status(first.ID), e.status(second.ID))
	}
}
