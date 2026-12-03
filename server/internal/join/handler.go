package join

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const maxJoinBytes = 16 << 10

// Handler serves the two endpoints a server's own tools call: POST
// /agent/join, with a join token in the body, and GET /agent/desired, with
// the agent token the join gave it.
type Handler struct {
	Store *store.Store
	Now   func() time.Time
	Log   *slog.Logger
	// Desired adds the units to a server's desired state; nil serves the
	// mesh alone.
	Units func(r *http.Request, serverID int64, d *nodeapi.Desired) error
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func (h *Handler) fail(w http.ResponseWriter, what string, err error) {
	if h.Log != nil {
		h.Log.Error(what, "error", err)
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong."})
}

// ServeJoin is POST /agent/join.
func (h *Handler) ServeJoin(w http.ResponseWriter, r *http.Request) {
	var req nodeapi.JoinRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxJoinBytes)).Decode(&req); err != nil || req.Token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "The join request couldn't be read."})
		return
	}
	res, err := Join(r.Context(), h.Store, req, h.now())
	switch {
	case errors.Is(err, ErrGone):
		writeJSON(w, http.StatusGone, map[string]string{"error": ErrGone.Error()})
	case errors.Is(err, ErrFull):
		writeJSON(w, http.StatusConflict, map[string]string{"error": ErrFull.Error()})
	case errors.Is(err, ErrTaken):
		writeJSON(w, http.StatusConflict, map[string]string{"error": ErrTaken.Error()})
	case err != nil:
		h.fail(w, "join failed", err)
	default:
		writeJSON(w, http.StatusOK, res)
	}
}

// ServeDesired is GET /agent/desired: the server's mesh and units, with the
// revision as its ETag, and 304 when the node already has it.
func (h *Handler) ServeDesired(w http.ResponseWriter, r *http.Request) {
	scheme, value, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	tok, ok, err := agents.Find(r.Context(), db.New(h.Store.ReadDB()), strings.TrimSpace(value))
	if err != nil {
		h.fail(w, "desired: token check failed", err)
		return
	}
	if !ok || !tok.ServerID.Valid {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	m, err := Mesh(r.Context(), h.Store, tok.ServerID.Int64)
	if errors.Is(err, ErrNotFound) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	} else if err != nil {
		h.fail(w, "desired: mesh", err)
		return
	}
	d := nodeapi.Desired{Mesh: m, Units: []nodeapi.Unit{}, Remove: []string{}}
	if h.Units != nil {
		if err := h.Units(r, tok.ServerID.Int64, &d); err != nil {
			h.fail(w, "desired: units", err)
			return
		}
	}
	d.Revision = nodeapi.Revision(d)
	etag := `"` + d.Revision + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// ServerFor is the live server whose agent token r carries as a bearer
// token; ok is false for no token, an unknown or revoked one, one bound to
// no server, or a deleted server.
func ServerFor(r *http.Request, st *store.Store) (srv db.Server, ok bool, err error) {
	scheme, value, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return db.Server{}, false, nil
	}
	q := db.New(st.ReadDB())
	tok, found, err := agents.Find(r.Context(), q, strings.TrimSpace(value))
	if err != nil || !found || !tok.ServerID.Valid {
		return db.Server{}, false, err
	}
	srv, err = q.GetServer(r.Context(), tok.ServerID.Int64)
	if errors.Is(err, sql.ErrNoRows) {
		return db.Server{}, false, nil
	} else if err != nil {
		return db.Server{}, false, err
	}
	return srv, !srv.DeletedAt.Valid, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
