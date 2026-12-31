package api

import (
	"maps"
	"net/http"
	"slices"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

// handleServiceVariablesGet answers the service's variables, with their values.
func (s *AppState) handleServiceVariablesGet(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	db := s.Store.Read()
	svc, err := service.Get(ctx, db, id)
	if err != nil {
		return err
	}
	if svc == nil {
		return httpapi.ErrNotFound("service")
	}
	vars, version, err := deploy.VersionedVariables(ctx, db, s.Vault, id)
	if err != nil {
		return err
	}
	// A Viewer sees the names, not the values.
	if me.User.Role == auth.RoleViewer {
		for name := range vars {
			vars[name] = ""
		}
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.Variables{Vars: model.StringMap(vars), Version: version})
}

// handleServiceVariablesPut replaces the service's variables, unless they changed since the
// sender read them; they deploy with the next apply.
func (s *AppState) handleServiceVariablesPut(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.Variables](r)
	if err != nil {
		return err
	}
	// The variables replace every one the service has: a body without them is a mistake, not
	// a wish to delete them all, which is `"vars": {}`.
	if input.Vars == nil {
		return httpapi.ErrUnreadable
	}
	vars := map[string]string(input.Vars)
	invalid := form.FieldErrors{}
	for name := range vars {
		if !service.ValidVariableName(name) {
			invalid.Add("vars."+name,
				"isn't a variable name: use letters, digits and _, not starting with a digit")
		}
	}
	if err := invalid.Err(); err != nil {
		return err
	}

	ctx := r.Context()
	now := store.Now()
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
	old, version, err := deploy.VersionedVariables(ctx, tx, s.Vault, svc.ID)
	if err != nil {
		return err
	}
	if maps.Equal(vars, old) {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	if input.Version != version {
		return httpapi.ErrMessage(http.StatusConflict,
			"The variables changed since you opened them. Reload the page to see them, then make your change again.")
	}
	if err := deploy.SetVariables(ctx, tx, s.Vault, svc.ID, vars, now); err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		"UPDATE services SET variables_changed_at = $1, updated_at = $2 WHERE id = $3",
		now, now, svc.ID)
	if err != nil {
		return err
	}
	// Names only: a value is a secret.
	added, changed, removed := []string{}, []string{}, []string{}
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		was, ok := old[name]
		if !ok {
			added = append(added, name)
		} else if was != vars[name] {
			changed = append(changed, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(old)) {
		if _, ok := vars[name]; !ok {
			removed = append(removed, name)
		}
	}
	target, err := audit.Service(ctx, tx, id)
	if err != nil {
		return err
	}
	details := map[string]any{"name": svc.Name, "added": added, "changed": changed, "removed": removed}
	if err := audit.Record(ctx, tx, me.User.Actor(), "variables.update", target, details); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed(s.World.ServiceTopics(svc.ID))
	w.WriteHeader(http.StatusNoContent)
	return nil
}
