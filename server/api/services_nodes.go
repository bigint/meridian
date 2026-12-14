package api

import (
	"bytes"
	"context"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

const msgVolumeOneNode = "A service with a volume runs on one node: its data lives there."

// handleServiceNodesPut stages the nodes a service runs on; nothing moves until they are applied.
func (s *AppState) handleServiceNodesPut(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.ServiceNodesInput](r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	ids := slices.Clone(input.NodeIDs)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return form.Invalid("node_ids", "Pick at least one node.")
	}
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
	withVolume := svc.Settings.HasVolume() || (svc.Draft != nil && svc.Draft.HasVolume())
	if withVolume && len(ids) > 1 {
		return form.Invalid("node_ids", msgVolumeOneNode)
	}
	// Every one picked is a live node, as servers.LiveNodes reads them.
	var allLive bool
	err = tx.QueryRow(ctx,
		`SELECT COUNT(*) = cardinality($1::uuid[]) FROM servers
           WHERE id = ANY($1) AND deleted_at IS NULL AND node_index IS NOT NULL`,
		ids).Scan(&allLive)
	if err != nil {
		return err
	}
	if !allLive {
		return form.Invalid("node_ids", "Pick nodes that are still there.")
	}
	// Nodes the same as it is set to are no change.
	named, err := placement.Named(ctx, tx, id)
	if err != nil {
		return err
	}
	var staged []uuid.UUID
	if !slices.Equal(named, ids) {
		staged = ids
	}
	if err := setDraftNodes(ctx, tx, id, staged); err != nil {
		return err
	}
	target, err := audit.Service(ctx, tx, id)
	if err != nil {
		return err
	}
	var nodes any
	if staged != nil {
		nodes = staged
	}
	details := map[string]any{"name": svc.Name, "nodes": nodes}
	if err := audit.Record(ctx, tx, me.User.Actor(), "service.nodes", target, details); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed(s.World.ServiceTopics(id))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// setDraftNodes stages the nodes; nil drops them.
func setDraftNodes(ctx context.Context, db store.DB, service uuid.UUID, nodes []uuid.UUID) error {
	_, err := db.Exec(ctx, "UPDATE services SET draft_nodes = $1, updated_at = $2 WHERE id = $3",
		nodes, store.Now(), service)
	return err
}
