package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	// PerSender is how many snapshots one token, or one machine on a fleet
	// token, may send in a RateWindow.
	PerSender = 120
	// FleetCeiling is how many a fleet token may send in a RateWindow in all:
	// 3,000 servers at the default 15 seconds.
	FleetCeiling = 12000
	// RateWindow is the rate limits' window, and the Retry-After they answer.
	RateWindow = time.Minute
	// QueueSize is how many snapshots may wait to be applied. Past it the
	// endpoint answers 429, so a burst never blocks requests or grows memory.
	QueueSize = 4000
	// queueRetryAfter is what a full queue tells the agent to wait.
	queueRetryAfter = 15 * time.Second
)

type job struct {
	snap    *Snapshot
	tokenID int64
}

// Ingest is the endpoint and its queue.
type Ingest struct {
	Service *Service
	Log     *slog.Logger
	Now     func() time.Time
	// Changed, when set, is told that a snapshot changed what the pages show.
	Changed func()

	queue   chan job
	limiter *windows
	once    sync.Once
}

func (in *Ingest) init() {
	in.once.Do(func() {
		in.queue = make(chan job, QueueSize)
		in.limiter = &windows{counts: map[string]*window{}}
		if in.Log == nil {
			in.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
		}
	})
}

func (in *Ingest) now() time.Time {
	if in.Now != nil {
		return in.Now()
	}
	return time.Now()
}

// Run applies queued snapshots, one write transaction each, until ctx ends.
func (in *Ingest) Run(ctx context.Context) {
	in.init()
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-in.queue:
			in.apply(ctx, j)
		}
	}
}

func (in *Ingest) apply(ctx context.Context, j job) {
	defer func() {
		if r := recover(); r != nil {
			in.Log.Error("snapshot panicked", "machine_id", j.snap.MachineID, "panic", r)
		}
	}()
	changed, err := in.Service.Apply(ctx, j.snap, j.tokenID)
	if changed && in.Changed != nil {
		in.Changed()
	}
	if err != nil {
		var rejected *Rejected
		if errors.As(err, &rejected) {
			in.Log.Info("snapshot rejected", "machine_id", j.snap.MachineID, "reason", rejected.Reason)
			return
		}
		if ctx.Err() == nil {
			in.Log.Error("snapshot failed", "machine_id", j.snap.MachineID, "error", err)
		}
	}
}

// Pending is how many snapshots wait to be applied.
func (in *Ingest) Pending() int {
	in.init()
	return len(in.queue)
}

// ServeHTTP is POST /agent/snapshots: validate, enqueue, answer 202, fast.
func (in *Ingest) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	in.init()
	if r.ContentLength > MaxBytes {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}

	token, ok, err := in.authenticate(r)
	if err != nil {
		in.Log.Error("snapshot token check failed", "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBytes+1))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(body) > MaxBytes {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	snap, parseErr := Parse(body)

	now := in.now()
	sender := strconv.FormatInt(token.ID, 10)
	if token.Fleet {
		machine := ""
		if snap != nil {
			machine = snap.MachineID
		}
		sender += ":" + machine
	}
	if !in.limiter.allow("sender:"+sender, PerSender, now) ||
		(token.Fleet && !in.limiter.allow("fleet:"+strconv.FormatInt(token.ID, 10), FleetCeiling, now)) {
		tooMany(w, RateWindow)
		return
	}

	if parseErr != nil {
		writeErrors(w, http.StatusBadRequest, []string{NotJSON})
		return
	}
	errs := snap.Errors()
	if len(errs) == 0 {
		tokenErrs, err := in.Service.Check(r.Context(), snap, token)
		if err != nil {
			in.Log.Error("snapshot check failed", "error", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		errs = tokenErrs
	}
	if len(errs) > 0 {
		writeErrors(w, http.StatusUnprocessableEntity, errs)
		return
	}

	select {
	case in.queue <- job{snap: snap, tokenID: token.ID}:
		w.WriteHeader(http.StatusAccepted)
	default:
		in.Log.Warn("snapshot queue full", "pending", len(in.queue))
		tooMany(w, queueRetryAfter)
	}
}

func (in *Ingest) authenticate(r *http.Request) (db.AgentToken, bool, error) {
	scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") && !strings.EqualFold(scheme, "Token") {
		return db.AgentToken{}, false, nil
	}
	value = strings.TrimSpace(value)
	// v0.1 also took `Token token="…"`, which agents may still send.
	value = strings.TrimSuffix(strings.TrimPrefix(value, `token="`), `"`)
	return agents.Find(r.Context(), db.New(in.Service.Store.ReadDB()), value)
}

func tooMany(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())))
	w.WriteHeader(http.StatusTooManyRequests)
}

func writeErrors(w http.ResponseWriter, status int, errs []string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string][]string{"errors": errs})
}

// windows counts requests per key in fixed windows, as v0.1's rate limit
// did with its cache: the first request starts a window of RateWindow.
type windows struct {
	mu     sync.Mutex
	counts map[string]*window
	swept  time.Time
}

type window struct {
	start time.Time
	count int
}

func (ws *windows) allow(key string, limit int, now time.Time) bool {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if now.Sub(ws.swept) > RateWindow {
		for k, w := range ws.counts {
			if now.Sub(w.start) >= RateWindow {
				delete(ws.counts, k)
			}
		}
		ws.swept = now
	}
	w, ok := ws.counts[key]
	if !ok || now.Sub(w.start) >= RateWindow {
		w = &window{start: now}
		ws.counts[key] = w
	}
	if w.count >= limit {
		return false
	}
	w.count++
	return true
}
