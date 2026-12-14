package telemetry

// The batch id in `X-Meridian-Batch` makes a retry a no-op.

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/agents"
	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/servers"
)

const (
	retryDown    = 10
	retryUnknown = 15
)

// refusal is a status, and the seconds to wait before a retry (0 for none).
type refusal struct {
	Status     int
	RetryAfter int64
}

func refused(status int) *refusal {
	return &refusal{Status: status}
}

func retryIn(secs int64) *refusal {
	return &refusal{Status: http.StatusServiceUnavailable, RetryAfter: secs}
}

func failed(what string, err error) *refusal {
	slog.Error(what, "error", err.Error())
	return refused(http.StatusInternalServerError)
}

func (r *refusal) write(w http.ResponseWriter) {
	if r.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.FormatInt(r.RetryAfter, 10))
	}
	w.WriteHeader(r.Status)
}

// receive takes one batch of an agent's rows for one table.
func receive(s *Handler, resolver *resolver, w http.ResponseWriter, r *http.Request) error {
	skipped, refusal := take(s, resolver, r)
	if refusal != nil {
		refusal.write(w)
		return nil
	}
	if skipped > 0 {
		w.Header().Set(proto.SkippedHeader, strconv.Itoa(skipped))
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func take(s *Handler, resolver *resolver, r *http.Request) (int, *refusal) {
	ctx := r.Context()
	bearer, ok := servers.Bearer(r.Header)
	if !ok {
		return 0, refused(http.StatusUnauthorized)
	}
	token, err := agents.Find(ctx, s.Store.Read(), bearer)
	if err != nil {
		return 0, failed("telemetry token check failed", err)
	}
	if token == nil {
		return 0, refused(http.StatusUnauthorized)
	}
	machine := strings.TrimSpace(r.Header.Get(proto.MachineHeader))
	server, refusal, err := serverFor(ctx, s, token, machine)
	if err != nil {
		return 0, failed("telemetry server lookup failed", err)
	}
	if refusal != nil {
		return 0, refusal
	}

	if !s.Clickhouse.Ready() {
		return 0, retryIn(retryDown)
	}
	table, err := proto.ParseTable(r.URL.Query().Get("table"))
	if err != nil {
		return 0, refused(http.StatusBadRequest)
	}
	batch := r.Header.Get(proto.BatchHeader)
	if !batchID(batch) {
		return 0, refused(http.StatusBadRequest)
	}

	body, refusal := readBody(r)
	if refusal != nil {
		return 0, refusal
	}

	convert := &convert{
		Server:   server,
		Store:    s.Store,
		Resolver: resolver,
		World:    s.World.Now(),
	}
	var converted converted
	switch table {
	case proto.TableHostMetrics:
		converted = convert.Hosts(body)
	case proto.TableContainerMetrics:
		converted, err = convert.Containers(ctx, body)
	case proto.TableLogs:
		converted, err = convert.Logs(ctx, body)
	default:
		converted, err = convert.Requests(ctx, body)
	}
	if err != nil {
		return 0, failed("telemetry rows failed", err)
	}
	if converted.Skipped > 0 {
		slog.Debug("telemetry rows skipped", "table", table.String(), "rows", converted.Skipped)
	}
	if len(converted.Rows) > 0 {
		dedup := table.String() + ":" + server.String() + ":" + batch
		if err := s.Clickhouse.Insert(ctx, table, dedup, converted.Rows); err != nil {
			return 0, insertFailed(table, err)
		}
	}
	return converted.Skipped, nil
}

// serverFor is the server the token belongs to, or a refusal when it has none here.
func serverFor(ctx context.Context, s *Handler, token *agents.Token, machine string) (uuid.UUID, *refusal, error) {
	if token.ServerID == nil {
		return uuid.Nil, retryIn(retryUnknown), nil
	}
	server, err := servers.Get(ctx, s.Store.Read(), *token.ServerID)
	if err != nil {
		return uuid.Nil, nil, err
	}
	if server == nil {
		return uuid.Nil, retryIn(retryUnknown), nil
	}
	// Not retried: the token's server is gone or is another machine.
	otherMachine := server.MachineID != nil && *server.MachineID != machine
	if server.DeletedAt != nil || otherMachine {
		return uuid.Nil, refused(http.StatusConflict), nil
	}
	return server.ID, nil, nil
}

func insertFailed(table proto.Table, err error) *refusal {
	if errors.Is(err, clickhouse.ErrUnavailable) {
		return retryIn(retryDown)
	}
	if clickhouse.IsRefused(err) {
		// ClickHouse refused the rows: retrying can't help, so the agent drops the batch.
		slog.Warn("telemetry rows refused", "table", table.String(), "error", err.Error())
		return refused(http.StatusBadRequest)
	}
	slog.Warn("telemetry insert failed", "table", table.String(), "error", err.Error())
	return retryIn(retryDown)
}

func readBody(r *http.Request) ([]byte, *refusal) {
	tooLarge := refused(http.StatusRequestEntityTooLarge)
	raw, err := httpapi.ReadBody(r, proto.MaxTelemetryBytes)
	if errors.Is(err, httpapi.ErrTooLarge) {
		return nil, tooLarge
	}
	if err != nil {
		return nil, refused(http.StatusBadRequest)
	}
	unpacker, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, refused(http.StatusBadRequest)
	}
	// One gzip member, as the agents send.
	unpacker.Multistream(false)
	unpacked, err := io.ReadAll(io.LimitReader(unpacker, proto.MaxTelemetryBytes+1))
	if err != nil {
		return nil, refused(http.StatusBadRequest)
	}
	if len(unpacked) > proto.MaxTelemetryBytes {
		return nil, tooLarge
	}
	return unpacked, nil
}

func batchID(id string) bool {
	if id == "" || len(id) > proto.MaxBatchIDBytes {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
