package api

import (
	"net/http"
	"strings"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

// readCredentials is the registry sign-in a form gives. Credentials sign in only to an image on
// their registry, apply at once, and are never answered.
func readCredentials(input model.RegistryCredentials) (proto.RegistryAuth, error) {
	creds := proto.RegistryAuth{
		Username: strings.TrimSpace(input.Username),
		Password: input.Password,
	}
	bad := form.FieldErrors{}
	if strings.TrimSpace(creds.Username) == "" {
		bad.Add("username", "is required")
	}
	if strings.TrimSpace(creds.Password) == "" {
		bad.Add("password", "is required")
	}
	if err := bad.Err(); err != nil {
		return proto.RegistryAuth{}, err
	}
	return creds, nil
}

// handleServiceRegistryPut keeps the credentials the service's image registry takes; they apply
// at once.
func (s *AppState) handleServiceRegistryPut(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.RegistryCredentials](r)
	if err != nil {
		return err
	}
	registryAuth, err := readCredentials(input)
	if err != nil {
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
	// One staged is the one about to run, and the one the credentials are given for.
	source := svc.Settings.Source
	if svc.Draft != nil {
		source = svc.Draft.Source
	}
	image, ok := source.ImageRef()
	if !ok {
		return httpapi.ErrMessage(http.StatusConflict,
			"This service builds from a repository: only an image service pulls with registry credentials.")
	}
	if err := service.SetCredentials(ctx, tx, s.Vault, svc.ID, image, registryAuth, now); err != nil {
		return httpapi.ErrInternal(err)
	}
	target, err := audit.Service(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, me.User.Actor(), "service.registry_set", target, map[string]any{"name": svc.Name}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed(s.World.ServiceTopics(svc.ID))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleServiceRegistryDelete forgets the credentials the service's image registry takes; at once.
func (s *AppState) handleServiceRegistryDelete(w http.ResponseWriter, r *http.Request) error {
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
	cleared, err := service.ClearCredentials(ctx, tx, svc.ID)
	if err != nil {
		return err
	}
	if cleared {
		target, err := audit.Service(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, me.User.Actor(), "service.registry_delete", target, map[string]any{"name": svc.Name}); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		s.Live.Changed(s.World.ServiceTopics(svc.ID))
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
