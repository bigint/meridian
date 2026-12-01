package sync

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

// serverWorld is an empty store with one project, and helpers that write in
// one transaction each.
type serverWorld struct {
	t         *testing.T
	ctx       context.Context
	store     *store.Store
	now       time.Time
	projectID int64
}

func newServerWorld(t *testing.T) *serverWorld {
	t.Helper()
	s := &serverWorld{t: t, ctx: context.Background(), store: storetest.NewMigrated(t), now: time.Now().UTC()}
	s.tx(func(q *db.Queries) error {
		p, err := q.CreateProject(s.ctx, db.CreateProjectParams{
			Name: "Infra", GitHost: "github", RepoFullName: repoName, DefaultBranch: "main",
			ConfigGlobs: store.Strings{"deploy/*.yml"}, CreatedAt: s.at(), UpdatedAt: s.at(),
		})
		s.projectID = p.ID
		return err
	})
	return s
}

func (s *serverWorld) at() store.Time { return store.Time{Time: s.now} }

func (s *serverWorld) tx(fn func(q *db.Queries) error) {
	s.t.Helper()
	if err := s.store.WriteTx(s.ctx, func(tx *sql.Tx) error { return fn(db.New(tx)) }); err != nil {
		s.t.Fatal(err)
	}
}

// forHost is ServerForHost in a transaction of its own.
func (s *serverWorld) forHost(host string) int64 {
	s.t.Helper()
	var id int64
	s.tx(func(q *db.Queries) error {
		var err error
		id, err = ServerForHost(s.ctx, q, host, s.now)
		return err
	})
	return id
}

// agentServer is a row an agent made: named by the machine's hostname, with
// a machine ID.
func (s *serverWorld) agentServer(name, machineID string) int64 {
	s.t.Helper()
	s.exec(`INSERT INTO servers (machine_id, name, hostname, last_seen_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		machineID, name, name, s.at(), s.at(), s.at())
	var id int64
	if err := s.store.ReadDB().QueryRowContext(s.ctx, `SELECT id FROM servers WHERE machine_id = ?`, machineID).Scan(&id); err != nil {
		s.t.Fatal(err)
	}
	return id
}

func (s *serverWorld) exec(query string, args ...any) {
	s.t.Helper()
	if err := s.store.WriteTx(s.ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(s.ctx, query, args...)
		return err
	}); err != nil {
		s.t.Fatalf("%s: %v", query, err)
	}
}

// app adds an app to the project with these roles.
func (s *serverWorld) app(service string, roles store.Roles) int64 {
	s.t.Helper()
	var id int64
	s.tx(func(q *db.Queries) error {
		var err error
		id, err = q.CreateApp(s.ctx, db.CreateAppParams{
			ProjectID: s.projectID, Service: service, ConfigPath: "config/" + service + ".yml", Kind: "other",
			Roles: roles, CreatedAt: s.at(), UpdatedAt: s.at(),
		})
		return err
	})
	return id
}

func (s *serverWorld) server(id int64) db.Server {
	s.t.Helper()
	var srv db.Server
	err := s.store.ReadDB().QueryRowContext(s.ctx, `SELECT name, hostname, machine_id FROM servers WHERE id = ?`, id).
		Scan(&srv.Name, &srv.Hostname, &srv.MachineID)
	if err != nil {
		s.t.Fatal(err)
	}
	return srv
}

func TestGitsHostTakesOverTheServerItsAgentMade(t *testing.T) {
	s := newServerWorld(t)
	agent := s.agentServer("web-1", "m-1")

	if got := s.forHost("web-1.example.com"); got != agent {
		t.Fatalf("ServerForHost = %d, want the agent's row %d", got, agent)
	}
	if srv := s.server(agent); srv.Name != "web-1.example.com" || srv.Hostname != "web-1.example.com" {
		t.Errorf("name, hostname = %q, %q; want Git's host", srv.Name, srv.Hostname)
	}
	if got := s.forHost("web-1.example.com"); got != agent {
		t.Errorf("a second ServerForHost = %d, want %d", got, agent)
	}
}

func TestAPlacedServerOrAnIPIsNeverTakenOver(t *testing.T) {
	s := newServerWorld(t)
	placed := s.agentServer("web-1", "m-1")
	app := s.app("x", nil)
	s.tx(func(q *db.Queries) error {
		return q.CreateAssignment(s.ctx, db.CreateAssignmentParams{AppID: app, ServerID: placed, Role: "web", CreatedAt: s.at(), UpdatedAt: s.at()})
	})
	s.agentServer("192.0.2.5", "m-2")

	if got := s.forHost("web-1.example.com"); got == placed {
		t.Error("a server Git already places was taken over")
	}
	ip := s.forHost("192.0.2.9")
	if srv := s.server(ip); srv.Name != "192.0.2.9" || srv.MachineID.Valid {
		t.Errorf("ServerForHost(192.0.2.9) = %+v, want a new row: an IP shares its first part with its neighbours", srv)
	}
}

func TestTwoHostsSharingAFirstLabelNeverTakeTheSameServer(t *testing.T) {
	s := newServerWorld(t)
	sgp := s.agentServer("web-1", "m-sgp")
	s.app("web", store.Roles{{Name: "web", Hosts: []string{"web-1.sgp.example.com", "web-1.fra.example.com"}}})

	if got := s.forHost("web-1.sgp.example.com"); got != sgp {
		t.Fatalf("ServerForHost(web-1.sgp) = %d, want the agent's row %d", got, sgp)
	}
	fra := s.forHost("web-1.fra.example.com")
	if fra == sgp {
		t.Fatal("the first host already named it, before its assignment is written")
	}
	if srv := s.server(fra); srv.MachineID.Valid {
		t.Errorf("fra's row has machine ID %q, want a new row", srv.MachineID.String)
	}
	if srv := s.server(sgp); srv.Name != "web-1.sgp.example.com" {
		t.Errorf("sgp's row is named %q", srv.Name)
	}
}

// One sync finds every host's server with one finder, which lists the agents'
// servers once and follows what the transaction writes.
func TestOneFinderFollowsItsTransaction(t *testing.T) {
	s := newServerWorld(t)
	sgp := s.agentServer("web-1", "m-sgp")
	soon := s.agentServer("web-2", "m-soon")
	freed := s.agentServer("web-3", "m-freed")
	app := s.app("web", store.Roles{{Name: "web", Hosts: []string{"web-1.sgp.example.com", "web-1.fra.example.com"}}})
	s.tx(func(q *db.Queries) error {
		return q.CreateAssignment(s.ctx, db.CreateAssignmentParams{AppID: app, ServerID: freed, Role: "web", CreatedAt: s.at(), UpdatedAt: s.at()})
	})

	s.tx(func(q *db.Queries) error {
		f := newServerFinder(q, s.now)
		find := func(host string) int64 {
			t.Helper()
			id, err := f.forHost(s.ctx, host)
			if err != nil {
				t.Fatal(err)
			}
			return id
		}

		if got := find("web-1.sgp.example.com"); got != sgp {
			t.Errorf("web-1.sgp = %d, want the agent's row %d", got, sgp)
		}
		if got := find("web-1.fra.example.com"); got == sgp {
			t.Error("web-1.fra took the row web-1.sgp already took")
		}

		// An assignment written in the transaction takes its row off the list.
		if err := q.CreateAssignment(s.ctx, db.CreateAssignmentParams{AppID: app, ServerID: soon, Role: "web", CreatedAt: s.at(), UpdatedAt: s.at()}); err != nil {
			return err
		}
		f.assigned(soon)
		if got := find("web-2.example.com"); got == soon {
			t.Error("a server assigned in this transaction was taken over")
		}

		// One deleted in it puts its row back.
		if err := q.DeleteAssignmentsByApp(s.ctx, app); err != nil {
			return err
		}
		f.unassigned()
		if got := find("web-3.example.com"); got != freed {
			t.Errorf("web-3 = %d, want the row its assignment left, %d", got, freed)
		}
		return nil
	})
}
