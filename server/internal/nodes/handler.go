// Package nodes is what Kaji nodes talk to: GET /agent/desired, what one
// server should run, and POST /agent/reports, what it did. Both answer only
// a per-server token that a snapshot has bound to a server.
package nodes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/desired"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

const (
	// PerMinute is how many requests one token may make to each endpoint in
	// a RateWindow.
	PerMinute = 60
	// RateWindow is the rate limit's window, and the Retry-After it answers.
	RateWindow = time.Minute
	// MaxReportBytes is the most a report's body may be.
	MaxReportBytes = 256 << 10
	// MaxKeyLength is the longest unit key a report may name.
	MaxKeyLength = nodeapi.MaxKeyBytes
)

// Handler serves both endpoints.
type Handler struct {
	Store *store.Store
	// Vault opens the secrets units read; nil when MERIDIAN_SECRETS_KEY is
	// unset, and then only units that read no secrets are served.
	Vault *vault.Vault
	Log   *slog.Logger
	Now   func() time.Time
	// Changed, when set, is told that a report changed what pages show.
	Changed func()

	once                      sync.Once
	desiredLimit, reportLimit *auth.Limiter
}

func (h *Handler) init() {
	h.once.Do(func() {
		h.desiredLimit = auth.NewLimiter(PerMinute, RateWindow, h.now)
		h.reportLimit = auth.NewLimiter(PerMinute, RateWindow, h.now)
		if h.Log == nil {
			h.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
		}
	})
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// refused is the whole body of a 403. It names no token or secret.
const refused = "This token can't be used by a node: it must be a per-server token, bound to a server by a snapshot, and not revoked.\n"

// node checks the request's token, and the rate limit of limiter. It
// answers the request and returns false when the request may not go on.
func (h *Handler) node(w http.ResponseWriter, r *http.Request, limiter *auth.Limiter) (db.AgentToken, bool) {
	token, found, err := h.find(r)
	if err != nil {
		h.Log.Error("node token check failed", "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return db.AgentToken{}, false
	}
	if !found {
		w.WriteHeader(http.StatusUnauthorized)
		return db.AgentToken{}, false
	}
	if token.RevokedAt.Valid || token.Fleet || !token.ServerID.Valid {
		http.Error(w, refused, http.StatusForbidden)
		return db.AgentToken{}, false
	}
	if !limiter.Allow(strconv.FormatInt(token.ID, 10)) {
		w.Header().Set("Retry-After", strconv.Itoa(int(RateWindow.Seconds())))
		w.WriteHeader(http.StatusTooManyRequests)
		return db.AgentToken{}, false
	}
	return token, true
}

// find is the token the request's Authorization header carries, revoked or
// not, so a revoked token gets 403 and an unknown one 401.
func (h *Handler) find(r *http.Request) (db.AgentToken, bool, error) {
	scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") && !strings.EqualFold(scheme, "Token") {
		return db.AgentToken{}, false, nil
	}
	value = strings.TrimSpace(value)
	// As ingest: v0.1 agents sent `Token token="…"`.
	value = strings.TrimSuffix(strings.TrimPrefix(value, `token="`), `"`)
	if value == "" {
		return db.AgentToken{}, false, nil
	}
	row, err := db.New(h.Store.ReadDB()).GetAgentTokenByDigest(r.Context(), agents.Digest(value))
	if errors.Is(err, sql.ErrNoRows) {
		return db.AgentToken{}, false, nil
	}
	if err != nil {
		return db.AgentToken{}, false, err
	}
	return row, true, nil
}

// touch moves the token's last_used_at, when it is due, without failing the
// request.
func (h *Handler) touch(ctx context.Context, token db.AgentToken, now time.Time) {
	if token.LastUsedAt.Valid && now.Sub(token.LastUsedAt.Time.Time) < agents.TouchEvery {
		return
	}
	err := h.Store.WriteTx(ctx, func(tx *sql.Tx) error { return agents.Touch(ctx, db.New(tx), token, now) })
	if err != nil && ctx.Err() == nil {
		h.Log.Error("touch node token failed", "error", err)
	}
}

// Desired is GET /agent/desired: what the token's server should run, with
// its revision as the ETag, or 304 when the node already has it.
func (h *Handler) Desired(w http.ResponseWriter, r *http.Request) {
	h.init()
	token, ok := h.node(w, r, h.desiredLimit)
	if !ok {
		return
	}
	h.touch(r.Context(), token, h.now())

	d, _, err := desired.For(r.Context(), db.New(h.Store.ReadDB()), h.Vault, token.ServerID.Int64)
	if errors.Is(err, sql.ErrNoRows) {
		// The server was deleted after the token was read.
		http.Error(w, refused, http.StatusForbidden)
		return
	}
	if err != nil {
		h.Log.Error("desired state failed", "server_id", token.ServerID.Int64, "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	body, err := json.Marshal(d)
	if err != nil {
		h.Log.Error("desired state failed", "server_id", token.ServerID.Int64, "error", "encode")
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	etag := `"` + d.Revision + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-store")
	if matches(r.Header.Get("If-None-Match"), d.Revision) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// matches reports whether an If-None-Match value names the revision: as a
// quoted entity tag, weak or not, or bare, alone or in a list.
func matches(header, revision string) bool {
	if header == "" || revision == "" {
		return false
	}
	for _, tag := range strings.Split(header, ",") {
		tag = strings.TrimPrefix(strings.TrimSpace(tag), "W/")
		if strings.Trim(tag, `"`) == revision {
			return true
		}
	}
	return false
}

// Reports is POST /agent/reports: what the token's server did with its
// units. A removed unit's row is deleted, others are kept, and each named
// unit's deploy moves along with it. It answers 202.
func (h *Handler) Reports(w http.ResponseWriter, r *http.Request) {
	h.init()
	if r.ContentLength > MaxReportBytes {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	token, ok := h.node(w, r, h.reportLimit)
	if !ok {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxReportBytes+1))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(body) > MaxReportBytes {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	var report nodeapi.Report
	if err := json.Unmarshal(body, &report); err != nil {
		http.Error(w, "The report isn't JSON.\n", http.StatusBadRequest)
		return
	}
	if msg := invalid(report); msg != "" {
		http.Error(w, msg+"\n", http.StatusBadRequest)
		return
	}

	serverID := token.ServerID.Int64
	now := h.now()
	err = h.Store.WriteTx(r.Context(), func(tx *sql.Tx) error {
		q := db.New(tx)
		if err := agents.Touch(r.Context(), q, token, now); err != nil {
			return err
		}
		type unitOf struct {
			project int64
			key     string
		}
		var named []unitOf
		seen := map[unitOf]bool{}
		for _, u := range report.Units {
			if u.Status == nodeapi.StatusRemoved {
				if err := q.DeleteUnitReport(r.Context(), db.DeleteUnitReportParams{ServerID: serverID, UnitKey: u.Key}); err != nil {
					return err
				}
			} else {
				err := q.UpsertUnitReport(r.Context(), db.UpsertUnitReportParams{
					ServerID: serverID, ProjectID: u.Project, UnitKey: u.Key, Version: u.Version,
					Fingerprint: u.Fingerprint, Status: u.Status,
					Error:      sql.NullString{String: u.Error, Valid: u.Error != ""},
					ReportedAt: store.Time{Time: now},
				})
				if err != nil {
					return err
				}
			}
			if k := (unitOf{u.Project, u.Key}); !seen[k] {
				seen[k] = true
				named = append(named, k)
			}
		}
		for _, k := range named {
			if err := ApplyDeployStatus(r.Context(), q, k.project, k.key, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		h.Log.Error("store node report failed", "server_id", serverID, "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if len(report.Units) > 0 && h.Changed != nil {
		h.Changed()
	}
	w.WriteHeader(http.StatusAccepted)
}

// invalid is why the report can't be taken, or "".
func invalid(report nodeapi.Report) string {
	for _, u := range report.Units {
		switch {
		case u.Key == "" || len(u.Key) > MaxKeyLength:
			return "A unit's key must be 1 to 100 characters."
		case u.Project <= 0:
			return "A unit's project must be a project id."
		case len(u.Error) > nodeapi.MaxErrorBytes:
			return "A unit's error must be at most 4 KiB."
		}
		switch u.Status {
		case nodeapi.StatusApplying, nodeapi.StatusSucceeded, nodeapi.StatusFailed, nodeapi.StatusRemoved:
		default:
			return "A unit's status must be applying, succeeded, failed or removed."
		}
	}
	return ""
}
