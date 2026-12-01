package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/bigint/meridian/server/internal/actions"
	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store/db"
)

// actionAnswer is how an action ended, as one of the generated responses'
// shapes: a notice, or an error with its status.
type actionAnswer struct {
	status  int
	message string
}

// refusal turns an action's error into what the person sees, the way the
// Rails AppScoped concern did: a refusal says why, a moved version file asks
// for a fresh look (and re-reads it), and GitHub's own errors say GitHub
// refused. Anything else is a 500.
func (s *server) refusal(projectID int64, err error) (actionAnswer, error) {
	var refused *actions.Refused
	var gh *githost.Error
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return actionAnswer{404, "Not found."}, nil
	case errors.As(err, &refused):
		return actionAnswer{422, refused.Message}, nil
	case errors.Is(err, actions.ErrMoved):
		if projectID != 0 && s.Syncs != nil {
			s.Syncs.SyncLater(projectID, false)
		}
		return actionAnswer{409, "The version file changed in Git since this page loaded. Meridian is re-reading it; check the new state and try again."}, nil
	case errors.As(err, &gh):
		if errors.Is(err, githost.ErrRateLimited) {
			return actionAnswer{502, gh.Message}, nil
		}
		msg := gh.Message
		if r := []rune(msg); len(r) > 200 {
			msg = string(r[:197]) + "..."
		}
		return actionAnswer{502, "GitHub refused: " + msg}, nil
	}
	return actionAnswer{}, err
}

func (s *server) actor(ctx context.Context) (auth.User, error) {
	u, ok := UserFrom(ctx)
	if !ok {
		return auth.User{}, errors.New("action: no user in the context")
	}
	return u, nil
}

func (s *server) allowed(ctx context.Context, l *auth.Limiter) bool {
	return l == nil || l.Allow(clientIP(requestFrom(ctx)))
}

func (s *server) projectOfApp(ctx context.Context, appID int64) int64 {
	a, err := db.New(s.Store.ReadDB()).GetApp(ctx, appID)
	if err != nil {
		return 0
	}
	return a.ProjectID
}

const tooMany = "Too many requests. Try again in a minute."

func (s *server) DeployApp(ctx context.Context, req DeployAppRequestObject) (DeployAppResponseObject, error) {
	u, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	if !s.allowed(ctx, s.DeployLimit) {
		return DeployApp429JSONResponse{Error: tooMany}, nil
	}
	_, err = s.Actions.Deploy(ctx, req.Id, orZero(req.Body).Version, u)
	if err == nil {
		s.changed()
		return DeployApp201JSONResponse{Notice: "Committed. CI will deploy it."}, nil
	}
	a, err := s.refusal(s.projectOfApp(ctx, req.Id), err)
	if err != nil {
		return nil, err
	}
	return deployAnswer(a), nil
}

func deployAnswer(a actionAnswer) DeployAppResponseObject {
	e := Error{Error: a.message}
	switch a.status {
	case 404:
		return DeployApp404JSONResponse(e)
	case 409:
		return DeployApp409JSONResponse(e)
	case 422:
		return DeployApp422JSONResponse(e)
	}
	return DeployApp502JSONResponse(e)
}

func (s *server) RollBackApp(ctx context.Context, req RollBackAppRequestObject) (RollBackAppResponseObject, error) {
	u, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	if !s.allowed(ctx, s.DeployLimit) {
		return RollBackApp429JSONResponse{Error: tooMany}, nil
	}
	version, err := s.Actions.RollBack(ctx, req.Id, orZero(req.Body).ReleaseId, u)
	if err == nil {
		s.changed()
		return RollBackApp201JSONResponse{Notice: fmt.Sprintf("Committed a revert to %s. CI will deploy it.", version)}, nil
	}
	a, err := s.refusal(s.projectOfApp(ctx, req.Id), err)
	if err != nil {
		return nil, err
	}
	e := Error{Error: a.message}
	switch a.status {
	case 404:
		return RollBackApp404JSONResponse(e), nil
	case 409:
		return RollBackApp409JSONResponse(e), nil
	case 422:
		return RollBackApp422JSONResponse(e), nil
	}
	return RollBackApp502JSONResponse(e), nil
}

func (s *server) RedeployApp(ctx context.Context, req RedeployAppRequestObject) (RedeployAppResponseObject, error) {
	u, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	if !s.allowed(ctx, s.RedeployLimit) {
		return RedeployApp429JSONResponse{Error: tooMany}, nil
	}
	version, err := s.Actions.Redeploy(ctx, req.Id, u)
	if err == nil {
		s.changed()
		return RedeployApp201JSONResponse{Notice: fmt.Sprintf("Asked CI to deploy %s again.", version)}, nil
	}
	a, err := s.refusal(s.projectOfApp(ctx, req.Id), err)
	if err != nil {
		return nil, err
	}
	e := Error{Error: a.message}
	switch a.status {
	case 404:
		return RedeployApp404JSONResponse(e), nil
	case 409:
		return RedeployApp409JSONResponse(e), nil
	case 422:
		return RedeployApp422JSONResponse(e), nil
	}
	return RedeployApp502JSONResponse(e), nil
}

func (s *server) ProposeWorkflow(ctx context.Context, req ProposeWorkflowRequestObject) (ProposeWorkflowResponseObject, error) {
	u, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	project, err := db.New(s.Store.ReadDB()).GetProject(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return ProposeWorkflow404JSONResponse{Error: "Not found."}, nil
	} else if err != nil {
		return nil, err
	}
	p, err := s.Actions.ProposeWorkflow(ctx, project, u)
	if err == nil {
		if p.Direct {
			return ProposeWorkflow201JSONResponse{Notice: "Committed the workflow."}, nil
		}
		return ProposeWorkflow201JSONResponse{Notice: "Opened a pull request: " + p.URL}, nil
	}
	a, err := s.refusal(0, err)
	if err != nil {
		return nil, err
	}
	e := Error{Error: a.message}
	switch a.status {
	case 422:
		return ProposeWorkflow422JSONResponse(e), nil
	case 409:
		return ProposeWorkflow409JSONResponse(e), nil
	}
	return ProposeWorkflow502JSONResponse(e), nil
}

// deployState is Deploy#state_label and the tone the page gives it.
func deployState(d db.ListDeploysByAppRow, unclaimed bool) (string, string) {
	tone := "info"
	label := humanize(d.Status)
	switch {
	case d.Status == "completed":
		label = humanize(d.Conclusion.String)
		if label == "" {
			label = "Finished"
		}
		tone = "bad"
		if d.Conclusion.String == "success" {
			tone = "ok"
		}
	case unclaimed:
		label, tone = "Not started by CI", "warn"
	}
	return label, tone
}

// humanize is Rails' String#humanize for the words a run's status takes:
// "in_progress" reads "In progress".
func humanize(s string) string {
	s = strings.ReplaceAll(s, "_", " ")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// changed tells other open pages that something they show moved.
func (s *server) changed() {
	if s.Live != nil {
		s.Live.Changed()
	}
}
