package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/deployments"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/placement"
	"github.com/bigint/meridian/server/internal/service"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const msgNoService = "No such service."
const msgNoDeployment = "No such deployment."

// apiSettings is a service's stored settings as the API shows them: the
// two share their JSON.
func apiSettings(raw []byte) (ServiceSettings, error) {
	var out ServiceSettings
	err := json.Unmarshal(raw, &out)
	return out, err
}

// serviceSettings is the API's settings as a service keeps them.
func serviceSettings(in ServiceSettings) (service.Settings, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return service.Settings{}, err
	}
	var out service.Settings
	err = json.Unmarshal(raw, &out)
	return out, err
}

// validationErrors is Validate's lines, under key.
func validationErrors(key string, err error) map[string][]string {
	return map[string][]string{key: strings.Split(err.Error(), "\n")}
}

// changes counts the settings that differ between old and new; each part of
// the source counts on its own.
func changes(old, new service.Settings) int {
	n := 0
	count := func(differ bool) {
		if differ {
			n++
		}
	}
	o, w := old.Source, new.Source
	count(o.Kind != w.Kind)
	count(o.Repo != w.Repo)
	count(o.Branch != w.Branch)
	count(o.RootDir != w.RootDir)
	count(o.Image != w.Image)
	count(old.BuildCommand != new.BuildCommand)
	count(old.StartCommand != new.StartCommand)
	count(old.Port != new.Port)
	count(old.HealthPath != new.HealthPath)
	count(old.Restart != new.Restart)
	count(old.AutoDeploy != new.AutoDeploy)
	return n
}

func timePtr(t store.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	u := t.Time.Time.UTC()
	return &u
}

// deploymentJSON is d as the API shows it; actor is who asked, if anyone.
func deploymentJSON(d db.Deployment, actor *string) Deployment {
	return Deployment{
		Id: d.ID, ServiceId: d.ServiceID, Kind: DeploymentKind(d.Kind), CommitSha: d.CommitSha, CommitMessage: d.CommitMessage,
		Image: d.Image, Status: DeploymentStatus(d.Status), Error: nullString(d.Error), Actor: actor,
		CreatedAt: d.CreatedAt.Time.UTC(), StartedAt: timePtr(d.StartedAt), FinishedAt: timePtr(d.FinishedAt),
	}
}

// actorName is the display name of the user who made d.
func (s *server) actorName(ctx context.Context, id sql.NullInt64) (*string, error) {
	if !id.Valid {
		return nil, nil
	}
	u, err := db.New(s.Store.ReadDB()).GetUser(ctx, id.Int64)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	name := u.EmailAddress
	if u.Name.Valid && strings.TrimSpace(u.Name.String) != "" {
		name = u.Name.String
	}
	return &name, nil
}

func (s *server) deploymentOut(ctx context.Context, d db.Deployment) (Deployment, error) {
	actor, err := s.actorName(ctx, d.ActorID)
	if err != nil {
		return Deployment{}, err
	}
	return deploymentJSON(d, actor), nil
}

// head is the newest commit of a repo service's branch, and its message.
func (s *server) head(ctx context.Context, src service.Source) (sha, message string, err error) {
	if s.Git == nil {
		return "", "", &githost.Error{Message: "GitHub isn't connected."}
	}
	repo := githost.Repo{FullName: src.Repo, Branch: src.Branch}
	if sha, err = s.Git.HeadSHA(ctx, repo); err != nil {
		return "", "", err
	}
	if cs, err := s.Git.Commits(ctx, repo, 1); err == nil && len(cs) > 0 && cs[0].SHA == sha {
		message = cs[0].Message
	}
	return sha, message, nil
}

func (s *server) CreateService(ctx context.Context, req CreateServiceRequestObject) (CreateServiceResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := db.New(s.Store.ReadDB()).GetProject(ctx, req.Id); errors.Is(err, sql.ErrNoRows) {
		return CreateService404JSONResponse{Error: "No such project."}, nil
	} else if err != nil {
		return nil, err
	}
	var in ServiceInput
	if req.Body != nil {
		in = *req.Body
	}
	name := strings.TrimSpace(deref(in.Name))
	settings := service.Defaults(string(in.Source.Kind))
	src, err := serviceSettings(ServiceSettings{Source: in.Source})
	if err != nil {
		return nil, err
	}
	settings.Source = src.Source
	invalid := map[string][]string{}
	if !service.ValidName(name) {
		invalid["name"] = []string{msgBadName}
	}
	if err := settings.Validate(); err != nil {
		maps.Copy(invalid, validationErrors("source", err))
	}
	if len(invalid) > 0 {
		return CreateService422JSONResponse{Errors: invalid}, nil
	}
	var sha, message string
	if settings.Source.Kind == service.KindRepo {
		if sha, message, err = s.head(ctx, settings.Source); err != nil {
			s.Log.Warn("read a branch head", "repo", settings.Source.Repo, "error", err)
			return CreateService502JSONResponse(gitError(err)), nil
		}
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	now := s.clock()
	var out ServiceCreated
	var d db.Deployment
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		svc, err := q.CreateService(ctx, db.CreateServiceParams{ProjectID: req.Id, Name: name, Settings: raw, CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}})
		if err != nil {
			return err
		}
		if err := events.Record(ctx, q, events.Event{Action: "service.created", ActorID: user.ID, At: now,
			Subject: &events.Subject{Type: "Service", ID: svc.ID}, Details: store.Details{"summary": "Made service " + name}}); err != nil {
			return err
		}
		d, err = deployments.QueueTx(ctx, q, s.Vault, deployments.Request{ServiceID: svc.ID, Kind: deployments.KindManual, SHA: sha, Message: message, ActorID: user.ID}, now)
		out = ServiceCreated{Id: svc.ID, DeploymentId: d.ID}
		return err
	})
	if isUnique(err) {
		return CreateService422JSONResponse{Errors: map[string][]string{"name": {"is taken in this project"}}}, nil
	} else if err != nil {
		return nil, err
	}
	if err := s.deployed(ctx, d); err != nil {
		return nil, err
	}
	return CreateService201JSONResponse(out), nil
}

// deployed is called after a deployment was made. One that is deploying is
// placed on a node, then pages refresh. With no node, it waits: the next
// deployment places it.
func (s *server) deployed(ctx context.Context, d db.Deployment) error {
	defer s.changed()
	if d.Status != deployments.StatusDeploying {
		return nil
	}
	if _, err := placement.Place(ctx, s.Store, d.ServiceID); errors.Is(err, placement.ErrNoNode) {
		s.Log.Warn("place a service", "service", d.ServiceID, "error", err)
	} else if err != nil {
		return err
	}
	return nil
}

func (s *server) GetService(ctx context.Context, req GetServiceRequestObject) (GetServiceResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	svc, err := q.GetService(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return GetService404JSONResponse{Error: msgNoService}, nil
	} else if err != nil {
		return nil, err
	}
	settings, err := apiSettings(svc.Settings)
	if err != nil {
		return nil, err
	}
	out := GetService200JSONResponse{
		Id: svc.ID, Name: svc.Name, Project: NamedRef{Id: svc.ProjectID, Name: svc.ProjectName},
		Settings: settings, AutoDeployPaused: svc.AutoDeployPausedAt.Valid,
	}
	if out.Domains, err = q.ListDomainsOfService(ctx, svc.ID); err != nil {
		return nil, err
	}
	vars, err := q.CountVariables(ctx, svc.ID)
	if err != nil {
		return nil, err
	}
	out.VariablesCount = int(vars)
	if out.Domains == nil {
		out.Domains = []string{}
	}
	if len(out.Domains) > 0 {
		out.Domain = &out.Domains[0]
	}
	if svc.Draft != nil {
		draft, err := apiSettings(svc.Draft)
		if err != nil {
			return nil, err
		}
		out.Draft = &draft
		var old, next service.Settings
		if err := json.Unmarshal(svc.Settings, &old); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(svc.Draft, &next); err != nil {
			return nil, err
		}
		out.PendingChanges = changes(old, next)
	}
	if pending, err := deployments.PendingVariables(ctx, q, svc); err != nil {
		return nil, err
	} else if pending {
		out.PendingChanges++
	}
	active, err := q.ActiveDeployment(ctx, svc.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	} else if err == nil {
		d, err := s.deploymentOut(ctx, active)
		if err != nil {
			return nil, err
		}
		out.Active = &d
	}
	if svc.ServerID.Valid {
		if srv, err := q.GetServer(ctx, svc.ServerID.Int64); err == nil {
			out.Server = &NamedRef{Id: srv.ID, Name: srv.Name}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return out, nil
}

func (s *server) DeleteService(ctx context.Context, req DeleteServiceRequestObject) (DeleteServiceResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	now := s.clock()
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		svc, err := q.GetService(ctx, req.Id)
		if err != nil {
			return err
		}
		if err := q.DeleteService(ctx, svc.ID); err != nil {
			return err
		}
		return events.Record(ctx, q, events.Event{Action: "service.deleted", ActorID: user.ID, At: now,
			Subject: &events.Subject{Type: "Service", ID: svc.ID}, Details: store.Details{"summary": "Deleted service " + svc.Name + " of " + svc.ProjectName}})
	})
	if errors.Is(err, sql.ErrNoRows) {
		return DeleteService404JSONResponse{Error: msgNoService}, nil
	} else if err != nil {
		return nil, err
	}
	s.changed()
	return DeleteService204Response{}, nil
}

// UpdateServiceDraft stages settings. A draft equal to the settings is no
// draft.
func (s *server) UpdateServiceDraft(ctx context.Context, req UpdateServiceDraftRequestObject) (UpdateServiceDraftResponseObject, error) {
	if req.Body == nil {
		return UpdateServiceDraft422JSONResponse{Errors: map[string][]string{"settings": {"is required"}}}, nil
	}
	next, err := serviceSettings(req.Body.Settings)
	if err != nil {
		return nil, err
	}
	if err := next.Validate(); err != nil {
		return UpdateServiceDraft422JSONResponse{Errors: validationErrors("settings", err)}, nil
	}
	now := s.clock()
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		svc, err := q.GetService(ctx, req.Id)
		if err != nil {
			return err
		}
		var old service.Settings
		if err := json.Unmarshal(svc.Settings, &old); err != nil {
			return err
		}
		var raw []byte
		if changes(old, next) > 0 {
			if raw, err = json.Marshal(next); err != nil {
				return err
			}
		}
		return q.SetServiceDraft(ctx, db.SetServiceDraftParams{Draft: raw, UpdatedAt: store.Time{Time: now}, ID: svc.ID})
	})
	if errors.Is(err, sql.ErrNoRows) {
		return UpdateServiceDraft404JSONResponse{Error: msgNoService}, nil
	} else if err != nil {
		return nil, err
	}
	s.changed()
	return UpdateServiceDraft204Response{}, nil
}

func (s *server) DiscardServiceDraft(ctx context.Context, req DiscardServiceDraftRequestObject) (DiscardServiceDraftResponseObject, error) {
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if _, err := q.GetService(ctx, req.Id); err != nil {
			return err
		}
		return q.SetServiceDraft(ctx, db.SetServiceDraftParams{Draft: nil, UpdatedAt: store.Time{Time: s.clock()}, ID: req.Id})
	})
	if errors.Is(err, sql.ErrNoRows) {
		return DiscardServiceDraft404JSONResponse{Error: msgNoService}, nil
	} else if err != nil {
		return nil, err
	}
	s.changed()
	return DiscardServiceDraft204Response{}, nil
}

// limited says whether this caller has deployed too often in the last minute.
func (s *server) limited(ctx context.Context) bool {
	return s.DeployLimit != nil && !s.DeployLimit.Allow(clientIP(requestFrom(ctx)))
}

// knowHead makes sure a repo service has a last head to build: one read from
// GitHub when Meridian has none yet, such as after a failed first read.
func (s *server) knowHead(ctx context.Context, id int64) error {
	svc, err := db.New(s.Store.ReadDB()).GetService(ctx, id)
	if err != nil || svc.LastHead.Valid {
		return err
	}
	var settings service.Settings
	if err := json.Unmarshal(svc.Settings, &settings); err != nil || settings.Source.Kind != service.KindRepo {
		return err
	}
	sha, _, err := s.head(ctx, settings.Source)
	if err != nil {
		return err
	}
	return s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		return db.New(tx).SetServiceHead(ctx, db.SetServiceHeadParams{LastHead: sql.NullString{String: sha, Valid: true}, UpdatedAt: store.Time{Time: s.clock()}, ID: id})
	})
}

// deployError is the message for a deployment that couldn't be made, or ""
// when err isn't one of those.
func deployError(err error) string {
	switch {
	case errors.Is(err, deployments.ErrNothingToApply):
		return "There are no changes to deploy."
	case errors.Is(err, deployments.ErrNoImage):
		return "This deployment has no image to roll back to."
	case errors.Is(err, deployments.ErrNotCancellable):
		return "Only a queued or building deployment can be cancelled."
	case errors.Is(err, deployments.ErrNoVault):
		return "The variables need MERIDIAN_SECRETS_KEY."
	}
	return ""
}

const msgTooMany = "Too many deploys; try again in a minute."

func (s *server) ApplyService(ctx context.Context, req ApplyServiceRequestObject) (ApplyServiceResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	if s.limited(ctx) {
		return ApplyService429JSONResponse{Error: msgTooMany}, nil
	}
	// A build reads the staged branch's head now: the last head may be
	// another branch's, or older than GitHub's.
	var head *deployments.Head
	src, build, err := deployments.BuildSource(ctx, db.New(s.Store.ReadDB()), req.Id)
	if errors.Is(err, deployments.ErrNotFound) {
		return ApplyService404JSONResponse{Error: msgNoService}, nil
	} else if msg := deployError(err); msg != "" {
		return ApplyService409JSONResponse{Error: msg}, nil
	} else if err != nil {
		return nil, err
	}
	if build {
		sha, message, err := s.head(ctx, src)
		if err != nil {
			s.Log.Warn("read a branch head", "service", req.Id, "error", err)
			return ApplyService409JSONResponse(gitError(err)), nil
		}
		head = &deployments.Head{SHA: sha, Message: message}
	}
	d, err := deployments.Apply(ctx, s.Store, s.Vault, req.Id, user.ID, head, s.clock())
	if errors.Is(err, deployments.ErrNotFound) {
		return ApplyService404JSONResponse{Error: msgNoService}, nil
	} else if msg := deployError(err); msg != "" {
		return ApplyService409JSONResponse{Error: msg}, nil
	} else if err != nil {
		return nil, err
	}
	if err := s.deployed(ctx, d); err != nil {
		return nil, err
	}
	return ApplyService201JSONResponse(deploymentJSON(d, displayName(user.Name, user.EmailAddress))), nil
}

func displayName(name, email string) *string {
	if strings.TrimSpace(name) != "" {
		return &name
	}
	return &email
}

func (s *server) RedeployService(ctx context.Context, req RedeployServiceRequestObject) (RedeployServiceResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	if s.limited(ctx) {
		return RedeployService429JSONResponse{Error: msgTooMany}, nil
	}
	if err := s.knowHead(ctx, req.Id); err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.Log.Warn("read a branch head", "service", req.Id, "error", err)
	}
	d, err := deployments.Redeploy(ctx, s.Store, s.Vault, req.Id, user.ID, s.clock())
	if errors.Is(err, deployments.ErrNotFound) {
		return RedeployService404JSONResponse{Error: msgNoService}, nil
	} else if msg := deployError(err); msg != "" {
		return RedeployService409JSONResponse{Error: msg}, nil
	} else if err != nil {
		return nil, err
	}
	if err := s.deployed(ctx, d); err != nil {
		return nil, err
	}
	return RedeployService201JSONResponse(deploymentJSON(d, displayName(user.Name, user.EmailAddress))), nil
}

func (s *server) RollbackDeployment(ctx context.Context, req RollbackDeploymentRequestObject) (RollbackDeploymentResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	if s.limited(ctx) {
		return RollbackDeployment429JSONResponse{Error: msgTooMany}, nil
	}
	d, err := deployments.Rollback(ctx, s.Store, s.Vault, req.Id, user.ID, s.clock())
	if errors.Is(err, deployments.ErrNotFound) {
		return RollbackDeployment404JSONResponse{Error: msgNoDeployment}, nil
	} else if msg := deployError(err); msg != "" {
		return RollbackDeployment409JSONResponse{Error: msg}, nil
	} else if err != nil {
		return nil, err
	}
	if err := s.deployed(ctx, d); err != nil {
		return nil, err
	}
	return RollbackDeployment201JSONResponse(deploymentJSON(d, displayName(user.Name, user.EmailAddress))), nil
}

func (s *server) CancelDeployment(ctx context.Context, req CancelDeploymentRequestObject) (CancelDeploymentResponseObject, error) {
	d, err := deployments.Cancel(ctx, s.Store, req.Id, s.clock())
	if errors.Is(err, deployments.ErrNotFound) {
		return CancelDeployment404JSONResponse{Error: msgNoDeployment}, nil
	} else if msg := deployError(err); msg != "" {
		return CancelDeployment409JSONResponse{Error: msg}, nil
	} else if err != nil {
		return nil, err
	}
	s.changed()
	out, err := s.deploymentOut(ctx, d)
	if err != nil {
		return nil, err
	}
	return CancelDeployment200JSONResponse(out), nil
}

func (s *server) GetBuildLog(ctx context.Context, req GetBuildLogRequestObject) (GetBuildLogResponseObject, error) {
	d, err := db.New(s.Store.ReadDB()).GetDeployment(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return GetBuildLog404JSONResponse{Error: msgNoDeployment}, nil
	} else if err != nil {
		return nil, err
	}
	out, err := s.deploymentOut(ctx, d)
	if err != nil {
		return nil, err
	}
	return GetBuildLog200JSONResponse{Log: d.BuildLog, Status: d.Status, Deployment: out, Truncated: d.BuildLogCut}, nil
}

func (s *server) ListServiceDeployments(ctx context.Context, req ListServiceDeploymentsRequestObject) (ListServiceDeploymentsResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	if _, err := q.GetService(ctx, req.Id); errors.Is(err, sql.ErrNoRows) {
		return ListServiceDeployments404JSONResponse{Error: msgNoService}, nil
	} else if err != nil {
		return nil, err
	}
	rows, err := q.ListDeploymentsOfService(ctx, db.ListDeploymentsOfServiceParams{ServiceID: req.Id, Limit: 50})
	if err != nil {
		return nil, err
	}
	out := ListServiceDeployments200JSONResponse{Deployments: make([]Deployment, 0, len(rows))}
	for _, r := range rows {
		var actor *string
		if r.ActorEmail.Valid {
			actor = displayName(r.ActorName.String, r.ActorEmail.String)
		}
		out.Deployments = append(out.Deployments, deploymentJSON(db.Deployment{
			ID: r.ID, ServiceID: r.ServiceID, Kind: r.Kind, CommitSha: r.CommitSha, CommitMessage: r.CommitMessage,
			Image: r.Image, Status: r.Status, Error: r.Error, CreatedAt: r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
		}, actor))
	}
	return out, nil
}

func (s *server) GetServiceVariables(ctx context.Context, req GetServiceVariablesRequestObject) (GetServiceVariablesResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	if _, err := q.GetService(ctx, req.Id); errors.Is(err, sql.ErrNoRows) {
		return GetServiceVariables404JSONResponse{Error: msgNoService}, nil
	} else if err != nil {
		return nil, err
	}
	vars, err := deployments.Variables(ctx, q, s.Vault, req.Id)
	if errors.Is(err, deployments.ErrNoVault) {
		return GetServiceVariables409JSONResponse{Error: "The variables need MERIDIAN_SECRETS_KEY."}, nil
	} else if err != nil {
		return nil, err
	}
	return GetServiceVariables200JSONResponse{Vars: vars}, nil
}

// PutServiceVariables replaces a service's variables. They deploy with the
// next apply. The event names the variables, never their values.
func (s *server) PutServiceVariables(ctx context.Context, req PutServiceVariablesRequestObject) (PutServiceVariablesResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	vars := map[string]string{}
	if req.Body != nil && req.Body.Vars != nil {
		vars = req.Body.Vars
	}
	var bad []string
	for name := range vars {
		if !service.ValidVariableName(name) {
			bad = append(bad, name+" isn't a variable name: use letters, digits and _, not starting with a digit")
		}
	}
	if len(vars) > 0 && s.Vault == nil {
		bad = append(bad, "Variables need MERIDIAN_SECRETS_KEY")
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		return PutServiceVariables422JSONResponse{Errors: map[string][]string{"vars": bad}}, nil
	}
	now := s.clock()
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		svc, err := q.GetService(ctx, req.Id)
		if err != nil {
			return err
		}
		old, err := deployments.Variables(ctx, q, s.Vault, svc.ID)
		if err != nil {
			return err
		}
		var changed []string
		for name, value := range vars {
			if was, ok := old[name]; !ok || was != value {
				changed = append(changed, name)
			}
		}
		for name := range old {
			if _, ok := vars[name]; !ok {
				changed = append(changed, name)
			}
		}
		if len(changed) == 0 {
			return nil
		}
		slices.Sort(changed)
		if err := deployments.SetVariables(ctx, q, s.Vault, svc.ID, vars, now); err != nil {
			return err
		}
		ts := store.Time{Time: now}
		if err := q.TouchServiceVariables(ctx, db.TouchServiceVariablesParams{VariablesChangedAt: store.NullTime{Time: ts, Valid: true}, UpdatedAt: ts, ID: svc.ID}); err != nil {
			return err
		}
		return events.Record(ctx, q, events.Event{Action: "variables.changed", ActorID: user.ID, At: now,
			Subject: &events.Subject{Type: "Service", ID: svc.ID},
			Details: store.Details{"summary": "Changed " + strings.Join(changed, ", ") + " of " + svc.Name, "names": changed}})
	})
	if errors.Is(err, sql.ErrNoRows) {
		return PutServiceVariables404JSONResponse{Error: msgNoService}, nil
	} else if err != nil {
		return nil, err
	}
	s.changed()
	return PutServiceVariables204Response{}, nil
}

// SetServiceAutoDeploy pauses or resumes deploying on push. Resuming a
// paused repo service also builds its branch's head, if that isn't what
// runs, so the pushes made while paused deploy.
func (s *server) SetServiceAutoDeploy(ctx context.Context, req SetServiceAutoDeployRequestObject) (SetServiceAutoDeployResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	paused := req.Body != nil && req.Body.Paused
	svc, err := db.New(s.Store.ReadDB()).GetService(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return SetServiceAutoDeploy404JSONResponse{Error: msgNoService}, nil
	} else if err != nil {
		return nil, err
	}
	var settings service.Settings
	if err := json.Unmarshal(svc.Settings, &settings); err != nil {
		return nil, err
	}
	var head *deployments.Head
	if !paused && svc.AutoDeployPausedAt.Valid && settings.AutoDeploy && settings.Source.Kind == service.KindRepo {
		head = &deployments.Head{SHA: svc.LastHead.String}
		if sha, message, err := s.head(ctx, settings.Source); err != nil {
			s.Log.Warn("read a branch head", "service", svc.ID, "error", err)
		} else {
			head = &deployments.Head{SHA: sha, Message: message}
		}
	}
	now := s.clock()
	ts := store.Time{Time: now}
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if _, err := q.GetService(ctx, req.Id); err != nil {
			return err
		}
		if paused {
			return q.PauseAutoDeploy(ctx, db.PauseAutoDeployParams{AutoDeployPausedAt: store.NullTime{Time: ts, Valid: true}, UpdatedAt: ts, ID: req.Id})
		}
		return q.ResumeAutoDeploy(ctx, db.ResumeAutoDeployParams{UpdatedAt: ts, ID: req.Id})
	})
	if errors.Is(err, sql.ErrNoRows) {
		return SetServiceAutoDeploy404JSONResponse{Error: msgNoService}, nil
	} else if err != nil {
		return nil, err
	}
	if head != nil && head.SHA != "" {
		if err := s.catchUp(ctx, req.Id, *head, user.ID, now); err != nil {
			return nil, err
		}
	}
	s.changed()
	return SetServiceAutoDeploy204Response{}, nil
}

// catchUp queues a build of head, unless it's what the service runs. A
// service that can't deploy, such as one whose variables need
// MERIDIAN_SECRETS_KEY, stays as it is.
func (s *server) catchUp(ctx context.Context, id int64, head deployments.Head, actorID int64, now time.Time) error {
	active, err := db.New(s.Store.ReadDB()).ActiveDeployment(ctx, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if active.CommitSha == head.SHA {
		return nil
	}
	_, err = deployments.Queue(ctx, s.Store, s.Vault, deployments.Request{ServiceID: id, Kind: deployments.KindManual, SHA: head.SHA, Message: head.Message, ActorID: actorID}, now)
	if errors.Is(err, deployments.ErrNoVault) || errors.Is(err, deployments.ErrNotFound) {
		s.Log.Warn("deploy on turning auto-deploy back on", "service", id, "error", err)
		return nil
	}
	return err
}
