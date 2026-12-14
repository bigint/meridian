package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

// countStaged is draft settings changed, plus one for staged nodes, plus one for changed
// variables.
func countStaged(svc service.Service, variablesChanged bool) int {
	staged := 0
	if svc.Draft != nil {
		staged += countChanges(svc.Settings, *svc.Draft)
	}
	if svc.DraftNodes != nil {
		staged++
	}
	if variablesChanged {
		staged++
	}
	return staged
}

// handleServiceCreate makes a service and queues its first deployment.
func (s *AppState) handleServiceCreate(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	projectID, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.ServiceInput](r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	user := me.User
	if err := projectExists(ctx, s.Store.Read(), projectID); err != nil {
		return err
	}
	name := strings.TrimSpace(input.Name)
	source := trimSource(input.Source)
	settings := service.DefaultSettings(source.Kind)
	settings.Source = source
	if input.Port != nil {
		settings.Port = *input.Port
	}
	invalid := form.FieldErrors{}
	if err := settings.Validate(); err != nil {
		if !errors.As(err, &invalid) {
			return err
		}
	}
	if !service.ValidName(name) {
		invalid.Add("name", msgBadName)
	}
	if err := invalid.Err(); err != nil {
		return err
	}
	// Credentials only mean something to an image someone else built.
	var registryAuth *proto.RegistryAuth
	if input.Registry != nil && settings.Source.Kind == service.SourceKindImage {
		read, err := readCredentials(*input.Registry)
		if err != nil {
			return err
		}
		registryAuth = &read
	}
	target, err := s.firstTarget(ctx, settings, registryAuth)
	if err != nil {
		return err
	}

	now := store.Now()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var serviceID uuid.UUID
	err = tx.QueryRow(ctx,
		`INSERT INTO services (project_id, name, settings, created_at, updated_at)
           VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		projectID, name, settings, now, now).Scan(&serviceID)
	// The project was looked for before GitHub was asked: it may be gone since.
	switch {
	case err == nil:
	case isUnique(err):
		return form.Invalid("name", "is taken in this project")
	case isForeignKey(err):
		return httpapi.ErrNotFound("project")
	default:
		return err
	}
	if image, ok := settings.Source.ImageRef(); ok && registryAuth != nil {
		if err := service.SetCredentials(ctx, tx, s.Vault, serviceID, image, *registryAuth, now); err != nil {
			return httpapi.ErrInternal(err)
		}
	}
	request := target.Request(serviceID, deploy.KindManual, user.ID)
	d, err := deploy.QueueTx(ctx, tx, s.Vault, request, now)
	if err != nil {
		return httpapi.ErrInternal(err)
	}
	audited, err := audit.Service(ctx, tx, serviceID)
	if err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, user.Actor(), "service.create", audited, map[string]any{"name": name}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.deployed(ctx, d)
	return httpapi.WriteJSON(w, http.StatusCreated, model.Created{ID: serviceID})
}

// firstTarget reads the source before anything is made, so a missing or refused one makes no
// service.
func (s *AppState) firstTarget(ctx context.Context, settings service.Settings, auth *proto.RegistryAuth) (deployTarget, error) {
	source := settings.Source
	if image, ok := source.ImageRef(); ok {
		pinned, err := s.pinWith(ctx, image, auth)
		if err != nil {
			return deployTarget{}, err
		}
		return deployTarget{Image: pinned}, nil
	}
	head, err := s.readHead(ctx, source)
	if err != nil {
		args := []any{"error", err.Error()}
		if source.Repo != nil {
			args = []any{"repo", *source.Repo, "error", err.Error()}
		}
		slog.Warn("read a branch head", args...)
		return deployTarget{}, githubFailure(err)
	}
	return deployTarget{Commit: &head}, nil
}

// handleServiceGet answers a service's settings, its draft, and what runs.
func (s *AppState) handleServiceGet(w http.ResponseWriter, r *http.Request) error {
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
	settings := svc.Settings
	domains, err := service.Domains(ctx, db, svc.ID)
	if err != nil {
		return err
	}
	var signIn *model.RegistrySignIn
	account, err := service.RegistryAccount(ctx, db, svc.ID)
	if err != nil {
		return err
	}
	if account != nil {
		signIn = &model.RegistrySignIn{Registry: account.Registry, Username: account.Username}
	}
	var variablesCount int64
	err = db.QueryRow(ctx, "SELECT COUNT(*) FROM variables WHERE service_id = $1", svc.ID).
		Scan(&variablesCount)
	if err != nil {
		return err
	}
	variablesChanged, err := deploy.PendingVariables(ctx, db, s.Vault, svc)
	if err != nil {
		return httpapi.ErrInternal(err)
	}
	pendingChanges := countStaged(*svc, variablesChanged)
	var active *model.Deployment
	running, err := deploy.Active(ctx, db, svc.ID)
	if err != nil {
		return err
	}
	if running != nil {
		if active, err = loadDeployment(ctx, db, running.ID); err != nil {
			return err
		}
	}
	nodeIDs, err := placement.Named(ctx, db, svc.ID)
	if err != nil {
		return err
	}
	targets, err := placement.LoadServiceTargets(ctx, db, []uuid.UUID{svc.ID})
	if err != nil {
		return err
	}
	nodes := []model.NamedRef{}
	for _, nodeID := range targets.Of(svc.ID) {
		if n, ok := targets.Fleet.Node(nodeID); ok {
			nodes = append(nodes, model.NamedRef{ID: n.ID, Name: n.Name})
		}
	}
	var volume *model.VolumeDetail
	if settings.Volume != nil {
		measured, err := loadMeasured(ctx, db, []uuid.UUID{svc.ID})
		if err != nil {
			return err
		}
		volume = &model.VolumeDetail{Path: settings.Volume.Path}
		if len(nodes) > 0 {
			volume.Node = &nodes[0]
		}
		if m, ok := measured[svc.ID]; ok {
			volume.UsedBytes = &m.Bytes
			volume.MeasuredAt = &m.At
		}
	}
	var draftNodeIDs *[]uuid.UUID
	if svc.DraftNodes != nil {
		draftNodeIDs = &svc.DraftNodes
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.ServiceDetail{
		ID:               svc.ID,
		Name:             svc.Name,
		Project:          model.NamedRef{ID: svc.ProjectID, Name: svc.ProjectName},
		VariablesCount:   variablesCount,
		Settings:         settings,
		Draft:            svc.Draft,
		PendingChanges:   pendingChanges,
		VariablesChanged: variablesChanged,
		Active:           active,
		AutoDeployPaused: svc.AutoDeployPausedAt != nil,
		Domains:          domains,
		Registry:         signIn,
		NodeIDs:          nodeIDs,
		DraftNodeIDs:     draftNodeIDs,
		Nodes:            nodes,
		Volume:           volume,
	})
}

// handleServiceDelete deletes a service; its unit is removed from its nodes.
func (s *AppState) handleServiceDelete(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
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
	target, err := audit.Service(ctx, tx, id)
	if err != nil {
		return err
	}
	// Its volume, if it had one, goes too: every node deletes it.
	if err := service.RememberDeleted(ctx, tx, []uuid.UUID{svc.ID}, now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM services WHERE id = $1", svc.ID); err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, me.User.Actor(), "service.delete", target, map[string]any{"name": svc.Name}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed(s.World.ServiceTopics(svc.ID))
	w.WriteHeader(http.StatusNoContent)
	return nil
}
