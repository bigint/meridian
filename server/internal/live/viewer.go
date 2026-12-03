package live

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/bigint/meridian/server/internal/store/db"
)

// viewerReadMax is the largest message a page sends: "renew".
const viewerReadMax = 1024

// ServeViewer is /live for a signed-in browser. The query names one stream:
// stats for a server, or logs or traffic as a grant from the page allows.
// The page sends "renew" every RenewEvery while it is open, and its leases
// lapse after Silence without one.
func (h *Hub) ServeViewer(w http.ResponseWriter, r *http.Request, userID, sessionID int64) {
	q := db.New(h.Store.ReadDB())
	query := r.URL.Query()
	var (
		statsServer int64
		placements  []Placement
		subject     string
		proxies     []Placement
	)
	refresh := false
	var build int64
	switch query.Get("stream") {
	case "refresh":
		refresh = true
	case "build":
		// A build's log, to anyone signed in, as the API serves it.
		id, err := strconv.ParseInt(query.Get("deployment_id"), 10, 64)
		if err != nil {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		if _, err := q.GetDeployment(r.Context(), id); err != nil {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		build = id
	case "stats":
		id, err := strconv.ParseInt(query.Get("server_id"), 10, 64)
		if err != nil {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		if _, err := q.GetServer(r.Context(), id); err != nil {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		statsServer = id
	case "logs":
		grant, ok := h.Grants.Verify(query.Get("grant"), userID)
		if !ok || len(grant) < 2 || grant[0] != "logs" || len(grant)-1 > MaxPlacements {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		var ids []int64
		for _, s := range grant[1:] {
			id, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			ids = append(ids, id)
		}
		rows, err := q.ListPlacementsByIDs(r.Context(), ids)
		if err != nil || len(rows) == 0 {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		for _, p := range rows {
			placements = append(placements, Placement{ID: p.ID, ServerID: p.ServerID, ContainerID: p.ContainerID})
		}
	case "traffic":
		grant, ok := h.Grants.Verify(query.Get("grant"), userID)
		if !ok || len(grant) != 2 || grant[0] != "traffic" {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		subject = grant[1]
		var err error
		if proxies, err = h.Proxies(r.Context(), subject); err != nil || len(proxies) == 0 {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
	default:
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	ws, err := websocket.Accept(w, r, nil) // the Origin must be this host
	if err != nil {
		return
	}
	ws.SetReadLimit(viewerReadMax)
	c := newConn()
	h.mu.Lock()
	h.readers[c] = reader{user: userID, session: sessionID}
	switch {
	case refresh:
		add(h.pages, 0, c)
	case build != 0:
		add(h.builds, build, c)
	case statsServer != 0:
		add(h.stats, statsServer, c)
	case subject != "":
		add(h.traffic, subject, c)
	default:
		for _, p := range placements {
			add(h.logs, p.ID, c)
		}
	}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.readers, c)
		if refresh {
			remove(h.pages, 0, c)
		}
		if build != 0 {
			remove(h.builds, build, c)
		}
		remove(h.stats, statsServer, c)
		remove(h.traffic, subject, c)
		for _, p := range placements {
			remove(h.logs, p.ID, c)
		}
		h.mu.Unlock()
		c.close()
		ws.CloseNow()
	}()

	renew := func(backlog int) {
		switch {
		case refresh, build != 0:
		case statsServer != 0:
			h.Watch(statsServer)
		case subject != "":
			h.WatchTraffic(subject, proxies)
			for _, p := range proxies {
				h.Tail(p, 0) // live only: traffic drops history
			}
		default:
			for _, p := range placements {
				h.Tail(p, backlog)
			}
		}
	}
	c.send(encode(map[string]any{"type": "confirm"}))
	renew(Backlog)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		<-c.closed
		cancel()
	}()
	go h.writeLoop(ctx, ws, c, false)

	var mu sync.Mutex
	heard := h.now()
	go func() {
		t := time.NewTicker(RenewEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				mu.Lock()
				quiet := h.now().Sub(heard) >= Silence
				mu.Unlock()
				if !quiet {
					renew(0)
				}
				pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
				_ = ws.Ping(pctx)
				pcancel()
			}
		}
	}()
	for {
		_, msg, err := ws.Read(ctx)
		if err != nil {
			return
		}
		if string(msg) == "renew" {
			mu.Lock()
			heard = h.now()
			mu.Unlock()
		}
	}
}

// Proxies are Torii on each server an app is placed on or assigned
// to, or for the fleet, on every server: the first MaxPlacements of them.
func (h *Hub) Proxies(ctx context.Context, subject string) ([]Placement, error) {
	q := db.New(h.Store.ReadDB())
	var out []Placement
	if subject == Fleet {
		rows, err := q.ListProxies(ctx)
		for _, p := range rows {
			out = append(out, Placement{ID: p.ID, ServerID: p.ServerID, ContainerID: p.ContainerID})
		}
		return out, err
	}
	id, err := strconv.ParseInt(subject, 10, 64)
	if err != nil {
		return nil, nil
	}
	rows, err := q.ListProxiesOfService(ctx, nullID(id))
	for _, p := range rows {
		out = append(out, Placement{ID: p.ID, ServerID: p.ServerID, ContainerID: p.ContainerID})
	}
	return slices.Clip(out), err
}
