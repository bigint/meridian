package live

// Browsers answer pings even in a hidden tab, so silence for hub.Silence means a dead connection.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/store"
	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const maxMessage = 1024

// More than any page names.
const maxTopics = 32

// refusal is why a stream wasn't opened.
type refusal struct {
	status int
	err    error
}

func (e *refusal) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return http.StatusText(e.status)
}

var (
	notFound  = &refusal{status: http.StatusNotFound}
	forbidden = &refusal{status: http.StatusForbidden}
)

func failed(err error) *refusal {
	return &refusal{status: http.StatusInternalServerError, err: err}
}

func (e *refusal) write(w http.ResponseWriter) {
	switch e.status {
	case http.StatusNotFound:
		http.Error(w, "Not found", http.StatusNotFound)
	case http.StatusForbidden:
		http.Error(w, "Forbidden", http.StatusForbidden)
	default:
		slog.Error("live: open a stream", "error", e.Error())
		w.WriteHeader(http.StatusInternalServerError)
	}
}

func (v *Viewers) serve(w http.ResponseWriter, r *http.Request) error {
	token, _ := auth.SessionToken(r.Header)
	session, user, err := v.auth.ResumeSession(r.Context(), token)
	if err != nil {
		slog.Error("resume session failed", "path", "/live", "error", err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return nil
	}
	if session == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	stream, refused := v.stream(r.Context(), r.URL.Query(), user.ID)
	if refused != nil {
		refused.write(w)
		return nil
	}
	origin := v.config.URL.Scheme + "://" + v.config.URL.Host
	if !hub.CheckOrigin(w, r, origin) {
		return nil
	}
	read := &atomic.Int64{}
	read.Store(time.Now().UnixNano())
	// Accept answers a request that isn't an upgrade itself.
	ws, err := hub.Accept(w, r, maxMessage, func() { read.Store(time.Now().UnixNano()) })
	if err != nil {
		return nil
	}
	v.view(ws, stream, session.ID, read)
	return nil
}

func (v *Viewers) stream(ctx context.Context, query url.Values, user uuid.UUID) (hub.Stream, *refusal) {
	id := func(key string) (uuid.UUID, bool) {
		parsed, err := uuid.Parse(query.Get(key))
		return parsed, err == nil
	}
	db := v.hub.Store().Read()
	switch query.Get("stream") {
	case "topics":
		set := map[hub.Topic]struct{}{}
		for part := range strings.SplitSeq(query.Get("topics"), ",") {
			topic, ok := hub.ParseTopic(part)
			if !ok {
				return hub.Stream{}, notFound
			}
			set[topic] = struct{}{}
		}
		if len(set) == 0 || len(set) > maxTopics {
			return hub.Stream{}, notFound
		}
		return hub.Stream{Kind: hub.StreamTopics, Topics: hub.Sorted(set)}, nil
	case "build":
		// A build's log, to anyone signed in, as the API serves it.
		deployment, ok := id("deployment_id")
		if !ok {
			return hub.Stream{}, notFound
		}
		if refused := exists(ctx, db, "SELECT id FROM deployments WHERE id = $1", deployment); refused != nil {
			return hub.Stream{}, refused
		}
		return hub.Stream{Kind: hub.StreamBuild, ID: deployment}, nil
	case "stats":
		server, ok := id("server_id")
		if !ok {
			return hub.Stream{}, notFound
		}
		if refused := exists(ctx, db, "SELECT id FROM servers WHERE id = $1 AND deleted_at IS NULL", server); refused != nil {
			return hub.Stream{}, refused
		}
		return hub.Stream{Kind: hub.StreamStats, ID: server}, nil
	case "logs":
		subject, ok := v.granted(query, user)
		if !ok || len(subject) < 2 || subject[0] != "logs" {
			return hub.Stream{}, forbidden
		}
		ids := make([]uuid.UUID, 0, len(subject)-1)
		for _, text := range subject[1:] {
			parsed, err := uuid.Parse(text)
			if err != nil {
				return hub.Stream{}, forbidden
			}
			ids = append(ids, parsed)
		}
		placements, err := placements(ctx, db, ids)
		if err != nil {
			return hub.Stream{}, failed(err)
		}
		if len(placements) == 0 {
			return hub.Stream{}, notFound
		}
		return hub.Stream{Kind: hub.StreamLogs, Placements: placements}, nil
	case "traffic":
		subject, ok := v.granted(query, user)
		if !ok || len(subject) != 1 || subject[0] != "traffic" {
			return hub.Stream{}, forbidden
		}
		proxies, err := v.proxies(ctx)
		if err != nil {
			return hub.Stream{}, failed(err)
		}
		if len(proxies) == 0 {
			return hub.Stream{}, notFound
		}
		return hub.Stream{Kind: hub.StreamTraffic, Placements: proxies}, nil
	}
	return hub.Stream{}, notFound
}

// exists is nil when the query finds a row.
func exists(ctx context.Context, db store.DB, query string, id uuid.UUID) *refusal {
	var found uuid.UUID
	err := db.QueryRow(ctx, query, id).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound
	}
	if err != nil {
		return failed(err)
	}
	return nil
}

func (v *Viewers) granted(query url.Values, user uuid.UUID) ([]string, bool) {
	return v.auth.Grants().Verify(query.Get("grant"), user, store.Now())
}

func (v *Viewers) proxies(ctx context.Context) ([]hub.Placement, error) {
	rows, err := v.hub.Store().Read().Query(ctx,
		`SELECT id, server_id, container_id FROM placements WHERE kind = 'proxy'
             ORDER BY server_id, id LIMIT $1`, hub.MaxPlacements)
	if err != nil {
		return nil, err
	}
	return scanPlacements(rows)
}

func (v *Viewers) view(ws *websocket.Conn, stream hub.Stream, session uuid.UUID, read *atomic.Int64) {
	defer func() { _ = ws.CloseNow() }()
	page := v.hub.Join(stream, session, proto.Backlog)
	defer v.hub.Leave(page)

	readCtx, stopReading := context.WithCancel(context.Background())
	defer stopReading()
	renews := make(chan struct{}, 1)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			kind, data, err := ws.Read(readCtx)
			if err != nil {
				return
			}
			read.Store(time.Now().UnixNano())
			if kind == websocket.MessageText && string(data) == "renew" {
				select {
				case renews <- struct{}{}:
				default:
				}
			}
		}
	}()

	// heard (last renew) keeps the leases; read (anything, pongs included) keeps the connection.
	heard := time.Now()
	renewals := time.NewTicker(hub.RenewEvery)
	defer renewals.Stop()
	for {
		select {
		case <-page.Outbox.Done():
			hub.Flush(ws, page.Outgoing)
			return
		case message := <-page.Outgoing:
			if !hub.Write(ws, message) {
				return
			}
		case <-renewals.C:
			if time.Since(time.Unix(0, read.Load())) >= hub.Silence {
				return
			}
			if time.Since(heard) < hub.Silence {
				v.hub.Renew(page, 0)
			}
			hub.Ping(ws)
		case <-renews:
			heard = time.Now()
		case <-readDone:
			return
		}
	}
}

func placements(ctx context.Context, db store.DB, ids []uuid.UUID) ([]hub.Placement, error) {
	rows, err := db.Query(ctx,
		`SELECT id, server_id, container_id FROM placements
         WHERE id = ANY($1) ORDER BY id`, ids)
	if err != nil {
		return nil, err
	}
	return scanPlacements(rows)
}

func scanPlacements(rows pgx.Rows) ([]hub.Placement, error) {
	defer rows.Close()
	out := []hub.Placement{}
	for rows.Next() {
		var p hub.Placement
		if err := rows.Scan(&p.ID, &p.ServerID, &p.ContainerID); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
