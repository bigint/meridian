// Package actions is what Meridian does to an infrastructure repository when
// someone asks: deploy, roll back and redeploy an app, and propose changes
// (the CI workflow, a new app, tunnel connectors) as a pull request or a
// direct commit. Deploys and rollbacks are commits to an app's version file;
// CI runs Kaji.
package actions

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/bigint/meridian/server/internal/words"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	gitsync "github.com/bigint/meridian/server/internal/sync"
	"github.com/bigint/meridian/server/internal/templates"
)

const (
	// WorkflowFile is the deploy workflow's file name, and WorkflowPath where it lives.
	WorkflowFile = "meridian-deploy.yml"
	WorkflowPath = ".github/workflows/" + WorkflowFile
	accessories  = "accessories"
)

// VersionFormat is a Docker image tag. Kaji names containers after it, and
// CI passes it as --version, so it can't start with "-" (Kaji would read a flag).
var VersionFormat = regexp.MustCompile(`\A\w[\w.-]{0,127}\z`)

// NodesMode is the deploy_mode of a project whose Kaji nodes deploy it.
const NodesMode = "nodes"

// Done is what a deploy, rollback or redeploy did: the version it asked for,
// and whether the project's nodes deploy it rather than CI, as the action
// itself read the project.
type Done struct {
	Version string
	Nodes   bool
}

// Refused is a request Meridian turns down, in words for the person.
type Refused struct{ Message string }

func (r *Refused) Error() string { return r.Message }

// ErrMoved is a version file that changed in Git since Meridian read it.
var ErrMoved = errors.New("the version file changed in Git")

// Actions does the work. Git writes; Now is the clock.
type Actions struct {
	Store  *store.Store
	Git    githost.Writer
	Reader githost.Host
	// KajiVersion is the Kaji release CI downloads: Meridian's own version,
	// "dev" for the latest release.
	KajiVersion string
	Parser      Parser
	Now         func() time.Time

	// locks holds a *sync.Mutex per app ID: Deploy, DeployBuilt and RollBack
	// of one app run one at a time, from reading the app to recording what
	// they did. Meridian is one process, so a roll back and a build's deploy
	// can't interleave.
	locks sync.Map
}

// lockApp holds the app's lock until the returned func runs.
func (a *Actions) lockApp(appID int64) func() {
	m, _ := a.locks.LoadOrStore(appID, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func (a *Actions) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

// target is an app with its project, read for one action.
type target struct {
	app     db.App
	project db.Project
}

func (t target) repo() githost.Repo {
	return githost.Repo{FullName: t.project.RepoFullName, Branch: t.project.DefaultBranch, InstallationID: t.project.InstallationID.Int64}
}

func (t target) nodes() bool { return t.project.DeployMode == NodesMode }

func (t target) done(version string) Done { return Done{Version: version, Nodes: t.nodes()} }

func (t target) name() string { return words.AppName(t.app.Service, t.app.Destination) }

func (t target) versionFile() string {
	if t.app.VersionPath.Valid && t.app.VersionPath.String != "" {
		return t.app.VersionPath.String
	}
	return gitsync.VersionPath(t.app.ConfigPath, t.app.Destination)
}

func (a *Actions) load(ctx context.Context, appID int64) (target, error) {
	q := db.New(a.Store.ReadDB())
	app, err := q.GetApp(ctx, appID)
	if err != nil {
		return target{}, err
	}
	project, err := q.GetProject(ctx, app.ProjectID)
	if err != nil {
		return target{}, err
	}
	if app.Kind == accessories {
		return target{}, &Refused{words.AppName(app.Service, app.Destination) + " only runs accessories: start them with kaji accessory up, not a deploy"}
	}
	return target{app, project}, nil
}

// Trailer names the person behind a commit.
func Trailer(u auth.User) string {
	return fmt.Sprintf("Meridian-Actor: %s <%s>", u.DisplayName(), u.EmailAddress)
}

// SkipCI in a commit's message keeps GitHub's push workflows from running
// for it, and Meridian's builds from building it: Meridian's own commits to
// a version file carry it, so a deploy is never built as a new commit when
// the source repo is the infra repo. A person can opt a commit out too.
const SkipCI = "[skip ci]"

// commitMessage is a version-file commit's message. trailer names the
// person who asked; "" when Meridian commits on its own.
func commitMessage(t target, verb, version, trailer, body string) string {
	scope := t.app.Service
	if t.app.Destination != "" {
		scope += "-" + t.app.Destination
	}
	parts := []string{fmt.Sprintf("%s(%s): %s", verb, scope, version)}
	if body != "" {
		parts = append(parts, body)
	}
	if t.nodes() {
		// The project's nodes deploy it: GitHub runs no push workflow for
		// a commit that says so, so the CI deploy workflow stays out of it.
		parts = append(parts, SkipCI)
	}
	if trailer != "" {
		parts = append(parts, trailer)
	}
	return strings.Join(parts, "\n\n")
}

// readVersionFile is the version file now, or nil when it isn't there.
func (a *Actions) readVersionFile(ctx context.Context, t target) (*githost.Content, error) {
	c, err := a.Git.File(ctx, t.repo(), t.versionFile(), "")
	if errors.Is(err, githost.ErrNotFound) {
		return nil, nil
	}
	return c, err
}

// Deploy writes version to the app's version file. Passing the blob SHA it
// read makes a concurrent change by someone else fail instead of being
// overwritten.
func (a *Actions) Deploy(ctx context.Context, appID int64, version string, u auth.User) (Done, error) {
	defer a.lockApp(appID)()
	t, err := a.load(ctx, appID)
	if err != nil {
		return Done{}, err
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return Done{}, &Refused{"Version can't be blank"}
	}
	if !VersionFormat.MatchString(version) {
		return Done{}, &Refused{"Version must be an image tag: letters, digits, _ . and -, not starting with . or -"}
	}
	current, err := a.readVersionFile(ctx, t)
	if err != nil {
		return Done{}, err
	}
	sha := ""
	if current != nil {
		// The commit would change no file, so the workflow would never run
		// and the deploy would wait forever.
		if strings.TrimSpace(current.Content) == version {
			return Done{}, &Refused{fmt.Sprintf("%s is already in %s. Use Redeploy to run it again.", version, t.versionFile())}
		}
		sha = current.SHA
	}
	commit, err := a.Git.WriteFile(ctx, t.repo(), t.versionFile(), version+"\n", commitMessage(t, "deploy", version, Trailer(u), ""), sha, "")
	if err != nil {
		return Done{}, moved(err)
	}
	return t.done(version), a.recordDeploy(ctx, t, "deploy", version, commit, u.ID, nil, nil)
}

// DeployBuilt commits a tag Meridian built and pushed to the app's version
// file, as Deploy does, for no one: the deploy has no actor, and Activity
// says Meridian did it. A tag already in the version file is no change and
// no error, so a build that deploys the version a person just deployed by
// hand does nothing. It deploys only where Deploy on push is on as it reads
// the app, under the app's lock, so a roll back that turned it off since the
// build started wins.
func (a *Actions) DeployBuilt(ctx context.Context, appID int64, tag string) (Done, error) {
	defer a.lockApp(appID)()
	t, err := a.load(ctx, appID)
	if err != nil {
		return Done{}, err
	}
	if !t.nodes() {
		return Done{}, &Refused{BuildsNeedNodes}
	}
	if !VersionFormat.MatchString(tag) {
		return Done{}, &Refused{"Version must be an image tag: letters, digits, _ . and -, not starting with . or -"}
	}
	if !t.app.DeployOnPush {
		return Done{}, nil
	}
	current, err := a.readVersionFile(ctx, t)
	if err != nil {
		return Done{}, err
	}
	sha := ""
	if current != nil {
		if strings.TrimSpace(current.Content) == tag {
			return Done{}, nil
		}
		sha = current.SHA
	}
	commit, err := a.Git.WriteFile(ctx, t.repo(), t.versionFile(), tag+"\n", commitMessage(t, "deploy", tag, "", ""), sha, "")
	if err != nil {
		return Done{}, moved(err)
	}
	return t.done(tag), a.recordDeploy(ctx, t, "deploy", tag, commit, 0, store.Details{"by": "Meridian"}, nil)
}

// BuildsNeedNodes is why a ci project has no builds.
const BuildsNeedNodes = "Builds work only in a project deploying with Meridian's servers."

// RollBack reverts the newest release: the version file goes back to what it
// held before that release's commit. If Git has moved on since the last sync,
// the release isn't the newest any more and reverting it would discard the
// newer change, so that's a conflict. It returns the version restored.
//
// In a nodes project it also turns Deploy on push off for the app, in the
// same transaction, so the next push builds but can't undo the roll back.
func (a *Actions) RollBack(ctx context.Context, appID, releaseID int64, u auth.User) (Done, error) {
	defer a.lockApp(appID)()
	t, err := a.load(ctx, appID)
	if err != nil {
		return Done{}, err
	}
	q := db.New(a.Store.ReadDB())
	release, err := q.GetRelease(ctx, releaseID)
	if err != nil || release.AppID != appID {
		return Done{}, sql.ErrNoRows
	}
	latest, err := q.GetLatestRelease(ctx, appID)
	if err != nil || latest.ID != release.ID {
		return Done{}, &Refused{"Only the newest release can be rolled back"}
	}
	commits, err := a.Reader.Commits(ctx, t.repo(), t.versionFile(), 1)
	if err != nil {
		return Done{}, err
	}
	if len(commits) == 0 || commits[0].SHA != release.CommitSha {
		return Done{}, ErrMoved
	}
	short := release.CommitSha[:min(7, len(release.CommitSha))]
	parent, err := a.Git.ParentSHA(ctx, t.repo(), release.CommitSha)
	if err != nil {
		return Done{}, err
	}
	nothing := &Refused{fmt.Sprintf("Nothing to roll back to: %s didn't exist before %s. Deploy a version instead.", t.versionFile(), short)}
	if parent == "" {
		return Done{}, nothing
	}
	before, err := a.Git.File(ctx, t.repo(), t.versionFile(), parent)
	if errors.Is(err, githost.ErrNotFound) {
		return Done{}, nothing
	} else if err != nil {
		return Done{}, err
	}
	previous := strings.TrimSpace(before.Content)
	current, err := a.readVersionFile(ctx, t)
	if err != nil {
		return Done{}, err
	}
	sha := ""
	if current != nil {
		sha = current.SHA
	}
	commit, err := a.Git.WriteFile(ctx, t.repo(), t.versionFile(), previous+"\n",
		commitMessage(t, "rollback", previous, Trailer(u), "This reverts commit "+release.CommitSha+"."), sha, "")
	if err != nil {
		return Done{}, moved(err)
	}
	if !t.nodes() {
		return t.done(previous), a.recordDeploy(ctx, t, "rollback", previous, commit, u.ID, nil, nil)
	}
	pause := func(q *db.Queries) error {
		return q.PauseDeployOnPush(ctx, db.PauseDeployOnPushParams{
			DeployPausedAt: store.NullTime{Time: store.Time{Time: a.now()}, Valid: true}, ID: t.app.ID,
		})
	}
	return t.done(previous), a.recordDeploy(ctx, t, "rollback", previous, commit, u.ID, store.Details{"deploy_on_push": false}, pause)
}

// Redeploy runs the CI workflow again for the version in the version file,
// read now, so a version that just landed is never replaced by the one
// before it. The deploy is recorded with that version at the head the run
// starts from. It returns the version.
//
// A nodes project has no workflow: the app's redeploy counter moves, which
// changes its units' fingerprints, so its nodes deploy it again. The counter
// and the deploy move in one transaction.
func (a *Actions) Redeploy(ctx context.Context, appID int64, u auth.User) (Done, error) {
	t, err := a.load(ctx, appID)
	if err != nil {
		return Done{}, err
	}
	nodes := t.nodes()
	if nodes {
		// With no server, no node would ever take it up, and the deploy
		// would wait forever.
		assigned, err := db.New(a.Store.ReadDB()).ListAssignmentsByApp(ctx, t.app.ID)
		if err != nil {
			return Done{}, err
		}
		if len(assigned) == 0 {
			return Done{}, &Refused{t.name() + " has no server assigned"}
		}
	}
	current, err := a.readVersionFile(ctx, t)
	if err != nil {
		return Done{}, err
	}
	version := ""
	if current != nil {
		version = strings.TrimSpace(current.Content)
	}
	if version == "" {
		return Done{}, &Refused{t.name() + " has no version file yet: deploy a version first"}
	}
	head, err := a.Reader.HeadSHA(ctx, t.repo())
	if err != nil {
		return Done{}, err
	}
	if !nodes {
		if err := a.Git.DispatchWorkflow(ctx, t.repo(), WorkflowFile, map[string]any{
			"config": t.app.ConfigPath, "destination": t.app.Destination, "version": version,
		}); err != nil {
			return Done{}, err
		}
	}
	now := a.now()
	actor := sql.NullInt64{Int64: u.ID, Valid: true}
	err = a.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if nodes {
			if err := q.IncrementAppRedeploys(ctx, db.IncrementAppRedeploysParams{UpdatedAt: store.Time{Time: now}, ID: t.app.ID}); err != nil {
				return fmt.Errorf("count redeploy: %w", err)
			}
		}
		existing, err := q.GetDeployByCommit(ctx, db.GetDeployByCommitParams{AppID: t.app.ID, CommitSha: head})
		switch {
		case nodes && err == nil:
			// One deploy per commit: the one at the head starts over, made
			// now, so reports from before it don't decide it.
			if err := q.RestartDeploy(ctx, db.RestartDeployParams{
				Kind: "redeploy", ActorID: actor, Version: version,
				CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}, ID: existing.ID,
			}); err != nil {
				return fmt.Errorf("record redeploy: %w", err)
			}
		case errors.Is(err, sql.ErrNoRows):
			if _, err := q.CreateDeploy(ctx, db.CreateDeployParams{
				AppID: t.app.ID, ActorID: actor, Kind: "redeploy", Version: version,
				CommitSha: head, Status: "pending", CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now},
			}); err != nil {
				return fmt.Errorf("record redeploy: %w", err)
			}
		case err != nil:
			return err
		case existing.Version != version:
			if err := q.SetDeployVersion(ctx, db.SetDeployVersionParams{ID: existing.ID, Version: version, UpdatedAt: store.Time{Time: now}}); err != nil {
				return err
			}
		}
		return events.Record(ctx, q, events.Event{
			Action: "app.redeploy", ActorID: u.ID, Subject: &events.Subject{Type: "App", ID: t.app.ID},
			Details: store.Details{"summary": "Redeployed " + t.name() + " at " + version, "version": version}, At: now,
		})
	})
	return t.done(version), err
}

// recordDeploy records the deploy a version-file commit made, and its
// event, in one transaction. actorID 0 is no one: Meridian. extra joins the
// event's details, and also, when set, writes in the same transaction.
func (a *Actions) recordDeploy(ctx context.Context, t target, kind, version, commit string, actorID int64, extra store.Details, also func(*db.Queries) error) error {
	now := a.now()
	verb := map[string]string{"deploy": "Deployed", "rollback": "Rolled back"}[kind]
	actor := sql.NullInt64{Int64: actorID, Valid: actorID != 0}
	details := store.Details{"summary": verb + " " + t.name() + " to " + version, "commit": commit, "version": version}
	for k, v := range extra {
		details[k] = v
	}
	return a.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if also != nil {
			if err := also(q); err != nil {
				return err
			}
		}
		// A sync of a nodes project that read the commit first has made it a
		// deploy with no actor: it is this one. A CI commit never has one
		// yet, and the project may have switched to nodes mid-action.
		existing, err := q.GetDeployByCommit(ctx, db.GetDeployByCommitParams{AppID: t.app.ID, CommitSha: commit})
		switch {
		case err == nil:
			if err := q.ClaimDeploy(ctx, db.ClaimDeployParams{Kind: kind, ActorID: actor, UpdatedAt: store.Time{Time: now}, ID: existing.ID}); err != nil {
				return fmt.Errorf("record %s: %w", kind, err)
			}
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return err
		default:
			if _, err := q.CreateDeploy(ctx, db.CreateDeployParams{
				AppID: t.app.ID, ActorID: actor, Kind: kind, Version: version,
				CommitSha: commit, Status: "pending", CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now},
			}); err != nil {
				return fmt.Errorf("record %s: %w", kind, err)
			}
		}
		return events.Record(ctx, q, events.Event{
			Action: "app." + kind, ActorID: actorID, Subject: &events.Subject{Type: "App", ID: t.app.ID},
			Details: details, At: now,
		})
	})
}

// moved turns GitHub's "the file changed" into ErrMoved.
func moved(err error) error {
	if errors.Is(err, githost.ErrConflict) {
		return ErrMoved
	}
	return err
}

// Proposal is where a change went: a pull request, or a commit on the branch.
type Proposal struct {
	URL    string
	Number int
	Direct bool
}

// Propose puts files in the project's repository: a pull request by
// default; a direct commit when the project allows it. Files are written in
// the order given.
func (a *Actions) Propose(ctx context.Context, project db.Project, files []File, title, body, slug string, u auth.User) (Proposal, error) {
	repo := githost.Repo{FullName: project.RepoFullName, Branch: project.DefaultBranch, InstallationID: project.InstallationID.Int64}
	message := title + "\n\n" + Trailer(u)
	write := func(f File, branch string) (string, error) {
		existing, err := a.Git.File(ctx, repo, f.Path, branch)
		sha := ""
		if err == nil {
			sha = existing.SHA
		} else if !errors.Is(err, githost.ErrNotFound) {
			return "", err
		}
		return a.Git.WriteFile(ctx, repo, f.Path, f.Content, message, sha, branch)
	}
	paths := make([]any, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	now := a.now()
	if project.DirectCommits {
		var sha string
		for _, f := range files {
			var err error
			if sha, err = write(f, project.DefaultBranch); err != nil {
				return Proposal{}, err
			}
		}
		err := a.Store.WriteTx(ctx, func(tx *sql.Tx) error {
			return events.Record(ctx, db.New(tx), events.Event{
				Action: "project.committed", ActorID: u.ID, Subject: &events.Subject{Type: "Project", ID: project.ID},
				Details: store.Details{"summary": title, "commit": sha, "files": paths}, At: now,
			})
		})
		return Proposal{URL: a.Reader.CommitURL(project.RepoFullName, sha), Direct: true}, err
	}
	suffix := make([]byte, 3)
	if _, err := rand.Read(suffix); err != nil {
		return Proposal{}, err
	}
	branch := "meridian/" + slug + "-" + hex.EncodeToString(suffix)
	head, err := a.Reader.HeadSHA(ctx, repo)
	if err != nil {
		return Proposal{}, err
	}
	if err := a.Git.CreateBranch(ctx, repo, branch, head); err != nil {
		return Proposal{}, err
	}
	for _, f := range files {
		if _, err := write(f, branch); err != nil {
			return Proposal{}, err
		}
	}
	number, url, err := a.Git.CreatePullRequest(ctx, repo, branch, title, body)
	if err != nil {
		return Proposal{}, err
	}
	err = a.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		return events.Record(ctx, db.New(tx), events.Event{
			Action: "project.pull_request", ActorID: u.ID, Subject: &events.Subject{Type: "Project", ID: project.ID},
			Details: store.Details{"summary": title, "pull_request": url, "files": paths}, At: now,
		})
	})
	return Proposal{URL: url, Number: number, Direct: false}, err
}

// File is one file of a proposal.
type File struct{ Path, Content string }

// ProposeWorkflow adds the CI workflow that runs Kaji.
func (a *Actions) ProposeWorkflow(ctx context.Context, project db.Project, u auth.User) (Proposal, error) {
	version := a.KajiVersion
	if version == "" || version == "dev" {
		version = "latest"
	}
	content := templates.Render("github/meridian-deploy.yml", map[string]string{"branch": project.DefaultBranch, "kaji_version": version})
	return a.Propose(ctx, project, []File{{WorkflowPath, content}},
		"ci: deploy with Kaji when a version file changes",
		"Adds the workflow Meridian uses to ship deploys, rollbacks and redeploys. Every run is `kaji deploy` from this repository, with Kaji "+version+" from Meridian's releases.\n\nBefore merging, add the `KAJI_SSH_KEY` (the deploy key, PEM) and `REGISTRY_PASSWORD` repository secrets, plus any secrets your configs reference.",
		"ci", u)
}
