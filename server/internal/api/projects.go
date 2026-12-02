package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/bigint/meridian/server/internal/words"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/actions"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	gitsync "github.com/bigint/meridian/server/internal/sync"
)

// repoFormat is what a repository must look like.
var repoFormat = regexp.MustCompile(`\A[\w.-]+/[\w.-]+\z`)

var errNotFound = errors.New("not found")

// formErrors is a form's problems by field.
type formErrors map[string][]string

func (formErrors) Error() string { return "the project has problems" }

func (s *server) clock() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *server) ListProjects(ctx context.Context, _ ListProjectsRequestObject) (ListProjectsResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	projects, err := q.ListProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	counts, err := q.ListProjectAppCounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("count apps: %w", err)
	}
	apps := make(map[int64]int, len(counts))
	for _, c := range counts {
		apps[c.ProjectID] = int(c.Apps)
	}
	now := s.clock()
	out := ProjectList{Projects: make([]ProjectSummary, 0, len(projects))}
	for _, p := range projects {
		out.Projects = append(out.Projects, s.projectSummary(p, apps[p.ID], now))
	}
	return ListProjects200JSONResponse(out), nil
}

func (s *server) projectSummary(p db.Project, apps int, now time.Time) ProjectSummary {
	return ProjectSummary{
		Id:                p.ID,
		Name:              p.Name,
		RepoFullName:      p.RepoFullName,
		RepoUrl:           s.Git.RepoURL(p.RepoFullName),
		AppsCount:         apps,
		LastSyncedSha:     nullString(p.LastSyncedSha),
		SyncedAt:          nullTime(p.SyncedAt),
		CheckedAt:         nullTime(p.CheckedAt),
		SyncError:         nullString(p.SyncError),
		Unsynced:          gitsync.Unsynced(p.CheckedAt, p.CreatedAt, now),
		ConfigErrorsCount: len(p.ConfigErrors),
	}
}

func (s *server) GetProject(ctx context.Context, req GetProjectRequestObject) (GetProjectResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	p, err := q.GetProject(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return GetProject404JSONResponse{Error: "Not found."}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get project: %w", err)
	}
	apps, err := q.ListAppsByProject(ctx, p.ID)
	if err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}

	ref := p.DefaultBranch
	if p.LastSyncedSha.Valid {
		ref = p.LastSyncedSha.String
	}
	errs := make([]ProjectConfigError, 0, len(p.ConfigErrors))
	for _, e := range p.ConfigErrors {
		ce := ProjectConfigError{File: e.File, Line: e.Line, Message: e.Message}
		if e.File != nil {
			line := 0
			if e.Line != nil {
				line = *e.Line
			}
			url := s.Git.FileURL(p.RepoFullName, ref, *e.File, line)
			ce.Url = &url
		}
		errs = append(errs, ce)
	}

	out := make([]ProjectApp, 0, len(apps))
	shown := 0
	for _, a := range apps {
		if a.Kind != "accessories" {
			shown++
		}
		servers := 0
		for _, r := range a.Roles {
			servers += len(r.Hosts)
		}
		out = append(out, ProjectApp{
			Id:           a.ID,
			Name:         words.AppName(a.Service, a.Destination),
			Service:      a.Service,
			Destination:  a.Destination,
			ConfigPath:   a.ConfigPath,
			ServersCount: servers,
			Hostnames:    append([]string{}, a.Hostnames...),
		})
	}

	sum := s.projectSummary(p, shown, s.clock())
	var commitURL *string
	if p.LastSyncedSha.Valid {
		u := s.Git.CommitURL(p.RepoFullName, p.LastSyncedSha.String)
		commitURL = &u
	}
	var installation *int64
	if p.InstallationID.Valid {
		installation = &p.InstallationID.Int64
	}
	return GetProject200JSONResponse(Project{
		Id:                  sum.Id,
		Name:                sum.Name,
		RepoFullName:        sum.RepoFullName,
		RepoUrl:             sum.RepoUrl,
		AppsCount:           sum.AppsCount,
		LastSyncedSha:       sum.LastSyncedSha,
		SyncedAt:            sum.SyncedAt,
		CheckedAt:           sum.CheckedAt,
		SyncError:           sum.SyncError,
		Unsynced:            sum.Unsynced,
		ConfigErrorsCount:   sum.ConfigErrorsCount,
		DefaultBranch:       p.DefaultBranch,
		InstallationId:      installation,
		ConfigGlobs:         append([]string{}, p.ConfigGlobs...),
		DirectCommits:       p.DirectCommits,
		DeployMode:          DeployMode(p.DeployMode),
		LastSyncedCommitUrl: commitURL,
		KajiVersion:         s.KajiVersion,
		ConfigErrors:        errs,
		Apps:                out,
	}), nil
}

func (s *server) CreateProject(ctx context.Context, req CreateProjectRequestObject) (CreateProjectResponseObject, error) {
	user, ok := UserFrom(ctx)
	if !ok {
		return nil, errors.New("create project: no user in the context")
	}
	id, _, err := s.saveProject(ctx, 0, user.ID, orZero(req.Body))
	var invalid formErrors
	if errors.As(err, &invalid) {
		return CreateProject422JSONResponse{Errors: invalid}, nil
	}
	if err != nil {
		return nil, err
	}
	s.Syncs.SyncLater(id, false)
	return CreateProject201JSONResponse{Id: id}, nil
}

func (s *server) UpdateProject(ctx context.Context, req UpdateProjectRequestObject) (UpdateProjectResponseObject, error) {
	user, ok := UserFrom(ctx)
	if !ok {
		return nil, errors.New("update project: no user in the context")
	}
	_, resync, err := s.saveProject(ctx, req.Id, user.ID, orZero(req.Body))
	var invalid formErrors
	switch {
	case errors.Is(err, errNotFound):
		return UpdateProject404JSONResponse{Error: "Not found."}, nil
	case errors.As(err, &invalid):
		return UpdateProject422JSONResponse{Errors: invalid}, nil
	case err != nil:
		return nil, err
	}
	// The head hasn't moved, so only a forced sync reads the new settings.
	if resync {
		s.Syncs.SyncLater(req.Id, true)
	}
	return UpdateProject200JSONResponse{Resync: resync}, nil
}

// saveProject creates the project (id 0) or replaces the settings of project
// id, and records the event, in one transaction. It returns the project's id,
// and whether a setting that sync reads changed. A form with problems comes
// back as formErrors; a project that isn't there, errNotFound.
func (s *server) saveProject(ctx context.Context, id, actorID int64, in ProjectInput) (int64, bool, error) {
	if errs := requireKeys(
		required("name", in.Name), required("repo_full_name", in.RepoFullName), required("default_branch", in.DefaultBranch),
		nullable("installation_id", in.InstallationId), required("config_globs", in.ConfigGlobs), required("direct_commits", in.DirectCommits),
	); len(errs) > 0 {
		return 0, false, formErrors(errs)
	}
	now := s.clock()
	want := db.UpdateProjectParams{
		Name:           in.Name.orZero(),
		RepoFullName:   in.RepoFullName.orZero(),
		DefaultBranch:  in.DefaultBranch.orZero(),
		DirectCommits:  in.DirectCommits.orZero(),
		UpdatedAt:      store.Time{Time: now},
		InstallationID: sql.NullInt64{},
	}
	// Checked before they are split: a glob of many braces expands into a
	// great many paths at every sync.
	globErrs := checkGlobs(in.ConfigGlobs.orZero())
	if len(globErrs) == 0 {
		want.ConfigGlobs = normalizeGlobs(in.ConfigGlobs.orZero())
		if len(want.ConfigGlobs) > maxGlobs {
			globErrs = append(globErrs, tooManyGlobs)
		}
	}
	if inst := in.InstallationId.orZero(); inst > 0 {
		want.InstallationID = sql.NullInt64{Int64: inst, Valid: true}
	}

	var resync bool
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		var was db.Project
		if id != 0 {
			var err error
			if was, err = q.GetProject(ctx, id); errors.Is(err, sql.ErrNoRows) {
				return errNotFound
			} else if err != nil {
				return fmt.Errorf("get project: %w", err)
			}
		}
		errs, err := validateProject(ctx, q, want, id, globErrs)
		if err != nil {
			return err
		}
		if errs == nil {
			errs = formErrors{}
		}
		wasMode := was.DeployMode
		if wasMode == "" {
			wasMode = "ci" // a new project
		}
		mode := wasMode
		if in.DeployMode.Set {
			mode = in.DeployMode.orZero()
			switch {
			case mode != "ci" && mode != actions.NodesMode:
				errs["deploy_mode"] = append(errs["deploy_mode"], "must be ci or nodes")
			case mode == actions.NodesMode && wasMode != actions.NodesMode && s.Vault == nil:
				errs["deploy_mode"] = append(errs["deploy_mode"], noSecretsKeyField)
			}
		}
		// A nodes project's configs stay where they are: an app the new
		// settings no longer match would be removed from its servers. A
		// switch to CI in the same update may move them.
		if wasMode == actions.NodesMode && mode == actions.NodesMode {
			for field, changed := range map[string]bool{
				"repo_full_name": was.RepoFullName != want.RepoFullName,
				"default_branch": was.DefaultBranch != want.DefaultBranch,
				"config_globs":   want.ConfigGlobs != nil && !slices.Equal(was.ConfigGlobs, want.ConfigGlobs),
			} {
				if changed && len(errs[field]) == 0 {
					errs[field] = append(errs[field], movingNodesConfigs)
				}
			}
		}
		if len(errs) > 0 {
			return errs
		}

		action, summary := "project.created", "Added "+want.RepoFullName
		if id == 0 {
			p, err := q.CreateProject(ctx, db.CreateProjectParams{
				Name:           want.Name,
				GitHost:        "github",
				RepoFullName:   want.RepoFullName,
				DefaultBranch:  want.DefaultBranch,
				InstallationID: want.InstallationID,
				ConfigGlobs:    want.ConfigGlobs,
				DirectCommits:  want.DirectCommits,
				CreatedAt:      want.UpdatedAt,
				UpdatedAt:      want.UpdatedAt,
			})
			if err != nil {
				return fmt.Errorf("create project: %w", err)
			}
			id = p.ID
		} else {
			action, summary = "project.updated", "Updated "+want.RepoFullName
			resync = was.RepoFullName != want.RepoFullName || was.DefaultBranch != want.DefaultBranch ||
				was.InstallationID != want.InstallationID || !slices.Equal(was.ConfigGlobs, want.ConfigGlobs)
			if resync || was.Name != want.Name || was.DirectCommits != want.DirectCommits {
				want.ID = id
				if err := q.UpdateProject(ctx, want); err != nil {
					return fmt.Errorf("update project: %w", err)
				}
			}
		}
		if err := events.Record(ctx, q, events.Event{
			Action:  action,
			ActorID: actorID,
			Subject: &events.Subject{Type: "Project", ID: id},
			Details: store.Details{"summary": summary},
			At:      now,
		}); err != nil {
			return err
		}
		if mode == wasMode {
			return nil
		}
		if err := q.SetProjectDeployMode(ctx, db.SetProjectDeployModeParams{DeployMode: mode, UpdatedAt: store.Time{Time: now}, ID: id}); err != nil {
			return fmt.Errorf("set deploy mode: %w", err)
		}
		how := map[string]string{"ci": "CI", actions.NodesMode: "nodes"}[mode]
		return events.Record(ctx, q, events.Event{
			Action:  "project.deploy_mode",
			ActorID: actorID,
			Subject: &events.Subject{Type: "Project", ID: id},
			Details: store.Details{"summary": "Switched " + want.Name + " to deploying with " + how, "deploy_mode": mode},
			At:      now,
		})
	})
	if err != nil {
		return 0, false, err
	}
	return id, resync, nil
}

// movingNodesConfigs is a nodes project's form error on the repository,
// branch or config globs: a fragment put after the field's label.
const movingNodesConfigs = "can't change while deploying with Meridian's servers; switch to CI first"

// validateProject checks a project's settings, in a fixed order. id is
// the project being saved, 0 for a new one; globErrs is what checkGlobs found.
func validateProject(ctx context.Context, q *db.Queries, p db.UpdateProjectParams, id int64, globErrs []string) (formErrors, error) {
	errs := formErrors{}
	add := func(field, msg string) { errs[field] = append(errs[field], msg) }
	blank := func(s string) bool { return strings.TrimSpace(s) == "" }

	if blank(p.Name) {
		add("name", "can't be blank")
	}
	if blank(p.DefaultBranch) {
		add("default_branch", "can't be blank")
	}
	if blank(p.RepoFullName) {
		add("repo_full_name", "can't be blank")
	} else {
		_, err := q.GetProjectByRepo(ctx, db.GetProjectByRepoParams{Repo: p.RepoFullName, Except: id})
		if err == nil {
			add("repo_full_name", "has already been taken")
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("look for the repository: %w", err)
		}
	}
	if !validRepo(p.RepoFullName) {
		add("repo_full_name", "must look like owner/name")
	}
	switch {
	case len(globErrs) > 0:
		errs["config_globs"] = append(errs["config_globs"], globErrs...)
	case len(p.ConfigGlobs) == 0:
		add("config_globs", "can't be blank")
	}
	if len(errs) == 0 {
		return nil, nil
	}
	return errs, nil
}

// validRepo: the repository looks like owner/name, and neither is "." or
// "..", which would walk the Git host's API paths.
func validRepo(repo string) bool {
	owner, name, _ := strings.Cut(repo, "/")
	dots := func(s string) bool { return s == "." || s == ".." }
	return repoFormat.MatchString(repo) && !dots(owner) && !dots(name)
}

// The most config globs a project may have, and of each one: its bytes and
// its braces, each of which can multiply the paths it matches.
const (
	maxGlobs      = 100
	maxGlobBytes  = 255
	maxGlobBraces = 8
)

var tooManyGlobs = fmt.Sprintf("has too many globs (maximum is %d)", maxGlobs)

// checkGlobs is what is wrong with the config globs as sent, before they are
// split: too many items, or an item too long or of too many braces.
func checkGlobs(items []string) []string {
	var problems []string
	if len(items) > maxGlobs {
		problems = append(problems, tooManyGlobs)
	}
	if slices.ContainsFunc(items, func(g string) bool { return len(g) > maxGlobBytes }) {
		problems = append(problems, fmt.Sprintf("has a glob longer than %d bytes", maxGlobBytes))
	}
	if slices.ContainsFunc(items, func(g string) bool { return strings.Count(g, "{") > maxGlobBraces }) {
		problems = append(problems, fmt.Sprintf("has a glob with more than %d braces", maxGlobBraces))
	}
	return problems
}

// normalizeGlobs splits every item on whitespace and commas, drops blanks and
// duplicates, and keeps the order.
func normalizeGlobs(items []string) store.Strings {
	globs := store.Strings{}
	for _, item := range items {
		for _, g := range strings.FieldsFunc(item, func(r rune) bool {
			return r == ',' || r == ' ' || (r >= '\t' && r <= '\r')
		}) {
			if !slices.Contains(globs, g) {
				globs = append(globs, g)
			}
		}
	}
	return globs
}

func (s *server) DeleteProject(ctx context.Context, req DeleteProjectRequestObject) (DeleteProjectResponseObject, error) {
	user, ok := UserFrom(ctx)
	if !ok {
		return nil, errors.New("delete project: no user in the context")
	}
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		p, err := q.GetProject(ctx, req.Id)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		} else if err != nil {
			return fmt.Errorf("get project: %w", err)
		}
		apps, err := q.ListAppsByProject(ctx, p.ID)
		if err != nil {
			return fmt.Errorf("list apps: %w", err)
		}
		for _, a := range apps {
			if err := gitsync.RemoveApp(ctx, q, a.ID); err != nil {
				return err
			}
		}
		if err := q.DeleteSecretNamesByProject(ctx, p.ID); err != nil {
			return fmt.Errorf("delete secret names: %w", err)
		}
		if err := q.DeleteProject(ctx, p.ID); err != nil {
			return fmt.Errorf("delete project: %w", err)
		}
		return events.Record(ctx, q, events.Event{
			Action:  "project.removed",
			ActorID: user.ID,
			Details: store.Details{"summary": "Removed " + p.RepoFullName},
			At:      s.clock(),
		})
	})
	if errors.Is(err, errNotFound) {
		return DeleteProject404JSONResponse{Error: "Not found."}, nil
	}
	if err != nil {
		return nil, err
	}
	return DeleteProject204Response{}, nil
}

func (s *server) SyncProject(ctx context.Context, req SyncProjectRequestObject) (SyncProjectResponseObject, error) {
	p, err := db.New(s.Store.ReadDB()).GetProject(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return SyncProject404JSONResponse{Error: "Not found."}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get project: %w", err)
	}
	s.Syncs.SyncLater(p.ID, true)
	return SyncProject202JSONResponse{RepoFullName: p.RepoFullName}, nil
}
