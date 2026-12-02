package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/bigint/meridian/server/internal/actions"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// secretFormat is a name GitHub can store: GITHUB_ names are its own.
var secretFormat = regexp.MustCompile(`\A(?:[A-Z_][A-Z0-9_]{0,127})\z`)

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
	sealed, err := q.ListSecretValueNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("list secret values: %w", err)
	}
	type key struct {
		project int64
		name    string
	}
	inMeridian := map[key]bool{}
	for _, v := range sealed {
		inMeridian[key{v.ProjectID, v.Name}] = true
	}
	// Where a value is comes from the data, not the mode: a value set before
	// a switch stays where it was set.
	byProject := map[int64][]SecretInfo{}
	for _, n := range names {
		where := SecretInfoStoredInNone
		switch {
		case inMeridian[key{n.ProjectID, n.Name}]:
			where = SecretInfoStoredInMeridian
		case n.LastSetAt.Valid:
			where = SecretInfoStoredInGithub
		}
		byProject[n.ProjectID] = append(byProject[n.ProjectID], SecretInfo{
			Apps: nonNil([]string(n.Apps)), Id: n.ID, LastSetAt: nullTime(n.LastSetAt), Name: n.Name, StoredIn: where,
		})
	}
	out := SecretList{Projects: []ProjectSecrets{}}
	for _, p := range projects {
		out.Projects = append(out.Projects, ProjectSecrets{Id: p.ID, Name: p.Name, RepoFullName: p.RepoFullName, DeployMode: DeployMode(p.DeployMode), Secrets: nonNil(byProject[p.ID])})
	}
	return ListSecrets200JSONResponse(out), nil
}

// noSecretsKey is why a nodes project can't take a secret value, or deploy
// with nodes at all: Meridian has no key to seal values with.
const noSecretsKey = "Set MERIDIAN_SECRETS_KEY before deploying with nodes."

// noSecretsKeyField is noSecretsKey as a project form's deploy_mode error, a
// fragment the form puts after the field's label: "Deploy with needs ...".
const noSecretsKeyField = "needs MERIDIAN_SECRETS_KEY set first"

// errNoSecretsKey is putSecret refusing a nodes project's value with no vault.
var errNoSecretsKey = errors.New("secrets: no MERIDIAN_SECRETS_KEY for a nodes project")

// putSecret sends the value to GitHub, or for a nodes project seals it into
// Meridian's own store, then records when and by whom. The value is never
// stored in the clear, logged or echoed, and a nodes project's value never
// goes to GitHub: with no vault it is errNoSecretsKey.
func (s *server) putSecret(ctx context.Context, project db.Project, secret db.SecretName, value string, actorID int64) error {
	nodes := project.DeployMode == actions.NodesMode
	var nonce, sealed []byte
	if nodes {
		if s.Vault == nil {
			return errNoSecretsKey
		}
		// Sealed for <project id>/<name>, as desired state opens it.
		var err error
		if nonce, sealed, err = s.Vault.Seal(project.ID, secret.Name, value); err != nil {
			return err
		}
	} else {
		repo := githost.Repo{FullName: project.RepoFullName, Branch: project.DefaultBranch, InstallationID: project.InstallationID.Int64}
		if err := s.Actions.Git.PutSecret(ctx, repo, secret.Name, value); err != nil {
			return err
		}
	}
	now := s.clock()
	return s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if nodes {
			if err := q.UpsertSecretValue(ctx, db.UpsertSecretValueParams{
				ProjectID: project.ID, Name: secret.Name, Nonce: nonce, Ciphertext: sealed,
				CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now},
			}); err != nil {
				return fmt.Errorf("store secret value: %w", err)
			}
		}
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
		if in.Value != nil && *in.Value != "" && project.DeployMode == actions.NodesMode && s.Vault == nil {
			return &refusedErr{noSecretsKey}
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
		if errors.Is(err, errNoSecretsKey) {
			return AddSecret422JSONResponse{Error: noSecretsKey}, nil
		}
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
		if errors.Is(err, errNoSecretsKey) {
			return SetSecret422JSONResponse{Error: noSecretsKey}, nil
		}
		if msg, ok := githubRefused(err); ok {
			return SetSecret502JSONResponse{Error: msg}, nil
		}
		return nil, err
	}
	if project.DeployMode == actions.NodesMode {
		// Nodes replace a unit whose env changed on their next poll.
		return SetSecret200JSONResponse{Notice: secret.Name + " set. The servers restart what reads it within seconds."}, nil
	}
	return SetSecret200JSONResponse{Notice: secret.Name + " set. Redeploy the apps that use it to pick it up."}, nil
}
