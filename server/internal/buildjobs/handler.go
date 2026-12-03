// Package buildjobs is the control plane's side of building: a builder's
// kaji build claims the oldest queued deployment, fetches its source through
// Meridian, streams its log, and says how it ended.
package buildjobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/deployments"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/join"
	"github.com/bigint/meridian/server/internal/service"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	// MaxBuildLogBytes is how much of a build's log a deployment keeps: the end.
	MaxBuildLogBytes = 1 << 20
	// MaxLogWrite is the most one log request may send.
	MaxLogWrite = 64 << 10
	// MaxErrorBytes is the most of a build's error a deployment keeps.
	MaxErrorBytes = 4 << 10
	// StaleAfter is how long a claimed build may go without a log line
	// before Meridian, starting up, gives it back to the queue.
	StaleAfter = 2 * time.Minute
	// RegistryPort is where the builder's registry listens on the mesh.
	RegistryPort = "5000"
	// ReplacedLine ends the log of a build a newer deployment replaced.
	ReplacedLine = "A newer deployment replaced this one.\n"
	// BuilderQuietAfter is how long a build may go without a log line or
	// a heartbeat from its builder before it fails. A builder posts every
	// second, so this is a builder that died or lost the network.
	BuilderQuietAfter = 10 * time.Minute
	// SweepEvery is how often Meridian looks for quiet builds.
	SweepEvery = time.Minute

	// hearEvery is how often a heartbeat is written down.
	hearEvery = 30 * time.Second
	// quietMessage is a quiet build's error, and its log's last line.
	quietMessage = "The builder stopped answering."
)

// Handler serves /agent/builds/... to builders.
type Handler struct {
	Store *store.Store
	Git   githost.Host
	Now   func() time.Time
	Log   *slog.Logger
	// Lines gets each log write, for the pages showing the build; may be nil.
	Lines func(deploymentID int64, text string)
	// Logs keeps build log lines in history; may be nil.
	Logs interface {
		Append(deploymentID int64, chunk []byte)
	}
	// Deploying is called after a build finished and its deployment went to
	// deploying; may be nil.
	Deploying func(ctx context.Context, d db.Deployment)
	// Changed tells open pages something moved; may be nil.
	Changed func()

	mux *http.ServeMux
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func (h *Handler) changed() {
	if h.Changed != nil {
		h.Changed()
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.mux == nil {
		m := http.NewServeMux()
		m.HandleFunc("POST /agent/builds/claim", h.builder(h.claim))
		m.HandleFunc("GET /agent/builds/{id}/source", h.builder(h.build(h.source)))
		m.HandleFunc("POST /agent/builds/{id}/log", h.builder(h.build(h.log)))
		m.HandleFunc("POST /agent/builds/{id}/finish", h.builder(h.build(h.finish)))
		h.mux = m
	}
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) fail(w http.ResponseWriter, what string, err error) {
	if h.Log != nil {
		h.Log.Error(what, "error", err)
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong."})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

type builderFunc func(w http.ResponseWriter, r *http.Request, srv db.Server)

// builder lets in only a live server with the builder role: 401 without its
// token, 403 for any other server.
func (h *Handler) builder(next builderFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		srv, ok, err := join.ServerFor(r, h.Store)
		switch {
		case err != nil:
			h.fail(w, "builds: token check failed", err)
		case !ok:
			w.WriteHeader(http.StatusUnauthorized)
		case !slices.Contains([]string(srv.Roles), join.RoleBuilder) || !srv.MeshIndex.Valid:
			writeError(w, http.StatusForbidden, "This server isn't a builder.")
		default:
			next(w, r, srv)
		}
	}
}

type buildFunc func(w http.ResponseWriter, r *http.Request, srv db.Server, d db.Deployment)

// build finds the deployment in the path: 404 unless this builder claimed it.
func (h *Handler) build(next buildFunc) builderFunc {
	return func(w http.ResponseWriter, r *http.Request, srv db.Server) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeError(w, http.StatusNotFound, "No such build.")
			return
		}
		d, err := db.New(h.Store.ReadDB()).GetDeployment(r.Context(), id)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && d.ServerID.Int64 != srv.ID) {
			writeError(w, http.StatusNotFound, "No such build.")
			return
		} else if err != nil {
			h.fail(w, "builds: read the deployment", err)
			return
		}
		next(w, r, srv, d)
	}
}

// ImageRef is where a builder pushes a deployment's image: its registry on
// the mesh, named for the project and service, tagged with the deployment.
func ImageRef(builderMeshIndex, projectID, serviceID, deploymentID int64) string {
	return fmt.Sprintf("%s:%s/%d-%d:d%d", join.Address(builderMeshIndex), RegistryPort, projectID, serviceID, deploymentID)
}

// claim moves the oldest queued deployment to building, for this builder.
func (h *Handler) claim(w http.ResponseWriter, r *http.Request, srv db.Server) {
	ctx := r.Context()
	var job *nodeapi.BuildJob
	err := h.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		d, err := q.OldestQueuedDeployment(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		svc, err := q.GetService(ctx, d.ServiceID)
		if err != nil {
			return err
		}
		var s service.Settings
		if err := json.Unmarshal(d.Settings, &s); err != nil {
			return err
		}
		if err := q.StartDeploymentBuild(ctx, db.StartDeploymentBuildParams{
			StartedAt: store.NullTime{Time: store.Time{Time: h.now()}, Valid: true},
			ServerID:  sql.NullInt64{Int64: srv.ID, Valid: true}, ID: d.ID,
		}); err != nil {
			return err
		}
		job = &nodeapi.BuildJob{
			ID: d.ID, Repo: s.Source.Repo, Commit: d.CommitSha, RootDir: s.Source.RootDir,
			BuildCommand: s.BuildCommand, StartCommand: s.StartCommand,
			Image: ImageRef(srv.MeshIndex.Int64, svc.ProjectID, svc.ID, d.ID),
		}
		return nil
	})
	if err != nil {
		h.fail(w, "builds: claim", err)
		return
	}
	if job == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h.changed()
	writeJSON(w, http.StatusOK, job)
}

// source streams the commit's tarball from GitHub, so the builder never
// holds a GitHub token.
func (h *Handler) source(w http.ResponseWriter, r *http.Request, _ db.Server, d db.Deployment) {
	if d.Status != deployments.StatusBuilding {
		writeError(w, http.StatusConflict, "This build is "+d.Status+".")
		return
	}
	var s service.Settings
	if err := json.Unmarshal(d.Settings, &s); err != nil {
		h.fail(w, "builds: settings", err)
		return
	}
	if h.Git == nil {
		writeError(w, http.StatusBadGateway, "GitHub isn't connected.")
		return
	}
	body, err := h.Git.Tarball(r.Context(), githost.Repo{FullName: s.Source.Repo, Branch: s.Source.Branch}, d.CommitSha)
	if err != nil {
		if h.Log != nil {
			h.Log.Warn("builds: source", "deployment", d.ID, "repo", s.Source.Repo, "error", err)
		}
		msg := "GitHub didn't send the source."
		var ge *githost.Error
		if errors.As(err, &ge) {
			msg = ge.Message
		}
		writeError(w, http.StatusBadGateway, msg)
		return
	}
	defer body.Close()
	w.Header().Set("Content-Type", "application/gzip")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, body)
}

// log appends to the build's log, keeping its last MaxBuildLogBytes. An empty
// write appends nothing: the builder asks whether the build was cancelled.
func (h *Handler) log(w http.ResponseWriter, r *http.Request, _ db.Server, d db.Deployment) {
	text, err := io.ReadAll(io.LimitReader(r.Body, MaxLogWrite+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "The log couldn't be read.")
		return
	}
	if len(text) > MaxLogWrite {
		writeError(w, http.StatusRequestEntityTooLarge, "Send at most 64 KiB of log at a time.")
		return
	}
	ctx := r.Context()
	now := h.now()
	status := ""
	err = h.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		cur, err := q.GetDeployment(ctx, d.ID)
		if err != nil {
			return err
		}
		status = cur.Status
		if status != deployments.StatusBuilding {
			return nil
		}
		heard := store.NullTime{Time: store.Time{Time: now}, Valid: true}
		if len(text) == 0 {
			// A heartbeat: written now and then, not every second.
			if cur.HeardAt.Valid && now.Sub(cur.HeardAt.Time.Time) < hearEvery {
				return nil
			}
			return q.HearBuild(ctx, db.HearBuildParams{HeardAt: heard, ID: d.ID})
		}
		full := cur.BuildLog + string(text)
		return q.AppendBuildLog(ctx, db.AppendBuildLogParams{
			BuildLog: Tail(full, MaxBuildLogBytes), BuildLogCut: cur.BuildLogCut || len(full) > MaxBuildLogBytes, HeardAt: heard, ID: d.ID,
		})
	})
	if err != nil {
		h.fail(w, "builds: log", err)
		return
	}
	if status != deployments.StatusBuilding {
		writeError(w, http.StatusConflict, "This build is "+status+".")
		return
	}
	if len(text) > 0 && h.Lines != nil {
		h.Lines(d.ID, string(text))
	}
	if len(text) > 0 && h.Logs != nil {
		h.Logs.Append(d.ID, text)
	}
	w.WriteHeader(http.StatusOK)
}

// Tail is the last max bytes of s, from a line's start when it had to cut,
// and never splitting a character.
func Tail(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[len(s)-max:]
	if i := strings.IndexByte(s, '\n'); i >= 0 && i < len(s)-1 {
		return s[i+1:]
	}
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}

// finish ends a build: its image deploys, or it failed, or a newer
// deployment already went out and it is removed. Only a building
// deployment finishes, so a retried finish, or one after a cancel, changes
// nothing and answers 409.
func (h *Handler) finish(w http.ResponseWriter, r *http.Request, srv db.Server, d db.Deployment) {
	var res nodeapi.BuildResult
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&res); err != nil {
		writeError(w, http.StatusBadRequest, "The result couldn't be read.")
		return
	}
	ctx := r.Context()
	now := h.now()
	var out db.Deployment
	status := ""
	err := h.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		cur, err := q.GetDeployment(ctx, d.ID)
		if err != nil {
			return err
		}
		if cur.Status != deployments.StatusBuilding {
			status = "was " + cur.Status
			return nil
		}
		at := store.NullTime{Time: store.Time{Time: now}, Valid: true}
		digest := strings.TrimSpace(res.Digest)
		if res.Error == "" && !strings.HasPrefix(digest, "sha256:") {
			res.Error = "The build finished without an image digest."
		}
		if res.Error != "" {
			status = deployments.StatusFailed
			return q.SetDeploymentStatus(ctx, db.SetDeploymentStatusParams{
				Status: status, Error: sql.NullString{String: truncate(res.Error, MaxErrorBytes), Valid: true}, FinishedAt: at, ID: cur.ID,
			})
		}
		svc, err := q.GetService(ctx, cur.ServiceID)
		if err != nil {
			return err
		}
		image := ImageRef(srv.MeshIndex.Int64, svc.ProjectID, svc.ID, cur.ID) + "@" + digest
		// A rollback, a redeploy or another build went out while this one
		// built: it is older, so it never deploys over them.
		newer, err := q.CountNewerLive(ctx, db.CountNewerLiveParams{ServiceID: svc.ID, ID: cur.ID})
		if err != nil {
			return err
		}
		if newer > 0 {
			status = "replaced"
			full := cur.BuildLog + ReplacedLine
			return q.ReplaceBuild(ctx, db.ReplaceBuildParams{
				Image: image, BuildLog: Tail(full, MaxBuildLogBytes), BuildLogCut: cur.BuildLogCut || len(full) > MaxBuildLogBytes,
				FinishedAt: at, ID: cur.ID,
			})
		}
		if err := q.FinishBuild(ctx, db.FinishBuildParams{Image: image, ID: cur.ID}); err != nil {
			return err
		}
		if err := q.RemoveOlderDeploying(ctx, db.RemoveOlderDeployingParams{Now: at, ServiceID: svc.ID, Keep: cur.ID}); err != nil {
			return err
		}
		status = deployments.StatusDeploying
		out, err = q.GetDeployment(ctx, cur.ID)
		return err
	})
	if err != nil {
		h.fail(w, "builds: finish", err)
		return
	}
	switch status {
	case "replaced":
		if h.Lines != nil {
			h.Lines(d.ID, ReplacedLine)
		}
		if h.Logs != nil {
			h.Logs.Append(d.ID, []byte(ReplacedLine))
		}
		h.changed()
		w.WriteHeader(http.StatusOK)
	case deployments.StatusFailed:
		h.changed()
		w.WriteHeader(http.StatusOK)
	case deployments.StatusDeploying:
		if h.Deploying != nil {
			h.Deploying(ctx, out)
		}
		h.changed()
		w.WriteHeader(http.StatusOK)
	default:
		writeError(w, http.StatusConflict, "This build "+status+".")
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// FailQuietBuilds fails every build whose builder hasn't posted a log line
// or a heartbeat for BuilderQuietAfter before now, and says how many. The
// service's active deployment keeps serving. Meridian runs it every
// SweepEvery.
func FailQuietBuilds(ctx context.Context, st *store.Store, now time.Time) (int, error) {
	var ids []int64
	err := st.WriteTx(ctx, func(tx *sql.Tx) error {
		var err error
		ids, err = db.New(tx).FailQuietBuilds(ctx, db.FailQuietBuildsParams{
			Error: sql.NullString{String: quietMessage, Valid: true}, Line: quietMessage + "\n",
			Now:    store.NullTime{Time: store.Time{Time: now}, Valid: true},
			Before: store.NullTime{Time: store.Time{Time: now.Add(-BuilderQuietAfter)}, Valid: true},
		})
		return err
	})
	return len(ids), err
}

// RequeueStale gives back to the queue every build a builder claimed more
// than StaleAfter before now and never wrote a line for: Meridian calls it
// on startup.
func RequeueStale(ctx context.Context, st *store.Store, now time.Time) error {
	return st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		ids, err := q.StaleBuilds(ctx, store.NullTime{Time: store.Time{Time: now.Add(-StaleAfter)}, Valid: true})
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := q.RequeueDeployment(ctx, id); err != nil {
				return err
			}
		}
		return nil
	})
}
