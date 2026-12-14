package api

import (
	"fmt"
	"net/http"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

// handleServiceProjectPut moves a service to another project. Its nodes put its containers on that
// project's network and answer its private name only there: the project is part of each unit.
func (s *AppState) handleServiceProjectPut(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.ServiceProjectInput](r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	to := input.ProjectID
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	svc, err := service.Get(ctx, tx, id)
	if err != nil {
		return err
	}
	if svc == nil {
		return httpapi.ErrNotFound("service")
	}
	if svc.ProjectID == to {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	// A build pushes to a path named by the project it was claimed in, and lands at the one the
	// service is in when it ends. Builders claim under the same write lock, so none starts now.
	var building bool
	err = tx.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM deployments WHERE service_id = $1 AND status = 'building')",
		id).Scan(&building)
	if err != nil {
		return err
	}
	if building {
		return httpapi.ErrMessage(http.StatusConflict, "A build is running: move the service once it ends.")
	}
	_, err = tx.Exec(ctx, "UPDATE services SET project_id = $1, updated_at = $2 WHERE id = $3",
		to, store.Now(), id)
	switch {
	case err == nil:
	case isUnique(err):
		return form.Invalid("project_id",
			fmt.Sprintf("That project has a service named %s already.", svc.Name))
	case isForeignKey(err):
		return httpapi.ErrNotFound("project")
	default:
		return err
	}
	// Its card would land where it sat in the old project; the new one's page lays it out.
	if _, err := tx.Exec(ctx, "DELETE FROM service_positions WHERE service_id = $1", id); err != nil {
		return err
	}
	target, err := audit.Service(ctx, tx, id)
	if err != nil {
		return err
	}
	details := map[string]any{"name": svc.Name, "from": svc.ProjectID, "to": to}
	if err := audit.Record(ctx, tx, me.User.Actor(), "service.project_move", target, details); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	// The world still files it under the old project until the change feed reaches it.
	topics := s.World.ServiceTopics(id)
	topics = append(topics, hub.TopicProject(svc.ProjectID), hub.TopicProject(to))
	s.Live.Changed(topics)
	w.WriteHeader(http.StatusNoContent)
	return nil
}
