// Package builds builds apps' images from their source repos: Poll queues a
// build when a source repo's default branch has a new head, and the Runner
// builds each one on the build server's Docker over SSH, pushes it to the
// config's registry, and asks for a deploy where Deploy on push is on.
package builds

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// NodesMode is the deploy mode whose apps Meridian builds.
const NodesMode = "nodes"

// shortSHA is the tag a build pushes: the commit's first 7 characters, as
// kamal build tags.
func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// source is one source repo and image that Build-on-push apps share, with
// those apps.
type source struct {
	repo, image string
	apps        []db.App
}

// SkipCI in a commit's message keeps Poll from building it. Meridian's own
// commits to a version file carry it, so a deploy is never built as a new
// commit when the source repo is the infra repo; a person can opt out too.
const SkipCI = "[skip ci]"

// Poll reads, for each app of the project with Build on push and a source
// repo, the newest commits of the repo's default branch, and takes the
// newest whose message lacks SkipCI: the head to build. With none among
// them, nothing is queued. A head with no build of the app's image yet is
// queued, and the project's older queued builds of the image are cancelled: the newest
// commit wins. A repo the Git host won't let Meridian
// read queues nothing and becomes the app's build problem, which a later
// read clears. Projects deploying with CI build nothing.
func Poll(ctx context.Context, st *store.Store, git githost.Host, projectID int64, now time.Time) error {
	q := db.New(st.ReadDB())
	project, err := q.GetProject(ctx, projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("builds: get project %d: %w", projectID, err)
	}
	if project.DeployMode != NodesMode {
		return nil
	}
	apps, err := q.ListAppsByProject(ctx, projectID)
	if err != nil {
		return fmt.Errorf("builds: list apps of project %d: %w", projectID, err)
	}
	var sources []*source
	for _, app := range apps {
		if !app.BuildOnPush || app.SourceRepo.String == "" || app.Image.String == "" {
			continue
		}
		var s *source
		for _, have := range sources {
			if have.repo == app.SourceRepo.String && have.image == app.Image.String {
				s = have
			}
		}
		if s == nil {
			s = &source{repo: app.SourceRepo.String, image: app.Image.String}
			sources = append(sources, s)
		}
		s.apps = append(s.apps, app)
	}

	heads := map[string]string{} // a repo's head, read once per poll
	for _, s := range sources {
		head, ok := heads[s.repo]
		if !ok {
			var problem string
			head, problem, err = readHead(ctx, git, project, s.repo)
			if err != nil {
				return err
			}
			if err := setProblem(ctx, st, s.apps, problem); err != nil {
				return err
			}
			if problem != "" {
				continue
			}
			heads[s.repo] = head
		} else if err := setProblem(ctx, st, s.apps, ""); err != nil {
			return err
		}
		if head == "" {
			continue
		}
		if err := queue(ctx, st, projectID, s, head, now); err != nil {
			return err
		}
	}
	return nil
}

// readHead is the newest commit of repo's default branch whose message
// lacks SkipCI, read with the project's installation; "" when the newest
// commits all carry it. A Git host's refusal is a problem for the app's
// page, not an error.
func readHead(ctx context.Context, git githost.Host, project db.Project, repo string) (head, problem string, err error) {
	r := githost.Repo{FullName: repo, InstallationID: project.InstallationID.Int64}
	var commits []githost.Commit
	r.Branch, err = git.DefaultBranch(ctx, r)
	if err == nil {
		commits, err = git.BranchCommits(ctx, r)
	}
	if err == nil {
		for _, c := range commits {
			if !strings.Contains(c.Message, SkipCI) {
				return c.SHA, "", nil
			}
		}
		return "", "", nil
	}
	if failure, ok := errors.AsType[*githost.Error](err); ok {
		if errors.Is(failure, githost.ErrNotFound) {
			return "", fmt.Sprintf("Meridian can't read %s through the project's GitHub App installation, so it can't build it.", repo), nil
		}
		return "", fmt.Sprintf("Meridian couldn't read %s to build it: %s", repo, failure.Message), nil
	}
	return "", "", fmt.Errorf("builds: read the head of %s: %w", repo, err)
}

// setProblem writes problem ("" for none) on each app whose build problem
// differs.
func setProblem(ctx context.Context, st *store.Store, apps []db.App, problem string) error {
	want := sql.NullString{String: problem, Valid: problem != ""}
	return st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		for _, app := range apps {
			if app.BuildProblem == want {
				continue
			}
			if err := q.SetAppBuildProblem(ctx, db.SetAppBuildProblemParams{BuildProblem: want, ID: app.ID}); err != nil {
				return fmt.Errorf("builds: set the build problem of app %d: %w", app.ID, err)
			}
		}
		return nil
	})
}

// queue records a queued build of s.image at head unless there is one, and
// cancels the image's queued builds of other commits when it does.
func queue(ctx context.Context, st *store.Store, projectID int64, s *source, head string, now time.Time) error {
	return st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		at := store.Time{Time: now.UTC()}
		n, err := q.QueueBuild(ctx, db.QueueBuildParams{
			ProjectID: projectID, SourceRepo: s.repo, CommitSha: head, Image: s.image, Tag: shortSHA(head), CreatedAt: at,
		})
		if err != nil {
			return fmt.Errorf("builds: queue %s at %s: %w", s.image, head, err)
		}
		if n == 0 {
			return nil
		}
		err = q.SupersedeQueuedBuilds(ctx, db.SupersedeQueuedBuildsParams{
			Error:      sql.NullString{String: "superseded by " + shortSHA(head), Valid: true},
			FinishedAt: store.NullTime{Time: at, Valid: true}, ProjectID: projectID, Image: s.image, CommitSha: head,
		})
		if err != nil {
			return fmt.Errorf("builds: supersede the queued builds of %s: %w", s.image, err)
		}
		return nil
	})
}
