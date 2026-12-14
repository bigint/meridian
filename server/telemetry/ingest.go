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
	"github.com/bigint/meridian/server/servers"
)

const (
	retryDown    = 10
	retryUnknown = 15
)

// refusal is a status, and the seconds to wait before a retry.
type refusal struct {
	Status     int
	RetryAfter *int64
}

func refused(status int) *refusal {
	return &refusal{Status: status}
}

func badBody() *refusal {
	return refused(http.StatusBadRequest)
}

func unavailable() *refusal {
	secs := int64(retryDown)
	return &refusal{Status: http.StatusServiceUnavailable, RetryAfter: &secs}
}

func failed(what string, err error) *refusal {
	slog.Error(what, "error", err.Error())
	return refused(http.StatusInternalServerError)
}

func (r *refusal) write(w http.ResponseWriter) {
	if r.RetryAfter != nil {
		w.Header().Set("Retry-After", strconv.FormatInt(*r.RetryAfter, 10))
	}
	w.WriteHeader(r.Status)
}

// receive takes one batch of an agent's rows for one table.
func receive(s *Handler, resolver *resolver, w http.ResponseWriter, r *http.Request) error {
	skipped, refusal := take(r.Context(), s, resolver, r)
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

func take(ctx context.Context, s *Handler, resolver *resolver, r *http.Request) (int, *refusal) {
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
	machine := strings.TrimSpace(header(r.Header, proto.MachineHeader))
	server, refusal, err := serverFor(ctx, s, token, machine)
	if err != nil {
		return 0, failed("telemetry server lookup failed", err)
	}
	if refusal != nil {
		return 0, refusal
	}

	if !s.Clickhouse.Ready() {
		return 0, unavailable()
	}
	table, err := proto.ParseTable(r.URL.Query().Get("table"))
	if err != nil {
		return 0, refused(http.StatusBadRequest)
	}
	batch := header(r.Header, proto.BatchHeader)
	if !batchID(batch) {
		return 0, refused(http.StatusBadRequest)
	}

	body, refusal := readBody(r.Body)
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
		converted, err = convert.Hosts(body)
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
	unknown := func() *refusal {
		secs := int64(retryUnknown)
		return &refusal{Status: http.StatusServiceUnavailable, RetryAfter: &secs}
	}
	if token.ServerID == nil {
		return uuid.Nil, unknown(), nil
	}
	server, err := servers.Get(ctx, s.Store.Read(), *token.ServerID)
	if err != nil {
		return uuid.Nil, nil, err
	}
	if server == nil {
		return uuid.Nil, unknown(), nil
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
		return unavailable()
	}
	if clickhouse.IsRefused(err) {
		// ClickHouse refused the rows: retrying can't help, so the agent drops the batch.
		slog.Warn("telemetry rows refused", "table", table.String(), "error", err.Error())
		return badBody()
	}
	slog.Warn("telemetry insert failed", "table", table.String(), "error", err.Error())
	return unavailable()
}

func readBody(body io.Reader) ([]byte, *refusal) {
	tooLarge := refused(http.StatusRequestEntityTooLarge)
	raw, err := io.ReadAll(io.LimitReader(body, proto.MaxTelemetryBytes+1))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, tooLarge
		}
		return nil, badBody()
	}
	if len(raw) > proto.MaxTelemetryBytes {
		return nil, tooLarge
	}
	unpacker, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, badBody()
	}
	// One gzip member, as the agents send.
	unpacker.Multistream(false)
	unpacked, err := io.ReadAll(io.LimitReader(unpacker, proto.MaxTelemetryBytes+1))
	if err != nil {
		return nil, badBody()
	}
	if len(unpacked) > proto.MaxTelemetryBytes {
		return nil, tooLarge
	}
	return unpacked, nil
}

// header is a header's text; one with other than visible ASCII is none.
func header(headers http.Header, name string) string {
	value := headers.Get(name)
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c != '\t' && (c < 0x20 || c > 0x7e) {
			return ""
		}
	}
	return value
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
