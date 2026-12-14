package desired

// A node that can't send a volume fails the deployment, so the service runs on the old node again.

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

const maxReason = 4 << 10

// peerVolumes is where another replica fetches a volume this one keeps.
const peerVolumes = "/agent/peer/volumes"

// peerTimeout: a big volume takes a while to pass from one replica to another.
const peerTimeout = time.Hour

func (s *Handler) volumeRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "PUT " + proto.VolumesPath + "/{id}", Handler: s.handleUpload},
		{Pattern: "GET " + proto.VolumesPath + "/{id}", Handler: s.handleDownload},
		{Pattern: "POST " + proto.VolumesPath + "/{id}/failed", Handler: s.handleFailed},
		{Pattern: "GET " + peerVolumes + "/{id}", Handler: s.handleToPeer},
	}
}

// archiveDir holds the volumes this replica keeps, one tar per move.
func archiveDir() string {
	return filepath.Join(os.TempDir(), "meridian-volumes")
}

func archivePath(id uuid.UUID) string {
	return filepath.Join(archiveDir(), id.String()+".tar")
}

// volumeReady says whether the volume of the move has arrived at any live replica.
func volumeReady(ctx context.Context, st *store.Store, id uuid.UUID) bool {
	if _, err := os.Stat(archivePath(id)); err == nil {
		return true
	}
	held, err := heldBy(ctx, st, id)
	if err != nil {
		slog.Warn("volumes: look for a kept volume", "deployment", id, "error", err.Error())
	}
	return held != nil
}

// holder is a live replica that keeps a move's volume, and where its peers reach it.
type holder struct {
	replica uuid.UUID
	url     string
}

// heldBy is the live replica that keeps the volume of the move; nil when none does.
func heldBy(ctx context.Context, st *store.Store, id uuid.UUID) (*holder, error) {
	var h holder
	err := st.Read().QueryRow(ctx,
		`SELECT replicas.id, replicas.url FROM volume_archives
           JOIN replicas ON replicas.id = volume_archives.replica_id
         WHERE volume_archives.deployment_id = $1 AND replicas.seen_at > now() - $2::interval`,
		id, hub.GoneAfter,
	).Scan(&h.replica, &h.url)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &h, nil
}

// call is a node's request about a move: the calling server, and the move.
type call struct {
	server  servers.Server
	service uuid.UUID
	move    placement.Move
	targets *placement.Targets
}

// caller is the calling server and the move it asks about; nil once it was answered.
func (s *Handler) caller(w http.ResponseWriter, r *http.Request) *call {
	server, err := servers.ServerFor(r.Context(), r.Header, s.Store)
	if err != nil {
		failed(w, "volumes: token check failed", err)
		return nil
	}
	if server == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		refuse(w, http.StatusNotFound, "No such move.")
		return nil
	}
	targets := s.World.Now().Targets
	service, m, ok := targets.MoveOf(id)
	if !ok {
		refuse(w, http.StatusNotFound, "No such move.")
		return nil
	}
	return &call{server: *server, service: service, move: m, targets: targets}
}

func (s *Handler) handleUpload(w http.ResponseWriter, r *http.Request) error {
	c := s.caller(w, r)
	if c == nil {
		return nil
	}
	m := c.move
	if m.From != c.server.ID {
		refuse(w, http.StatusForbidden, "The service doesn't move off this server.")
		return nil
	}
	done := archivePath(m.Deployment)
	part := done + ".part"
	if err := keep(r.Body, part); err != nil {
		_ = os.Remove(part)
		slog.Warn("volumes: upload", "deployment", m.Deployment, "error", err.Error())
		refuse(w, http.StatusBadRequest, "The volume didn't arrive whole.")
		return nil
	}
	if err := os.Rename(part, done); err != nil {
		failed(w, "volumes: keep", err)
		return nil
	}
	_, err := s.Store.Notes().Exec(r.Context(),
		`INSERT INTO volume_archives (deployment_id, replica_id) VALUES ($1, $2)
         ON CONFLICT (deployment_id) DO UPDATE SET replica_id = excluded.replica_id`,
		m.Deployment, s.Live.Replica(),
	)
	if err != nil {
		failed(w, "volumes: note where it is kept", err)
		return nil
	}
	slog.Info("volumes: arrived", "deployment", m.Deployment, "server_id", c.server.ID)
	s.Live.Changed(s.World.DeploymentTopics(m.Deployment, c.service))
	// The new node's unit waits on this.
	s.World.Nudge()
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// keep writes the volume to part, and syncs it.
func keep(body io.Reader, part string) error {
	if err := os.MkdirAll(archiveDir(), 0o777); err != nil {
		return err
	}
	file, err := os.Create(part)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := io.Copy(file, body); err != nil {
		return err
	}
	return file.Sync()
}

func (s *Handler) handleDownload(w http.ResponseWriter, r *http.Request) error {
	c := s.caller(w, r)
	if c == nil {
		return nil
	}
	if !c.targets.Runs(c.service, c.server.ID) {
		refuse(w, http.StatusForbidden, "The service doesn't move to this server.")
		return nil
	}
	file, err := os.Open(archivePath(c.move.Deployment))
	if errors.Is(err, fs.ErrNotExist) {
		s.fromPeer(w, r, c.move.Deployment)
		return nil
	}
	if err != nil {
		failed(w, "volumes: open", err)
		return nil
	}
	sendFile(w, file)
	return nil
}

// fromPeer: kept by another replica, it is fetched from it as the node takes it.
func (s *Handler) fromPeer(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	notYet := func() {
		refuse(w, http.StatusNotFound, "The volume hasn't arrived yet.")
	}
	held, err := heldBy(r.Context(), s.Store, id)
	if err != nil {
		slog.Warn("volumes: look for a kept volume", "deployment", id, "error", err.Error())
	}
	if held == nil || held.replica == s.Live.Replica() {
		notYet()
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), peerTimeout)
	defer cancel()
	target := held.url + peerVolumes + "/" + id.String()
	fetched, err := s.fetch(ctx, target)
	if err != nil {
		slog.Warn("volumes: fetch from the replica that keeps it", "deployment", id, "error", err.Error())
		notYet()
		return
	}
	defer fetched.Body.Close()
	w.Header().Set("Content-Type", "application/x-tar")
	if fetched.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(fetched.ContentLength, 10))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, fetched.Body)
}

func (s *Handler) fetch(ctx context.Context, target string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", s.Live.PeerBearer())
	// The whole transfer has an hour, not the client's usual time.
	client := *s.HTTP
	client.Timeout = peerTimeout
	fetched, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if fetched.StatusCode >= 400 {
		fetched.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", target, fetched.Status)
	}
	return fetched, nil
}

// handleToPeer serves another replica whose node takes a volume this one keeps.
func (s *Handler) handleToPeer(w http.ResponseWriter, r *http.Request) error {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Invalid URL: "+err.Error(), http.StatusBadRequest)
		return nil
	}
	if !s.Live.IsPeer(r.Header) {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	file, err := os.Open(archivePath(id))
	if errors.Is(err, fs.ErrNotExist) {
		refuse(w, http.StatusNotFound, "The volume isn't kept here.")
		return nil
	}
	if err != nil {
		failed(w, "volumes: open", err)
		return nil
	}
	sendFile(w, file)
	return nil
}

func sendFile(w http.ResponseWriter, file *os.File) {
	defer file.Close()
	w.Header().Set("Content-Type", "application/x-tar")
	if info, err := file.Stat(); err == nil {
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, file)
}

type failure struct {
	Error string `json:"error"`
}

func (s *Handler) handleFailed(w http.ResponseWriter, r *http.Request) error {
	c := s.caller(w, r)
	if c == nil {
		return nil
	}
	m := c.move
	if m.From != c.server.ID {
		refuse(w, http.StatusForbidden, "The service doesn't move off this server.")
		return nil
	}
	why := ""
	if body, err := httpapi.ReadBody(r, maxReason); err == nil {
		var failure failure
		if json.Unmarshal(body, &failure) == nil {
			why = strings.TrimSpace(failure.Error)
		}
	}
	if why == "" {
		why = "it didn't say why"
	}
	message := fmt.Sprintf("On %s: couldn't send its volume: %s", c.server.Name, why)
	if err := failMove(r.Context(), s.Store, m.Deployment, message); err != nil {
		failed(w, "volumes: fail", err)
		return nil
	}
	slog.Warn("volumes: "+message, "deployment", m.Deployment)
	s.Live.Changed(s.World.DeploymentTopics(m.Deployment, c.service))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// failMove fails the deployment that moves a volume, if it is still deploying.
func failMove(ctx context.Context, st *store.Store, deployment uuid.UUID, message string) error {
	tx, err := st.Write(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	d, err := deploy.Get(ctx, tx, deployment)
	if err != nil {
		return err
	}
	if d != nil && d.Status == deploy.StatusDeploying {
		err := deploy.SetStatus(ctx, tx, deployment, deploy.StatusFailed, &message, store.Now())
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// sweepVolumes deletes the volumes of moves that are over.
func sweepVolumes(ctx context.Context, st *store.Store) {
	entries, err := os.ReadDir(archiveDir())
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		slog.Warn("volumes: look for moves that are over", "error", err.Error())
		return
	}
	type file struct {
		path string
		id   *uuid.UUID
	}
	var files []file
	ids := []uuid.UUID{}
	for _, entry := range entries {
		f := file{path: filepath.Join(archiveDir(), entry.Name())}
		name, _, _ := strings.Cut(entry.Name(), ".")
		if id, err := uuid.Parse(name); err == nil {
			f.id = &id
			ids = append(ids, id)
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		return
	}
	rows, err := st.Read().Query(ctx,
		"SELECT id FROM deployments WHERE id = ANY($1) AND status = 'deploying'",
		ids,
	)
	if err != nil {
		slog.Warn("volumes: look for moves that are over", "error", err.Error())
		return
	}
	deploying, err := placement.ScanIDs(rows)
	if err != nil {
		slog.Warn("volumes: look for moves that are over", "error", err.Error())
		return
	}
	over := []uuid.UUID{}
	for _, id := range ids {
		if !slices.Contains(deploying, id) {
			over = append(over, id)
		}
	}
	_, err = st.Notes().Exec(ctx, "DELETE FROM volume_archives WHERE deployment_id = ANY($1)", over)
	if err != nil {
		slog.Warn("volumes: forget moves that are over", "error", err.Error())
	}
	for _, f := range files {
		if f.id != nil && slices.Contains(deploying, *f.id) {
			continue
		}
		if err := os.Remove(f.path); err != nil {
			slog.Warn("volumes: delete", "file", f.path, "error", err.Error())
		}
	}
}
