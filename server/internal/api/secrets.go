package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// secretFormat is a name GitHub can store: GITHUB_ names are its own.
var secretFormat = regexp.MustCompile(`\A(?:[A-Z_][A-Z0-9_]{0,127})\z`)

type secretRow = struct {
	Apps      []string   `json:"apps"`
	Id        int64      `json:"id"`
	LastSetAt *time.Time `json:"last_set_at"`
	Name      string     `json:"name"`
}

type projectSecrets = struct {
	Id           int64       `json:"id"`
	Name         string      `json:"name"`
	RepoFullName string      `json:"repo_full_name"`
	Secrets      []secretRow `json:"secrets"`
}

func (s *server) ListSecrets(ctx context.Context, _ ListSecretsRequestObject) (ListSecretsResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	projects, err := q.ListProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	names, err := q.ListAllSecretNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("list secret names: %w", err)
	}
	byProject := map[int64][]secretRow{}
	for _, n := range names {
		byProject[n.ProjectID] = append(byProject[n.ProjectID], secretRow{Apps: nonNil([]string(n.Apps)), Id: n.ID, LastSetAt: nullTime(n.LastSetAt), Name: n.Name})
	}
	out := SecretList{Projects: []projectSecrets{}}
	for _, p := range projects {
		out.Projects = append(out.Projects, projectSecrets{Id: p.ID, Name: p.Name, RepoFullName: p.RepoFullName, Secrets: nonNil(byProject[p.ID])})
	}
	return ListSecrets200JSONResponse(out), nil
}

// putSecret sends the value to GitHub, then records when and by whom. The
// value is never stored, logged or echoed.
func (s *server) putSecret(ctx context.Context, project db.Project, secret db.SecretName, value string, actorID int64) error {
	repo := githost.Repo{FullName: project.RepoFullName, Branch: project.DefaultBranch, InstallationID: project.InstallationID.Int64}
	if err := s.Actions.Git.PutSecret(ctx, repo, secret.Name, value); err != nil {
		return err
	}
	now := s.clock()
	return s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if err := q.MarkSecretSet(ctx, db.MarkSecretSetParams{ID: secret.ID, LastSetAt: store.NullTime{Time: store.Time{Time: now}, Valid: true}, UpdatedAt: store.Time{Time: now}}); err != nil {
			return err
		}
		return events.Record(ctx, q, events.Event{
			Action: "secret.set", ActorID: actorID, Subject: &events.Subject{Type: "SecretName", ID: secret.ID},
			Details: store.Details{"summary": "Set " + secret.Name + " on " + project.RepoFullName}, At: now,
		})
	})
}

func githubRefused(err error) (string, bool) {
	var gh *githost.Error
	if !errors.As(err, &gh) {
		return "", false
	}
	if errors.Is(err, githost.ErrRateLimited) {
		return gh.Message, true
	}
	msg := gh.Message
	if r := []rune(msg); len(r) > 200 {
		msg = string(r[:197]) + "..."
	}
	return "GitHub refused: " + msg, true
}

func (s *server) AddSecret(ctx context.Context, req AddSecretRequestObject) (AddSecretResponseObject, error) {
	u, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	if !s.allowed(ctx, s.SecretLimit) {
		return AddSecret429JSONResponse{Error: tooMany}, nil
	}
	in := orZero(req.Body)
	name := strings.ToUpper(strings.TrimSpace(in.Name))
	if !secretFormat.MatchString(name) || strings.HasPrefix(name, "GITHUB_") {
		return AddSecret422JSONResponse{Error: "Name must be letters, digits and underscores, not starting with GITHUB_"}, nil
	}
	now := s.clock()
	var project db.Project
	var secret db.SecretName
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		var err error
		if project, err = q.GetProject(ctx, req.Id); err != nil {
			return err
		}
		if _, err := q.GetSecretNameByName(ctx, db.GetSecretNameByNameParams{ProjectID: project.ID, Name: name}); err == nil {
			return &refusedErr{"Name has already been taken"}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		secret, err = q.AddSecretName(ctx, db.AddSecretNameParams{ProjectID: project.ID, Name: name, CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		return err
	})
	var refused *refusedErr
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return AddSecret404JSONResponse{Error: "Not found."}, nil
	case errors.As(err, &refused):
		return AddSecret422JSONResponse{Error: refused.msg}, nil
	case err != nil:
		return nil, err
	}
	if in.Value == nil || *in.Value == "" {
		return AddSecret201JSONResponse{Notice: name + " added."}, nil
	}
	if err := s.putSecret(ctx, project, secret, *in.Value, u.ID); err != nil {
		if msg, ok := githubRefused(err); ok {
			return AddSecret502JSONResponse{Error: msg}, nil
		}
		return nil, err
	}
	return AddSecret201JSONResponse{Notice: name + " added and set."}, nil
}

type refusedErr struct{ msg string }

func (e *refusedErr) Error() string { return e.msg }

func (s *server) SetSecret(ctx context.Context, req SetSecretRequestObject) (SetSecretResponseObject, error) {
	u, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	if !s.allowed(ctx, s.SecretLimit) {
		return SetSecret429JSONResponse{Error: tooMany}, nil
	}
	q := db.New(s.Store.ReadDB())
	secret, err := q.GetSecretName(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return SetSecret404JSONResponse{Error: "Not found."}, nil
	} else if err != nil {
		return nil, err
	}
	value := orZero(req.Body).Value
	if value == "" {
		return SetSecret422JSONResponse{Error: "Type a value for " + secret.Name + "."}, nil
	}
	project, err := q.GetProject(ctx, secret.ProjectID)
	if err != nil {
		return nil, err
	}
	if err := s.putSecret(ctx, project, secret, value, u.ID); err != nil {
		if msg, ok := githubRefused(err); ok {
			return SetSecret502JSONResponse{Error: msg}, nil
		}
		return nil, err
	}
	return SetSecret200JSONResponse{Notice: secret.Name + " set. Redeploy the apps that use it to pick it up."}, nil
}
