package api

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/service"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const msgBadName = "use lower case letters, digits and dashes, starting with a letter, at most 31"

// isUnique says whether err is a unique index refusing a duplicate.
func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func projectJSON(p db.Project, services int64) Project {
	return Project{Id: p.ID, Name: p.Name, ServicesCount: int(services), CreatedAt: p.CreatedAt.Time.UTC()}
}

func (s *server) ListProjects(ctx context.Context, _ ListProjectsRequestObject) (ListProjectsResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	projects, err := q.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := q.ListProjectServiceCounts(ctx)
	if err != nil {
		return nil, err
	}
	n := map[int64]int64{}
	for _, c := range counts {
		n[c.ProjectID] = c.Services
	}
	out := ListProjects200JSONResponse{Projects: make([]Project, 0, len(projects))}
	for _, p := range projects {
		out.Projects = append(out.Projects, projectJSON(p, n[p.ID]))
	}
	return out, nil
}

func projectName(in *ProjectInput) (string, map[string][]string) {
	name := ""
	if in != nil && in.Name != nil {
		name = strings.TrimSpace(*in.Name)
	}
	if !service.ValidName(name) {
		return "", map[string][]string{"name": {msgBadName}}
	}
	return name, nil
}

func (s *server) CreateProject(ctx context.Context, req CreateProjectRequestObject) (CreateProjectResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	name, invalid := projectName(req.Body)
	if invalid != nil {
		return CreateProject422JSONResponse{Errors: invalid}, nil
	}
	now := s.clock()
	var p db.Project
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		var err error
		if p, err = q.CreateProject(ctx, db.CreateProjectParams{Name: name, CreatedAt: store.Time{Time: now}, UpdatedAt: store.Time{Time: now}}); err != nil {
			return err
		}
		return events.Record(ctx, q, events.Event{Action: "project.created", ActorID: user.ID, At: now,
			Subject: &events.Subject{Type: "Project", ID: p.ID}, Details: store.Details{"summary": "Made project " + name}})
	})
	if isUnique(err) {
		return CreateProject422JSONResponse{Errors: map[string][]string{"name": {"is taken"}}}, nil
	} else if err != nil {
		return nil, err
	}
	s.changed()
	return CreateProject201JSONResponse(projectJSON(p, 0)), nil
}

func (s *server) GetProject(ctx context.Context, req GetProjectRequestObject) (GetProjectResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	p, err := q.GetProject(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return GetProject404JSONResponse{Error: "No such project."}, nil
	} else if err != nil {
		return nil, err
	}
	services, err := q.ListServicesOfProject(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	newest, err := q.ListNewestDeployments(ctx)
	if err != nil {
		return nil, err
	}
	status := map[int64]string{}
	for _, d := range newest {
		status[d.ServiceID] = d.Status
	}
	out := GetProject200JSONResponse{Id: p.ID, Name: p.Name, CreatedAt: p.CreatedAt.Time.UTC(), Services: make([]ServiceSummary, 0, len(services))}
	for _, svc := range services {
		settings, err := apiSettings(svc.Settings)
		if err != nil {
			return nil, err
		}
		sum := ServiceSummary{Id: svc.ID, Name: svc.Name, Source: settings.Source, Domain: nullString(svc.Domain)}
		if st, ok := status[svc.ID]; ok {
			sum.Status = &st
		}
		out.Services = append(out.Services, sum)
	}
	return out, nil
}

func (s *server) UpdateProject(ctx context.Context, req UpdateProjectRequestObject) (UpdateProjectResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	name, invalid := projectName(req.Body)
	if invalid != nil {
		return UpdateProject422JSONResponse{Errors: invalid}, nil
	}
	now := s.clock()
	var p db.Project
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		old, err := q.GetProject(ctx, req.Id)
		if err != nil {
			return err
		}
		if err := q.RenameProject(ctx, db.RenameProjectParams{Name: name, UpdatedAt: store.Time{Time: now}, ID: old.ID}); err != nil {
			return err
		}
		p = old
		p.Name = name
		return events.Record(ctx, q, events.Event{Action: "project.renamed", ActorID: user.ID, At: now,
			Subject: &events.Subject{Type: "Project", ID: p.ID}, Details: store.Details{"summary": "Renamed project " + old.Name + " to " + name}})
	})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return UpdateProject404JSONResponse{Error: "No such project."}, nil
	case isUnique(err):
		return UpdateProject422JSONResponse{Errors: map[string][]string{"name": {"is taken"}}}, nil
	case err != nil:
		return nil, err
	}
	services, err := db.New(s.Store.ReadDB()).ListServicesOfProject(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	s.changed()
	return UpdateProject200JSONResponse(projectJSON(p, int64(len(services)))), nil
}

// DeleteProject deletes a project with its services, their variables and
// deployments. Nodes remove the services' units at their next poll, since
// nothing places them there any more.
func (s *server) DeleteProject(ctx context.Context, req DeleteProjectRequestObject) (DeleteProjectResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	now := s.clock()
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		p, err := q.GetProject(ctx, req.Id)
		if err != nil {
			return err
		}
		if err := q.DeleteProject(ctx, p.ID); err != nil {
			return err
		}
		return events.Record(ctx, q, events.Event{Action: "project.deleted", ActorID: user.ID, At: now,
			Subject: &events.Subject{Type: "Project", ID: p.ID}, Details: store.Details{"summary": "Deleted project " + p.Name}})
	})
	if errors.Is(err, sql.ErrNoRows) {
		return DeleteProject404JSONResponse{Error: "No such project."}, nil
	} else if err != nil {
		return nil, err
	}
	s.changed()
	return DeleteProject204Response{}, nil
}
