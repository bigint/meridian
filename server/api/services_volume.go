package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

// volumeChanged answers a volume change: 201 with the deployment it made, else 204.
func (s *AppState) volumeChanged(ctx context.Context, w http.ResponseWriter, id uuid.UUID, d *deploy.Deployment) error {
	if d == nil {
		s.Live.Changed(s.World.ServiceTopics(id))
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	s.deployed(ctx, *d)
	return httpapi.WriteJSON(w, http.StatusCreated, model.Created{ID: d.ID})
}

// handleServiceVolumePut attaches a volume, or mounts it at a new path; deploys it alone, or saves
// it for the next deploy.
func (s *AppState) handleServiceVolumePut(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.VolumeInput](r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	path := strings.TrimSpace(input.Path)
	if err := service.CheckVolumePath(path); err != nil {
		return form.Invalid("path", err.Error())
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
	// A new path keeps the data; a new volume starts empty.
	volume := service.Volume{Path: path}
	if svc.Settings.Volume != nil {
		volume.ID = svc.Settings.Volume.ID
	} else if err := tx.QueryRow(ctx, "SELECT uuidv7()").Scan(&volume.ID); err != nil {
		return err
	}
	// Nodes staged for the next deploy count: it runs there next.
	on := svc.DraftNodes
	if on == nil {
		on, err = placement.Named(ctx, tx, id)
		if err != nil {
			return err
		}
	}
	var node *uuid.UUID
	switch {
	case len(on) < 2:
	case input.NodeID == nil:
		return form.Invalid("node_id", "Pick the node that keeps the volume.")
	case !slices.Contains(on, *input.NodeID):
		return form.Invalid("node_id", "Pick one of the nodes it runs on.")
	default:
		node = input.NodeID
	}
	d, err := deploy.ChangeVolume(ctx, tx, svc, &volume, node, me.User.ID, store.Now())
	if err != nil {
		return deployError(err, "service")
	}
	target, err := audit.Service(ctx, tx, id)
	if err != nil {
		return err
	}
	details := map[string]any{"name": svc.Name, "path": volume.Path}
	if err := audit.Record(ctx, tx, me.User.Actor(), "service.volume_set", target, details); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return s.volumeChanged(ctx, w, id, d)
}

// handleServiceVolumeDelete removes the volume; its data is deleted once nothing mounts it.
func (s *AppState) handleServiceVolumeDelete(w http.ResponseWriter, r *http.Request) error {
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
	if svc.Settings.Volume == nil {
		return form.Invalid("volume", "It has no volume.")
	}
	volume := svc.Settings.Volume.ID
	now := store.Now()
	d, err := deploy.ChangeVolume(ctx, tx, svc, nil, nil, me.User.ID, now)
	if err != nil {
		return deployError(err, "service")
	}
	if err := service.RememberDropped(ctx, tx, volume, svc.ID, now); err != nil {
		return err
	}
	target, err := audit.Service(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, me.User.Actor(), "service.volume_delete", target, map[string]any{"name": svc.Name}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return s.volumeChanged(ctx, w, id, d)
}

// volumeMeasured is a volume as its node last measured it: bytes, and when.
type volumeMeasured struct {
	Bytes int64
	At    time.Time
}

// loadMeasured is each service's volume as its node last measured it.
func loadMeasured(ctx context.Context, db store.DB, services []uuid.UUID) (map[uuid.UUID]volumeMeasured, error) {
	keys := make(map[string]uuid.UUID, len(services))
	names := make([]string, 0, len(services))
	for _, id := range services {
		key := service.Key(id)
		if _, seen := keys[key]; !seen {
			names = append(names, key)
		}
		keys[key] = id
	}
	rows, err := db.Query(ctx,
		`SELECT DISTINCT ON (unit_key) unit_key, volume_bytes, volume_measured_at
           FROM unit_reports
           WHERE unit_key = ANY($1) AND volume_bytes IS NOT NULL
           ORDER BY unit_key, volume_measured_at DESC`,
		names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	measured := map[uuid.UUID]volumeMeasured{}
	for rows.Next() {
		var key string
		var m volumeMeasured
		if err := rows.Scan(&key, &m.Bytes, &m.At); err != nil {
			return nil, err
		}
		if id, ok := keys[key]; ok {
			measured[id] = m
		}
	}
	return measured, rows.Err()
}
