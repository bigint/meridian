package nodes

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
	"github.com/bigint/meridian/server/internal/vault"
)

// secretValue is a secret a unit reads. No answer may ever carry it, but
// a 200 from /agent/desired sent to the right node.
const secretValue = "s3cr3t-value-never-shown"

type fixture struct {
	t       *testing.T
	ctx     context.Context
	store   *store.Store
	vault   *vault.Vault
	now     time.Time
	h       *Handler
	logs    *bytes.Buffer
	changed int
	commits int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	v, err := vault.New([]byte(strings.Repeat("k", vault.KeySize)))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		t: t, ctx: context.Background(), store: storetest.NewMigrated(t), vault: v,
		now:  time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC),
		logs: &bytes.Buffer{},
	}
	f.h = &Handler{
		Store: f.store, Vault: v, Now: func() time.Time { return f.now },
		Log:     slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Changed: func() { f.changed++ },
	}
	return f
}

func (f *fixture) write(fn func(q *db.Queries) error) {
	f.t.Helper()
	if err := f.store.WriteTx(f.ctx, func(tx *sql.Tx) error { return fn(db.New(tx)) }); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read() *db.Queries { return db.New(f.store.ReadDB()) }

func (f *fixture) ts() store.Time { return store.Time{Time: f.now} }

func (f *fixture) project(name, mode string) int64 {
	f.t.Helper()
	var id int64
	f.write(func(q *db.Queries) error {
		p, err := q.CreateProject(f.ctx, db.CreateProjectParams{
			Name: name, GitHost: "github", RepoFullName: "example/" + name, DefaultBranch: "main",
			ConfigGlobs: store.Strings{"deploy/*.yml"}, CreatedAt: f.ts(), UpdatedAt: f.ts(),
		})
		if err != nil {
			return err
		}
		id = p.ID
		return q.SetProjectDeployMode(f.ctx, db.SetProjectDeployModeParams{DeployMode: mode, UpdatedAt: f.ts(), ID: id})
	})
	return id
}

func (f *fixture) server(name string) int64 {
	f.t.Helper()
	var id int64
	f.write(func(q *db.Queries) (err error) {
		id, err = q.CreateServer(f.ctx, db.CreateServerParams{Name: name, Hostname: name + ".internal", CreatedAt: f.ts(), UpdatedAt: f.ts()})
		return err
	})
	return id
}

// config is an app with a web role on the hosts given, reading SECRET.
func config(app string, hosts ...string) string {
	return fmt.Sprintf("app: %s\nimage: ghcr.io/acme/%s\nservers:\n  web:\n    hosts: [%s]\n    port: 3000\nenv:\n  secret: [SECRET]\n",
		app, app, strings.Join(hosts, ", "))
}

// app makes an app of the project with its web role assigned to servers,
// which it names in hosts:, and a version file.
func (f *fixture) app(project int64, service string, servers map[int64]string) int64 {
	f.t.Helper()
	var hosts []string
	for _, name := range servers {
		hosts = append(hosts, name)
	}
	var id int64
	f.write(func(q *db.Queries) (err error) {
		id, err = q.CreateApp(f.ctx, db.CreateAppParams{
			ProjectID: project, Service: service, ConfigPath: "deploy/" + service + ".yml",
			Kind: "other", VersionPath: sql.NullString{String: "VERSION", Valid: true}, CreatedAt: f.ts(), UpdatedAt: f.ts(),
		})
		if err != nil {
			return err
		}
		files := store.StringMap{"deploy/" + service + ".yml": config(service, hosts...)}
		if err := q.SetAppConfigFiles(f.ctx, db.SetAppConfigFilesParams{ConfigFiles: files, UpdatedAt: f.ts(), ID: id}); err != nil {
			return err
		}
		for sid := range servers {
			if err := q.CreateAssignment(f.ctx, db.CreateAssignmentParams{AppID: id, ServerID: sid, Role: "web", CreatedAt: f.ts(), UpdatedAt: f.ts()}); err != nil {
				return err
			}
		}
		return nil
	})
	return id
}

func (f *fixture) secret(projectID int64, name, value string) {
	f.t.Helper()
	nonce, ct, err := f.vault.Seal(projectID, name, value)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(func(q *db.Queries) error {
		return q.UpsertSecretValue(f.ctx, db.UpsertSecretValueParams{
			ProjectID: projectID, Name: name, Nonce: nonce, Ciphertext: ct, CreatedAt: f.ts(), UpdatedAt: f.ts(),
		})
	})
}

func (f *fixture) release(appID int64, version string) {
	f.t.Helper()
	f.write(func(q *db.Queries) error {
		return q.CreateRelease(f.ctx, db.CreateReleaseParams{
			AppID: appID, Version: version, CommitSha: strings.Repeat("a", 40-len(version)) + version,
			CommittedAt: f.ts(), CreatedAt: f.ts(), UpdatedAt: f.ts(),
		})
	})
}

// deploy makes a pending deploy of the app at the version.
func (f *fixture) deploy(appID int64, version string) int64 {
	return f.deployKind(appID, version, "deploy")
}

// deployKind makes a pending deploy of the kind, at the version, now, at a
// commit of its own.
func (f *fixture) deployKind(appID int64, version, kind string) int64 {
	f.t.Helper()
	f.commits++
	commit := fmt.Sprintf("%040d", f.commits)
	var id int64
	f.write(func(q *db.Queries) (err error) {
		id, err = q.CreateDeploy(f.ctx, db.CreateDeployParams{
			AppID: appID, Kind: kind, Version: version, CommitSha: commit,
			Status: "pending", CreatedAt: f.ts(), UpdatedAt: f.ts(),
		})
		return err
	})
	return id
}

// events is the actions recorded about the app, oldest first.
func (f *fixture) events(appID int64) []string {
	f.t.Helper()
	rows, err := f.store.ReadDB().QueryContext(f.ctx, `SELECT action FROM events WHERE subject_type = 'App' AND subject_id = ? ORDER BY id`, appID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *fixture) getDeploy(appID int64) db.Deploy {
	f.t.Helper()
	rows, err := f.read().ListDeploysByApp(f.ctx, db.ListDeploysByAppParams{AppID: appID, Limit: 1})
	if err != nil || len(rows) == 0 {
		f.t.Fatalf("deploy of app %d: %v (%d rows)", appID, err, len(rows))
	}
	r := rows[0]
	return db.Deploy{ID: r.ID, Status: r.Status, Conclusion: r.Conclusion, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Version: r.Version}
}

// token makes a per-server token, bound to serverID when it is not 0.
func (f *fixture) token(serverID int64, fleet bool) string {
	f.t.Helper()
	var value string
	f.write(func(q *db.Queries) error {
		row, v, err := agents.Create(f.ctx, q, "node", fleet, f.now)
		if err != nil {
			return err
		}
		value = v
		if serverID == 0 {
			return nil
		}
		return q.BindAgentToken(f.ctx, db.BindAgentTokenParams{ServerID: sql.NullInt64{Int64: serverID, Valid: true}, UpdatedAt: f.ts(), ID: row.ID})
	})
	return value
}

func (f *fixture) revoke(token string) {
	f.t.Helper()
	row, ok, err := agents.Find(f.ctx, f.read(), token)
	if err != nil || !ok {
		f.t.Fatalf("find token: %v %v", ok, err)
	}
	f.write(func(q *db.Queries) error {
		_, _, err := agents.Revoke(f.ctx, q, row.ID, f.now)
		return err
	})
}

func (f *fixture) getDesired(token string, header ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/agent/desired", nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	f.h.Desired(w, r)
	return w
}

func (f *fixture) postReportBody(token string, body io.Reader) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/agent/reports", body)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.h.Reports(w, r)
	return w
}

func (f *fixture) postReport(token string, units ...nodeapi.UnitReport) *httptest.ResponseRecorder {
	f.t.Helper()
	for i := range units {
		if units[i].At.IsZero() {
			units[i].At = f.now
		}
	}
	b, err := json.Marshal(nodeapi.Report{Units: units})
	if err != nil {
		f.t.Fatal(err)
	}
	return f.postReportBody(token, bytes.NewReader(b))
}

func (f *fixture) mustReport(token string, units ...nodeapi.UnitReport) {
	f.t.Helper()
	if w := f.postReport(token, units...); w.Code != http.StatusAccepted {
		f.t.Fatalf("POST /agent/reports: %d %s, want 202", w.Code, w.Body)
	}
}

func (f *fixture) reports(serverID int64) []db.UnitReport {
	f.t.Helper()
	rows, err := f.read().ListUnitReportsForServer(f.ctx, serverID)
	if err != nil {
		f.t.Fatal(err)
	}
	return rows
}
