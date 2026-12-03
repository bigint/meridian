package telemetry

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/clickhouse"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	// MaxBody is the most a request may carry, compressed or not.
	MaxBody = 8 << 20
	// NodeRate is how many decompressed bytes a node may send per second.
	NodeRate = 5 << 20

	maxBatchID = 64
)

// NewHandler is POST /agent/telemetry?table=<t>: a node's gzipped NDJSON
// batch, stamped with the node's ID and inserted into ClickHouse. The batch ID
// in X-Meridian-Batch makes a retry a no-op.
func NewHandler(st *store.Store, ch *clickhouse.Client, log *slog.Logger) http.Handler {
	return &handler{st: st, ch: ch, log: log, resolve: NewResolver(st), buckets: map[int64]*bucket{}, now: time.Now}
}

type handler struct {
	st      *store.Store
	ch      *clickhouse.Client
	log     *slog.Logger
	resolve *Resolver
	now     func() time.Time

	mu      sync.Mutex
	buckets map[int64]*bucket
}

// bucket is a node's token bucket of bytes.
type bucket struct {
	tokens float64
	at     time.Time
}

// take removes n bytes, or says how long until there would be room.
func (h *handler) take(server int64, n int) (time.Duration, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	b := h.buckets[server]
	if b == nil {
		b = &bucket{tokens: MaxBody, at: now}
		h.buckets[server] = b
		if len(h.buckets) > 10000 {
			for k, v := range h.buckets {
				if now.Sub(v.at) > time.Minute {
					delete(h.buckets, k)
				}
			}
		}
	}
	b.tokens = min(float64(MaxBody), b.tokens+now.Sub(b.at).Seconds()*NodeRate)
	b.at = now
	if b.tokens < float64(n) {
		wait := time.Duration((float64(n) - b.tokens) / NodeRate * float64(time.Second))
		return wait, false
	}
	b.tokens -= float64(n)
	return 0, true
}

// charge takes n bytes from the node's budget, or answers 429 and says no.
func (h *handler) charge(w http.ResponseWriter, server int64, n int) bool {
	if n <= 0 {
		return true
	}
	wait, ok := h.take(server, n)
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(max(int(wait.Seconds())+1, 1)))
		w.WriteHeader(http.StatusTooManyRequests)
	}
	return ok
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	scheme, value, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	token, ok, err := agents.Find(r.Context(), db.New(h.st.ReadDB()), strings.TrimSpace(value))
	if err != nil {
		h.log.Error("telemetry token check failed", "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	server, status, err := h.serverFor(r.Context(), token, strings.TrimSpace(r.Header.Get("X-Meridian-Machine")))
	if err != nil {
		h.log.Error("telemetry server lookup failed", "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	switch status {
	case http.StatusServiceUnavailable:
		// No server is known for this sender yet: the next snapshot
		// registers it, so the agent keeps the batch.
		w.Header().Set("Retry-After", "15")
		writeJSON(w, status, map[string]string{"code": "E_SERVER_UNKNOWN"})
		return
	case http.StatusForbidden:
		writeJSON(w, status, map[string]string{"code": "E_WRONG_SERVER"})
		return
	}

	switch {
	case !h.ch.Connected():
		writeJSON(w, http.StatusConflict, map[string]string{"code": "E_HISTORY_OFF"})
		return
	case !h.ch.Ready():
		w.Header().Set("Retry-After", "10")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "E_HISTORY_UNAVAILABLE"})
		return
	}

	table := r.URL.Query().Get("table")
	conv, ok := converters[table]
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "E_BAD_TABLE"})
		return
	}
	batch := r.Header.Get("X-Meridian-Batch")
	if batch == "" || len(batch) > maxBatchID || !token32(batch) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "E_BAD_BATCH"})
		return
	}

	// What the request says it carries is charged before any of it is read,
	// and the rest once it is unpacked.
	declared := int(min(max(r.ContentLength, 0), MaxBody))
	if !h.charge(w, server, declared) {
		return
	}
	body, err := readBody(r)
	switch {
	case errors.Is(err, errTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"code": "E_TOO_LARGE"})
		return
	case err != nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "E_BAD_BODY"})
		return
	}
	if !h.charge(w, server, len(body)-declared) {
		return
	}

	var out bytes.Buffer
	skipped, err := conv(r.Context(), h, server, body, &out)
	if err != nil {
		if errors.Is(err, errNotNDJSON) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"code": "E_BAD_BODY"})
			return
		}
		h.log.Error("telemetry rows failed", "table", table, "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if skipped > 0 {
		w.Header().Set("X-Meridian-Skipped", strconv.Itoa(skipped))
		h.log.Debug("telemetry rows skipped", "table", table, "rows", skipped)
	}
	if out.Len() > 0 {
		dedup := table + ":" + strconv.FormatInt(server, 10) + ":" + batch
		if err := h.ch.Insert(r.Context(), table, dedup, &out); err != nil {
			h.insertFailed(w, table, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// serverFor is the server a request's rows belong to: the token's own, else,
// for a fleet token, the server with the machine ID the agent sent. It answers
// 503 while there is none yet and 403 for a machine that is another
// server's.
func (h *handler) serverFor(ctx context.Context, token db.AgentToken, machine string) (int64, int, error) {
	q := db.New(h.st.ReadDB())
	if token.ServerID.Valid {
		srv, err := q.GetServer(ctx, token.ServerID.Int64)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, http.StatusServiceUnavailable, nil
		}
		if err != nil {
			return 0, 0, err
		}
		if srv.DeletedAt.Valid || (machine != "" && srv.MachineID.Valid && srv.MachineID.String != machine) {
			return 0, http.StatusForbidden, nil
		}
		return srv.ID, 0, nil
	}
	if !token.Fleet || machine == "" || len(machine) > 128 {
		// An ordinary token the first snapshot hasn't bound yet.
		return 0, http.StatusServiceUnavailable, nil
	}
	srv, err := q.GetServerByMachineID(ctx, sql.NullString{String: machine, Valid: true})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, http.StatusServiceUnavailable, nil
	}
	if err != nil {
		return 0, 0, err
	}
	if srv.DeletedAt.Valid {
		return 0, http.StatusForbidden, nil
	}
	n, err := q.CountActiveTokensForServer(ctx, sql.NullInt64{Int64: srv.ID, Valid: true})
	if err != nil {
		return 0, 0, err
	}
	if n > 0 {
		return 0, http.StatusForbidden, nil // it has a token of its own
	}
	return srv.ID, 0, nil
}

func (h *handler) insertFailed(w http.ResponseWriter, table string, err error) {
	switch {
	case errors.Is(err, clickhouse.ErrNotConnected):
		writeJSON(w, http.StatusConflict, map[string]string{"code": "E_HISTORY_OFF"})
	case errors.Is(err, clickhouse.ErrUnavailable):
		w.Header().Set("Retry-After", "10")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "E_HISTORY_UNAVAILABLE"})
	case refused(err):
		// ClickHouse took the request and refused its data: retrying can't
		// help, so the agent drops the batch.
		h.log.Warn("telemetry rows refused", "table", table, "error", err)
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "E_BAD_BODY"})
	default:
		// ClickHouse didn't answer: the agent retries.
		h.log.Warn("telemetry insert failed", "table", table, "error", err)
		w.Header().Set("Retry-After", "10")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "E_HISTORY_UNAVAILABLE"})
	}
}

var errTooLarge = errors.New("body too large")

// readBody is the request's body, decompressed, at most MaxBody of it.
func readBody(r *http.Request) ([]byte, error) {
	var src io.Reader = http.MaxBytesReader(nil, r.Body, MaxBody)
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip") {
		zr, err := gzip.NewReader(src)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		src = zr
	}
	body, err := io.ReadAll(io.LimitReader(src, MaxBody+1))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) || len(body) > MaxBody {
		return nil, errTooLarge
	}
	return body, err
}

// refused says ClickHouse answered 400, which is about the rows and not about
// the connection (the client wraps every other failure as unavailable or as
// another status).
func refused(err error) bool { return refusedRe.MatchString(err.Error()) }

var refusedRe = regexp.MustCompile(`^clickhouse: status 400\b`)

// token32 says s is a batch ID: letters, digits, dashes and underscores.
func token32(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// converter turns a batch of one table's rows into ClickHouse's rows, and
// says how many rows it skipped as invalid.
type converter func(ctx context.Context, h *handler, server int64, body []byte, out *bytes.Buffer) (int, error)

var converters = map[string]converter{
	clickhouse.TableHostMetrics:      convertHost,
	clickhouse.TableContainerMetrics: convertContainers,
	clickhouse.TableLogs:             convertLogs,
	clickhouse.TableHTTP:             convertHTTP,
}

// errNotNDJSON is a body none of whose lines is a row, with at least one not
// JSON at all.
var errNotNDJSON = errors.New("the body isn't NDJSON")

// each decodes body's NDJSON lines into T and calls fn with each row. A line
// that isn't a valid row is skipped and counted; fn returns errBadRow to skip
// one too, and any other error stops the batch.
func each[T any](body []byte, fn func(*T) error) (int, error) {
	skipped, good, garbage := 0, 0, 0
	for len(body) > 0 {
		line, rest, _ := bytes.Cut(body, []byte("\n"))
		body = rest
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var row T
		if err := json.Unmarshal(line, &row); err != nil {
			if !json.Valid(line) {
				garbage++
			}
			skipped++
			continue
		}
		if err := fn(&row); errors.Is(err, errBadRow) {
			skipped++
			continue
		} else if err != nil {
			return skipped, err
		}
		good++
	}
	if good == 0 && garbage > 0 {
		return skipped, errNotNDJSON
	}
	return skipped, nil
}

func emit(out *bytes.Buffer, v any) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// ids is the project and deployment a row is filed under. The agent reads
// its ids from container labels, which anything on the node can set, so only
// the service is taken from it: the project is the one the service belongs to
// in the store, and a deployment that isn't that service's is dropped to 0. A
// row with no service has no project, and a row whose service doesn't exist is
// errBadRow.
func (h *handler) ids(ctx context.Context, service, deployment int64) (int64, int64, error) {
	if service <= 0 {
		return 0, 0, nil
	}
	project, err := h.resolve.Project(ctx, service)
	if err != nil {
		return 0, 0, err
	}
	if project == 0 {
		return 0, 0, errBadRow
	}
	if deployment > 0 {
		_, of, err := h.resolve.Deployment(ctx, deployment)
		if err != nil {
			return 0, 0, err
		}
		if of != service {
			deployment = 0
		}
	} else {
		deployment = 0
	}
	return project, deployment, nil
}

// valid says a row has a ts ClickHouse's DateTime can hold.
func (t *ts) valid() bool { return t != nil && t.Year() >= 1970 && t.Year() <= 2105 }

func convertHost(_ context.Context, _ *handler, server int64, body []byte, out *bytes.Buffer) (int, error) {
	return each(body, func(in *hostIn) error {
		if !in.TS.valid() {
			return errBadRow
		}
		return emit(out, hostOut{TS: in.TS.sec(), ServerID: server, CPUCores: in.CPUCores, Cores: in.Cores,
			MemUsed: in.MemUsed, MemTotal: in.MemTotal, Load1: in.Load1, DiskUsed: in.DiskUsed,
			DiskTotal: in.DiskTotal, NetRx: in.NetRx, NetTx: in.NetTx})
	})
}

func convertContainers(ctx context.Context, h *handler, server int64, body []byte, out *bytes.Buffer) (int, error) {
	return each(body, func(in *containerIn) error {
		if !in.TS.valid() {
			return errBadRow
		}
		project, deployment, err := h.ids(ctx, in.Service, in.Deployment)
		if err != nil {
			return err
		}
		return emit(out, containerOut{TS: in.TS.sec(), ServerID: server, ProjectID: project, ServiceID: max(in.Service, 0),
			DeploymentID: deployment, Replica: replica(in.Container), CPUCores: in.CPUCores, CPULimit: in.CPULimit,
			MemUsed: in.MemUsed, MemLimit: in.MemLimit, NetRx: in.NetRx, NetTx: in.NetTx,
			DiskRead: in.DiskRead, DiskWrite: in.DiskWrite})
	})
}

func convertLogs(ctx context.Context, h *handler, server int64, body []byte, out *bytes.Buffer) (int, error) {
	return each(body, func(in *logIn) error {
		if !in.TS.valid() {
			return errBadRow
		}
		project, deployment, err := h.ids(ctx, in.Service, in.Deployment)
		if err != nil {
			return err
		}
		msg := clip(in.Message, maxMessage)
		stream := clip(in.Stream, 16)
		level, attrs := Level(msg, stream)
		if attrs == nil {
			attrs = map[string]string{}
		}
		return emit(out, logOut{TS: in.TS.nano(), ServerID: server, ProjectID: project, ServiceID: max(in.Service, 0),
			DeploymentID: deployment, Replica: replica(in.Container), Stream: stream, Level: level,
			Message: msg, Attributes: attrs})
	})
}

func convertHTTP(ctx context.Context, h *handler, server int64, body []byte, out *bytes.Buffer) (int, error) {
	return each(body, func(in *httpIn) error {
		if !in.TS.valid() {
			return errBadRow
		}
		project, deployment, err := h.ids(ctx, in.Service, in.Deployment)
		if err != nil {
			return err
		}
		return emit(out, httpOut{TS: in.TS.milli(), ServerID: server, ProjectID: project, ServiceID: max(in.Service, 0),
			DeploymentID: deployment, Replica: replica(in.Container), Method: clip(in.Method, 16),
			Host: clip(in.Host, maxShort), Path: clip(in.Path, maxPath), Query: clip(in.Query, maxPath),
			Status: in.Status, DurationUS: in.DurationUS, RxBytes: in.RxBytes, TxBytes: in.TxBytes,
			ClientIP: clip(in.ClientIP, 64), Country: clip(in.Country, 8), UserAgent: clip(in.UserAgent, maxUserAgent),
			Proto: clip(in.Proto, 16), CFRay: clip(in.CFRay, 64)})
	})
}
