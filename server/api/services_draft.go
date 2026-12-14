package api

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

// handleServiceDraftUpdate stages settings; nothing deploys until they are applied.
func (s *AppState) handleServiceDraftUpdate(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.DraftInput](r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	next := trimSettings(input.Settings)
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
	// The volume changes only from its own page.
	next.Volume = svc.Settings.Volume
	if err := next.Validate(); err != nil {
		return err
	}
	// A volume lives on one node: a service on more must drop to one first.
	on := len(svc.DraftNodes)
	if svc.DraftNodes == nil {
		named, err := placement.Named(ctx, tx, id)
		if err != nil {
			return err
		}
		on = len(named)
	}
	if next.HasVolume() && on > 1 {
		return form.Invalid("volume", msgVolumeOneNode)
	}
	// A draft equal to the settings is no draft.
	var draft *service.Settings
	if countChanges(svc.Settings, next) > 0 {
		draft = &next
	}
	if err := setDraft(ctx, tx, svc.ID, draft); err != nil {
		return err
	}
	target, err := audit.Service(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, me.User.Actor(), "service.update", target, map[string]any{"name": svc.Name}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed(s.World.ServiceTopics(svc.ID))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleServiceDraftDiscard drops the staged settings and nodes.
func (s *AppState) handleServiceDraftDiscard(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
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
	if err := setDraft(ctx, tx, svc.ID, nil); err != nil {
		return err
	}
	if err := setDraftNodes(ctx, tx, svc.ID, nil); err != nil {
		return err
	}
	target, err := audit.Service(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, me.User.Actor(), "service.draft_discard", target, map[string]any{"name": svc.Name}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed(s.World.ServiceTopics(svc.ID))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// setDraft stages the settings; nil drops the draft.
func setDraft(ctx context.Context, db store.DB, id uuid.UUID, draft *service.Settings) error {
	_, err := db.Exec(ctx, "UPDATE services SET draft = $1, updated_at = $2 WHERE id = $3",
		draft, store.Now(), id)
	return err
}
