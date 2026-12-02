package sync

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/bigint/meridian/server/internal/words"
	"path"
	"strings"
	gosync "sync"
	"time"

	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// WorkflowFile is the deploy workflow's file name. A run of any other
// workflow says nothing about a deploy (decision 14).
const WorkflowFile = "meridian-deploy.yml"

// NodesMode is the deploy_mode of a project whose Kaji nodes deploy it.
const NodesMode = "nodes"

// runStatuses are the statuses of a run, in the order a run passes through
// them: a deploy never moves back along it.
var runStatuses = []string{"pending", "queued", "in_progress", "completed"}

// runMarks is, per project, repository and branch, the newest update time of
// the runs seen at the last poll. It is GitHub's own clock, so clocks never
// need to agree. It is kept in memory: after a restart every run is tracked
// again, which changes nothing. A project pointed at another repository or
// branch starts again from nothing, as that one's runs are none it has seen.
type runMarks struct {
	mu   gosync.Mutex
	seen map[markKey]time.Time
}

type markKey struct {
	project      int64
	repo, branch string // the repository lowercased, as GitHub matches it
}

func markOf(p db.Project) markKey {
	return markKey{project: p.ID, repo: strings.ToLower(p.RepoFullName), branch: p.DefaultBranch}
}

func (m *runMarks) get(k markKey) (time.Time, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.seen[k]
	return t, ok
}

func (m *runMarks) set(k markKey, t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen == nil {
		m.seen = map[markKey]time.Time{}
	}
	m.seen[k] = t
}

// PollWorkflowRuns tracks the deploy workflow's runs that changed since the
// last poll of the project, oldest first. Polling may see a run more than
// once; tracking it again changes nothing.
func (s *Syncer) PollWorkflowRuns(ctx context.Context, projectID int64) error {
	project, err := db.New(s.Store.ReadDB()).GetProject(ctx, projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("poll runs: read project %d: %w", projectID, err)
	}
	// Nodes deploy a nodes project, and their reports move its deploys
	// (decision 8): there is no workflow to poll.
	if project.DeployMode == NodesMode {
		return nil
	}
	runs, err := s.Git.WorkflowRuns(ctx, repoOf(project))
	if err != nil {
		return err
	}

	key := markOf(project)
	seen, polled := s.marks.get(key)

	var newest time.Time
	tracked := false
	for i := len(runs) - 1; i >= 0; i-- {
		run := runs[i]
		if polled && run.UpdatedAt.Before(seen) {
			continue
		}
		if err := s.trackRun(ctx, projectID, run); err != nil {
			return err
		}
		tracked = true
		if run.UpdatedAt.After(newest) {
			newest = run.UpdatedAt
		}
	}
	if tracked {
		s.marks.set(key, newest)
		s.changed()
	}
	return nil
}

// trackRun makes one run move the deploys it belongs to.
func (s *Syncer) trackRun(ctx context.Context, projectID int64, run githost.WorkflowRun) error {
	project, err := db.New(s.Store.ReadDB()).GetProject(ctx, projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("track run %d: read project %d: %w", run.ID, projectID, err)
	}
	if run.HeadBranch != project.DefaultBranch || path.Base(run.Path) != WorkflowFile {
		return nil
	}
	if run.Event == "workflow_dispatch" {
		return s.trackDispatch(ctx, project, run)
	}
	if !project.LastSyncedSha.Valid || project.LastSyncedSha.String != run.HeadSHA {
		if _, err := s.Sync(ctx, projectID, false); err != nil {
			return err
		}
	}
	return s.trackPush(ctx, projectID, run)
}

// trackPush: every app of the project with a release or a deploy at the run's
// commit has a deploy there, which the run moves.
func (s *Syncer) trackPush(ctx context.Context, projectID int64, run githost.WorkflowRun) error {
	return s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		apps, err := q.ListAppsAtCommit(ctx, db.ListAppsAtCommitParams{ProjectID: projectID, CommitSha: run.HeadSHA})
		if err != nil {
			return fmt.Errorf("list apps at %s: %w", run.HeadSHA, err)
		}
		for _, app := range apps {
			d, isNew, err := findDeploy(ctx, q, app.ID, run.HeadSHA)
			if err != nil {
				return err
			}
			before := d
			var release db.Release
			if !d.ReleaseID.Valid {
				release, err = q.GetReleaseAtCommit(ctx, db.GetReleaseAtCommitParams{AppID: app.ID, CommitSha: run.HeadSHA})
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("read the release of app %d at %s: %w", app.ID, run.HeadSHA, err)
				}
				if err == nil {
					d.ReleaseID = sql.NullInt64{Int64: release.ID, Valid: true}
				}
			}
			if d.Version == "" {
				d.Version = firstNonEmpty(release.Version, shortSHA(run.HeadSHA))
			}
			if err := s.take(ctx, q, app, before, d, isNew, run); err != nil {
				return err
			}
		}
		return nil
	})
}

// trackDispatch: a redeploy is a dispatched run titled "deploy <config>
// [<destination>]".
func (s *Syncer) trackDispatch(ctx context.Context, project db.Project, run githost.WorkflowRun) error {
	command, config, destination := splitTitle(run.DisplayTitle)
	if command != "deploy" {
		return nil
	}
	return s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		app, err := q.GetAppByConfig(ctx, db.GetAppByConfigParams{ProjectID: project.ID, ConfigPath: config, Destination: destination})
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the app of %q: %w", run.DisplayTitle, err)
		}
		d, isNew, err := findDeploy(ctx, q, app.ID, run.HeadSHA)
		if err != nil {
			return err
		}
		before := d
		if isNew {
			d.Kind = "redeploy"
		}
		if d.Version == "" {
			latest, err := q.GetLatestRelease(ctx, app.ID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("read the latest release of app %d: %w", app.ID, err)
			}
			d.Version = firstNonEmpty(latest.Version, shortSHA(run.HeadSHA))
		}
		if d.CiRunID != (sql.NullInt64{Int64: run.ID, Valid: true}) {
			d.StartedAt = store.NullTime{}
		}
		return s.take(ctx, q, app, before, d, isNew, run)
	})
}

// splitTitle splits a run's title in three: runs of whitespace separate the
// first two words, and the rest is what follows, stripped.
func splitTitle(title string) (command, config, destination string) {
	const space = " \t\n\v\f\r"
	rest := strings.TrimLeft(title, space)
	command, rest = cutAny(rest, space)
	rest = strings.TrimLeft(rest, space)
	config, rest = cutAny(rest, space)
	return command, config, strip(rest)
}

// cutAny cuts s at its first character in chars, which is not kept.
func cutAny(s, chars string) (before, after string) {
	if i := strings.IndexAny(s, chars); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// findDeploy is the app's deploy at the commit, or a new one that is not yet
// stored.
func findDeploy(ctx context.Context, q *db.Queries, appID int64, commit string) (db.Deploy, bool, error) {
	d, err := q.GetDeployByCommit(ctx, db.GetDeployByCommitParams{AppID: appID, CommitSha: commit})
	if errors.Is(err, sql.ErrNoRows) {
		return db.Deploy{AppID: appID, Kind: "deploy", Status: "pending", CommitSha: commit}, true, nil
	}
	if err != nil {
		return db.Deploy{}, false, fmt.Errorf("read the deploy of app %d at %s: %w", appID, commit, err)
	}
	return d, false, nil
}

// take moves the deploy along with the run, unless the run is stale, and
// records how a finished run ended, once. before is the deploy as it was
// stored (zero when new); d has what the caller changed before tracking.
func (s *Syncer) take(ctx context.Context, q *db.Queries, app db.App, before, d db.Deploy, isNew bool, run githost.WorkflowRun) error {
	if stale(d, run) {
		return nil
	}
	updated := run.UpdatedAt.Truncate(time.Microsecond)
	d.CiRunID = sql.NullInt64{Int64: run.ID, Valid: true}
	d.CiUrl = nullString(run.HTMLURL)
	d.Status = statusOf(run)
	d.Conclusion = nullString(run.Conclusion)
	if !d.StartedAt.Valid && !run.RunStartedAt.IsZero() {
		d.StartedAt = nullTime(run.RunStartedAt)
	}
	if d.Status == "completed" {
		d.FinishedAt = nullTime(updated)
	}
	d.CiUpdatedAt = nullTime(updated)

	now := s.now()
	if isNew {
		d.CreatedAt, d.UpdatedAt = store.Time{Time: now}, store.Time{Time: now}
		id, err := q.CreateDeploy(ctx, db.CreateDeployParams{
			AppID: d.AppID, ReleaseID: d.ReleaseID, ActorID: d.ActorID, Kind: d.Kind, Version: d.Version, CommitSha: d.CommitSha,
			Status: d.Status, Conclusion: d.Conclusion, CiRunID: d.CiRunID, CiUrl: d.CiUrl, CiUpdatedAt: d.CiUpdatedAt,
			StartedAt: d.StartedAt, FinishedAt: d.FinishedAt, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt,
		})
		if err != nil {
			return fmt.Errorf("create the deploy of app %d at %s: %w", d.AppID, d.CommitSha, err)
		}
		d.ID = id
	} else if changed(before, d) {
		err := q.UpdateDeployRun(ctx, db.UpdateDeployRunParams{
			ReleaseID: d.ReleaseID, Version: d.Version, Status: d.Status, Conclusion: d.Conclusion, CiRunID: d.CiRunID, CiUrl: d.CiUrl,
			CiUpdatedAt: d.CiUpdatedAt, StartedAt: d.StartedAt, FinishedAt: d.FinishedAt, UpdatedAt: store.Time{Time: now}, ID: d.ID,
		})
		if err != nil {
			return fmt.Errorf("update deploy %d: %w", d.ID, err)
		}
	}

	if d.Status == "completed" && (!sameTime(before.FinishedAt, d.FinishedAt) || before.CiRunID != d.CiRunID) {
		return RecordDeployOutcome(ctx, q, app, d, now)
	}
	return nil
}

// stale: this run says less than the deploy already knows. Run IDs only grow,
// so an older run never takes over from a newer one: a redeploy made at
// another app's deploy commit keeps its own run. The same run is stale when
// GitHub said it earlier, or said the same at an earlier status.
func stale(d db.Deploy, run githost.WorkflowRun) bool {
	if !d.CiRunID.Valid {
		return false
	}
	if run.ID != d.CiRunID.Int64 {
		return run.ID < d.CiRunID.Int64
	}
	if run.UpdatedAt.IsZero() || !d.CiUpdatedAt.Valid {
		return false
	}
	updated, known := run.UpdatedAt.Truncate(time.Microsecond), d.CiUpdatedAt.Time.Time
	return updated.Before(known) || updated.Equal(known) && statusRank(statusOf(run)) < statusRank(d.Status)
}

func statusOf(run githost.WorkflowRun) string {
	if statusRank(run.Status) >= 0 {
		return run.Status
	}
	return "in_progress"
}

func statusRank(status string) int {
	for i, s := range runStatuses {
		if s == status {
			return i
		}
	}
	return -1
}

// RecordDeployOutcome writes how a finished deploy ended to the activity
// trail: app.<kind>.<conclusion>. CI's runs and nodes' reports both end
// deploys this way.
func RecordDeployOutcome(ctx context.Context, q *db.Queries, app db.App, d db.Deploy, now time.Time) error {
	by := "Git"
	if d.ActorID.Valid {
		user, err := q.GetUser(ctx, d.ActorID.Int64)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read the actor of deploy %d: %w", d.ID, err)
		}
		if err == nil {
			by = firstNonEmpty(strings.TrimSpace(user.Name.String), user.EmailAddress)
		}
	}
	details := store.Details{"summary": outcomeSummary(d.Kind, words.AppName(app.Service, app.Destination), d.Version, d.Conclusion.String)}
	for k, v := range map[string]string{"by": by, "version": d.Version, "commit": d.CommitSha, "ci_url": d.CiUrl.String} {
		if v != "" {
			details[k] = v
		}
	}
	return events.Record(ctx, q, events.Event{
		Action: outcomeAction(d.Kind, d.Conclusion.String), ActorID: d.ActorID.Int64,
		Subject: &events.Subject{Type: "App", ID: app.ID}, Details: details, At: now,
	})
}

func outcomeAction(kind, conclusion string) string {
	return "app." + kind + "." + firstNonEmpty(conclusion, "finished")
}

func outcomeSummary(kind, appName, version, conclusion string) string {
	var what string
	switch kind {
	case "deploy":
		what = "Deploy of " + appName + " at"
	case "redeploy":
		what = "Redeploy of " + appName + " at"
	case "rollback":
		what = "Rollback of " + appName + " to"
	default:
		what = words.Humanize(kind) + " of " + appName + " at"
	}
	var outcome string
	switch conclusion {
	case "success":
		outcome = "succeeded"
	case "failure":
		outcome = "failed"
	case "cancelled":
		outcome = "was cancelled"
	case "timed_out":
		outcome = "timed out"
	default:
		outcome = "ended: " + firstNonEmpty(strings.ToLower(strings.ReplaceAll(conclusion, "_", " ")), "no conclusion")
	}
	return what + " " + version + " " + outcome
}

func changed(a, b db.Deploy) bool {
	return a.ReleaseID != b.ReleaseID || a.Version != b.Version || a.Status != b.Status || a.Conclusion != b.Conclusion ||
		a.CiRunID != b.CiRunID || a.CiUrl != b.CiUrl || !sameTime(a.CiUpdatedAt, b.CiUpdatedAt) ||
		!sameTime(a.StartedAt, b.StartedAt) || !sameTime(a.FinishedAt, b.FinishedAt)
}

func sameTime(a, b store.NullTime) bool {
	return a.Valid == b.Valid && (!a.Valid || a.Time.Time.Equal(b.Time.Time))
}

func nullTime(t time.Time) store.NullTime {
	if t.IsZero() {
		return store.NullTime{}
	}
	return store.NullTime{Time: store.Time{Time: t.UTC()}, Valid: true}
}

func nullString(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

func shortSHA(sha string) string { return sha[:min(7, len(sha))] }

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
