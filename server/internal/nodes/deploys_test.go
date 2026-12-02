package nodes

import (
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/store/db"
)

// twoServers is a nodes project with app "web" assigned to s1 and s2, a
// pending deploy of it at v2, and a token for each server.
func (f *fixture) twoServers() (project, app int64, t1, t2 string) {
	project = f.project("acme", "nodes")
	s1, s2 := f.server("s1"), f.server("s2")
	app = f.app(project, "web", map[int64]string{s1: "s1", s2: "s2"})
	f.deploy(app, "v2")
	return project, app, f.token(s1, false), f.token(s2, false)
}

func unit(project int64, version, status string) nodeapi.UnitReport {
	return nodeapi.UnitReport{Key: "web", Project: project, Version: version, Fingerprint: "fp", Status: status}
}

func (f *fixture) wantDeploy(app int64, status, conclusion string) {
	f.t.Helper()
	d := f.getDeploy(app)
	if d.Status != status || d.Conclusion.String != conclusion {
		f.t.Fatalf("deploy: %s/%s, want %s/%s", d.Status, d.Conclusion.String, status, conclusion)
	}
}

func TestDeployInProgressOnApplying(t *testing.T) {
	f := newFixture(t)
	project, app, t1, _ := f.twoServers()
	start := f.now
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusApplying))
	f.wantDeploy(app, "in_progress", "")
	d := f.getDeploy(app)
	if !d.StartedAt.Valid || !d.StartedAt.Time.Time.Equal(start) || d.FinishedAt.Valid {
		t.Errorf("started %v finished %v", d.StartedAt, d.FinishedAt)
	}

	// A second applying keeps the first start.
	f.now = f.now.Add(time.Minute)
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusApplying))
	if d := f.getDeploy(app); !d.StartedAt.Time.Time.Equal(start) {
		t.Errorf("started moved to %v", d.StartedAt.Time)
	}
}

func TestDeploySuccessWhenAllServersSucceed(t *testing.T) {
	f := newFixture(t)
	project, app, t1, t2 := f.twoServers()
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusSucceeded))
	f.wantDeploy(app, "in_progress", "")

	f.now = f.now.Add(time.Minute)
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusSucceeded))
	f.wantDeploy(app, "completed", "success")
	d := f.getDeploy(app)
	if !d.StartedAt.Valid || !d.FinishedAt.Valid || !d.FinishedAt.Time.Time.Equal(f.now) {
		t.Errorf("started %v finished %v", d.StartedAt, d.FinishedAt)
	}
}

func TestDeployFailureWhenAnyFails(t *testing.T) {
	f := newFixture(t)
	project, app, t1, t2 := f.twoServers()
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusSucceeded))
	r := unit(project, "v2", nodeapi.StatusFailed)
	r.Error = "boom"
	f.mustReport(t2, r)
	f.wantDeploy(app, "completed", "failure")
	if d := f.getDeploy(app); !d.FinishedAt.Valid || !d.StartedAt.Valid {
		t.Errorf("started %v finished %v", d.StartedAt, d.FinishedAt)
	}
}

func TestDeployIgnoresReportsForOtherVersion(t *testing.T) {
	f := newFixture(t)
	project, app, t1, t2 := f.twoServers()
	f.mustReport(t1, unit(project, "v1", nodeapi.StatusApplying))
	f.mustReport(t2, unit(project, "v1", nodeapi.StatusFailed))
	f.wantDeploy(app, "pending", "")

	f.mustReport(t1, unit(project, "v2", nodeapi.StatusSucceeded))
	f.mustReport(t2, unit(project, "v1", nodeapi.StatusSucceeded))
	f.wantDeploy(app, "in_progress", "")
}

// A node may stop mid-unit: an applying with no final report is never a
// failure.
func TestDeployApplyingAloneIsNotFailure(t *testing.T) {
	f := newFixture(t)
	project, app, t1, t2 := f.twoServers()
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusApplying))
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusSucceeded))
	f.now = f.now.Add(time.Hour)
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusSucceeded))
	f.wantDeploy(app, "in_progress", "")
}

func TestDeployRemovedReportIgnored(t *testing.T) {
	f := newFixture(t)
	project, app, t1, t2 := f.twoServers()
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusSucceeded))
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusRemoved))
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusSucceeded))
	// s1's row is gone, so not every assigned server has succeeded.
	f.wantDeploy(app, "in_progress", "")
}

func TestDeployOnlyNodesProjects(t *testing.T) {
	f := newFixture(t)
	project, app, t1, t2 := f.twoServers()
	f.write(func(q *db.Queries) error {
		return q.SetProjectDeployMode(f.ctx, db.SetProjectDeployModeParams{DeployMode: "ci", UpdatedAt: f.ts(), ID: project})
	})
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusSucceeded))
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusSucceeded))
	f.wantDeploy(app, "pending", "")
}

func TestDeployLeavesFinishedDeploys(t *testing.T) {
	f := newFixture(t)
	project, app, t1, t2 := f.twoServers()
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusSucceeded))
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusSucceeded))
	f.wantDeploy(app, "completed", "success")
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusFailed))
	f.wantDeploy(app, "completed", "success")
}

func TestApplyDeployStatusUnknownProjectOrKey(t *testing.T) {
	f := newFixture(t)
	project, _, _, _ := f.twoServers()
	f.write(func(q *db.Queries) error {
		if err := ApplyDeployStatus(f.ctx, q, project+100, "web", f.now); err != nil {
			return err
		}
		return ApplyDeployStatus(f.ctx, q, project, "nope", f.now)
	})
}

// A redeploy at the same version isn't decided by the rows the deploy
// before it left: every server has to succeed again.
func TestRedeploySameVersionWaitsForFreshReports(t *testing.T) {
	f := newFixture(t)
	project, app, t1, t2 := f.twoServers()
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusSucceeded))
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusSucceeded))
	f.wantDeploy(app, "completed", "success")

	f.now = f.now.Add(time.Minute)
	f.deployKind(app, "v2", "redeploy")
	f.now = f.now.Add(time.Second)
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusSucceeded))
	f.wantDeploy(app, "in_progress", "")
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusApplying))
	f.wantDeploy(app, "in_progress", "")
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusSucceeded))
	f.wantDeploy(app, "completed", "success")
}

// A retry at the version that failed isn't failed again by the old row.
func TestRetryAfterFailureIgnoresOldFailedRow(t *testing.T) {
	f := newFixture(t)
	project, app, t1, t2 := f.twoServers()
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusFailed))
	f.wantDeploy(app, "completed", "failure")

	f.now = f.now.Add(time.Minute)
	f.deploy(app, "v2")
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusApplying))
	f.wantDeploy(app, "in_progress", "")
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusSucceeded))
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusSucceeded))
	f.wantDeploy(app, "completed", "success")
}

func TestCompletedDeployRecordsActivity(t *testing.T) {
	f := newFixture(t)
	project, app, t1, t2 := f.twoServers()
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusApplying))
	if got := f.events(app); len(got) != 0 {
		t.Fatalf("events while in progress: %v", got)
	}
	f.mustReport(t1, unit(project, "v2", nodeapi.StatusSucceeded))
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusSucceeded))
	// A later report about a finished deploy records nothing more.
	f.mustReport(t2, unit(project, "v2", nodeapi.StatusSucceeded))

	f.now = f.now.Add(time.Minute)
	f.deployKind(app, "v3", "deploy")
	f.mustReport(t1, unit(project, "v3", nodeapi.StatusFailed))
	got := f.events(app)
	if len(got) != 2 || got[0] != "app.deploy.success" || got[1] != "app.deploy.failure" {
		t.Fatalf("events %v, want [app.deploy.success app.deploy.failure]", got)
	}
}

// With no assigned server nothing decides the deploy: it stays as it is.
func TestDeployWithNoAssignedServerUnchanged(t *testing.T) {
	f := newFixture(t)
	project := f.project("acme", "nodes")
	s1 := f.server("s1")
	app := f.app(project, "web", nil)
	f.deploy(app, "v2")
	f.mustReport(f.token(s1, false), unit(project, "v2", nodeapi.StatusSucceeded))
	f.wantDeploy(app, "pending", "")
}
