package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/bigint/meridian/server/internal/clickhouse"
	"github.com/bigint/meridian/server/internal/observability"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// The retention bounds, in days, and the defaults.
const (
	minRetentionDays   = 1
	maxRetentionDays   = 365
	defaultEventDays   = 14
	defaultMetricsDays = 90
	defaultHistoryDB   = "meridian"
	deleteDataConfirm  = "meridian"
)

// observabilityRow is the settings row, or the defaults without one.
func (s *server) observabilityRow(ctx context.Context) (db.Observability, error) {
	row, err := db.New(s.Store.ReadDB()).GetObservability(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return db.Observability{ID: 1, EventDays: defaultEventDays, MetricsDays: defaultMetricsDays}, nil
	}
	return row, err
}

func (s *server) historyRetention(ctx context.Context) (clickhouse.Retention, error) {
	row, err := s.observabilityRow(ctx)
	if err != nil {
		return clickhouse.Retention{}, err
	}
	return clickhouse.Retention{EventDays: int(row.EventDays), MetricsDays: int(row.MetricsDays)}, nil
}

// observability is the Settings → Observability page's state. ClickHouse's
// health, version and tables are only read while it is connected and ready.
func (s *server) observability(ctx context.Context) (Observability, error) {
	row, err := s.observabilityRow(ctx)
	if err != nil {
		return Observability{}, err
	}
	out := Observability{
		EventDays: int(row.EventDays), MetricsDays: int(row.MetricsDays),
		Tables: []ObservabilityTable{}, Servers: []CollectServer{},
	}
	if row.ClickhouseUrl.Valid && row.ClickhouseUrl.String != "" {
		out.Url, out.User, out.Database = nullString(row.ClickhouseUrl), nullString(row.ClickhouseUser), nullString(row.ClickhouseDatabase)
		out.ConnectedAt = nullTime(row.ConnectedAt)
	}
	out.Connected = s.History.Connected()
	if out.Connected && s.History.Ready() {
		stats, version, err := s.History.Stats(ctx)
		switch {
		case err == nil:
			out.Ready, out.Version = true, version
			for _, t := range stats {
				ot := ObservabilityTable{Table: t.Table, Rows: int64(t.Rows), Bytes: int64(t.Bytes)}
				if !t.Oldest.IsZero() {
					oldest := t.Oldest.UTC()
					ot.Oldest = &oldest
				}
				out.Tables = append(out.Tables, ot)
			}
		case errors.Is(err, clickhouse.ErrUnavailable) || errors.Is(err, clickhouse.ErrNotConnected) || !s.History.Ready():
			// Down meanwhile: the page says so.
		default:
			s.Log.Warn("read ClickHouse's tables", "error", err)
		}
	}
	servers, err := db.New(s.Store.ReadDB()).ListLiveServers(ctx)
	if err != nil {
		return Observability{}, err
	}
	for _, srv := range servers {
		cs := CollectServer{ServerId: srv.ID, Name: srv.Name, ReportedAt: nullTime(srv.CollectReportedAt), Sources: map[string]CollectSource{}}
		if srv.CollectHealth.Valid && srv.CollectHealth.String != "" {
			var health map[string]struct {
				LastBatchAt   *time.Time `json:"last_batch_at"`
				RowsDropped1h int64      `json:"rows_dropped_1h"`
				LastError     string     `json:"last_error"`
			}
			if err := json.Unmarshal([]byte(srv.CollectHealth.String), &health); err != nil {
				s.Log.Warn("read a server's collection health", "server_id", srv.ID, "error", err)
			}
			for source, h := range health {
				src := CollectSource{RowsDropped1h: h.RowsDropped1h, LastError: optional(h.LastError)}
				if h.LastBatchAt != nil {
					at := h.LastBatchAt.UTC()
					src.LastBatchAt = &at
				}
				cs.Sources[source] = src
			}
		}
		out.Servers = append(out.Servers, cs)
	}
	return out, nil
}

func (s *server) GetObservability(ctx context.Context, _ GetObservabilityRequestObject) (GetObservabilityResponseObject, error) {
	out, err := s.observability(ctx)
	if err != nil {
		return nil, err
	}
	return GetObservability200JSONResponse(out), nil
}

// UpdateObservability saves retention, and applies it while connected. A
// connection that is down gets it when it comes back.
func (s *server) UpdateObservability(ctx context.Context, req UpdateObservabilityRequestObject) (UpdateObservabilityResponseObject, error) {
	user, _ := UserFrom(ctx)
	var in ObservabilityRetention
	if req.Body != nil {
		in = *req.Body
	}
	errs := map[string][]string{}
	for name, days := range map[string]int{"event_days": in.EventDays, "metrics_days": in.MetricsDays} {
		if days < minRetentionDays || days > maxRetentionDays {
			errs[name] = []string{fmt.Sprintf("must be %d–%d days", minRetentionDays, maxRetentionDays)}
		}
	}
	if len(errs) > 0 {
		return UpdateObservability422JSONResponse{Errors: errs}, nil
	}
	if err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		return db.New(tx).PutObservability(ctx, db.PutObservabilityParams{
			EventDays: int64(in.EventDays), MetricsDays: int64(in.MetricsDays),
			UpdatedAt: store.NullTime{Time: store.Time{Time: s.clock()}, Valid: true},
		})
	}); err != nil {
		return nil, err
	}
	if s.History.Ready() {
		err := s.History.ApplyRetention(ctx, clickhouse.Retention{EventDays: in.EventDays, MetricsDays: in.MetricsDays})
		if err != nil && !errors.Is(err, clickhouse.ErrUnavailable) && !errors.Is(err, clickhouse.ErrNotConnected) {
			s.Log.Warn("apply retention", "error", err)
		}
	}
	summary := fmt.Sprintf("Kept events %d days and metrics %d days", in.EventDays, in.MetricsDays)
	if err := s.record(ctx, user.ID, "observability.updated", summary); err != nil {
		return nil, err
	}
	return UpdateObservability204Response{}, nil
}

// connectMu serializes connecting and disconnecting history.
var connectMu sync.Mutex

func connectError(field, message string) ConnectObservability422JSONResponse {
	return ConnectObservability422JSONResponse{Errors: map[string][]string{field: {message}}}
}

// sameOrigin is whether raw has u's scheme, host and port, a missing port
// read as the scheme's default.
func sameOrigin(raw string, u *url.URL) bool {
	v, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return strings.EqualFold(v.Scheme, u.Scheme) && strings.EqualFold(v.Hostname(), u.Hostname()) && portOf(v) == portOf(u)
}

func portOf(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

// ConnectObservability tests a ClickHouse login, prepares the database and
// keeps it: from then on agents collect and history is kept there. A blank
// password keeps the saved one when the URL has the same scheme, host and
// port.
func (s *server) ConnectObservability(ctx context.Context, req ConnectObservabilityRequestObject) (ConnectObservabilityResponseObject, error) {
	user, _ := UserFrom(ctx)
	var in ClickHouseConnectionInput
	if req.Body != nil {
		in = *req.Body
	}
	conn := clickhouse.Conn{
		URL: strings.TrimSpace(orZero(in.Url)), User: strings.TrimSpace(orZero(in.User)),
		Password: orZero(in.Password), Database: strings.TrimSpace(orZero(in.Database)),
	}
	if conn.Database == "" {
		conn.Database = defaultHistoryDB
	}
	u, err := url.Parse(conn.URL)
	switch {
	case conn.URL == "":
		return connectError("url", "can't be blank"), nil
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/"):
		return connectError("url", "must be ClickHouse's HTTP interface, such as https://abc.clickhouse.cloud:8443"), nil
	case s.Vault == nil:
		return connectError("connection", "can't be kept without MERIDIAN_SECRETS_KEY"), nil
	}
	// One at a time, so what is saved is what is in use.
	connectMu.Lock()
	defer connectMu.Unlock()
	if conn.Password == "" {
		// The saved password goes only where it went before: a new
		// scheme, host or port needs its own.
		saved, ok, err := observability.Load(ctx, s.Store, s.Vault)
		if err != nil {
			return nil, err
		}
		if ok {
			if !sameOrigin(saved.URL, u) {
				return connectError("connection", "Enter the password for the new URL."), nil
			}
			conn.Password = saved.Password
		}
	}
	r, err := s.historyRetention(ctx)
	if err != nil {
		return nil, err
	}
	previous, hadPrevious := s.History.Conn()
	if _, err := s.History.Connect(ctx, conn, r); err != nil {
		return connectError("connection", err.Error()), nil
	}
	if err := observability.Save(ctx, s.Store, s.Vault, conn); err != nil {
		// Not kept, so not used: back to what was.
		if hadPrevious {
			s.History.Use(previous)
		} else {
			s.History.Disconnect()
		}
		return nil, err
	}
	if err := s.record(ctx, user.ID, "observability.connected", "Connected ClickHouse at "+u.Host); err != nil {
		return nil, err
	}
	if s.Live != nil {
		s.Live.Changed()
	}
	out, err := s.observability(ctx)
	if err != nil {
		return nil, err
	}
	return ConnectObservability200JSONResponse(out), nil
}

// DisconnectObservability stops keeping history and forgets the login. What
// was kept stays in ClickHouse.
func (s *server) DisconnectObservability(ctx context.Context, _ DisconnectObservabilityRequestObject) (DisconnectObservabilityResponseObject, error) {
	user, _ := UserFrom(ctx)
	host := ""
	if conn, ok := s.History.Conn(); ok {
		if u, err := url.Parse(conn.URL); err == nil {
			host = u.Host
		}
	}
	connectMu.Lock()
	defer connectMu.Unlock()
	// Forgotten in the store first, so a failure doesn't bring it back at
	// the next start.
	if err := observability.Clear(ctx, s.Store); err != nil {
		return nil, err
	}
	s.History.Disconnect()
	summary := "Disconnected ClickHouse"
	if host != "" {
		summary += " at " + host
	}
	if err := s.record(ctx, user.ID, "observability.disconnected", summary); err != nil {
		return nil, err
	}
	if s.Live != nil {
		s.Live.Changed()
	}
	return DisconnectObservability204Response{}, nil
}

// DeleteObservabilityData empties every history table once the operator
// types "meridian".
func (s *server) DeleteObservabilityData(ctx context.Context, req DeleteObservabilityDataRequestObject) (DeleteObservabilityDataResponseObject, error) {
	user, _ := UserFrom(ctx)
	confirm := ""
	if req.Body != nil {
		confirm = strings.TrimSpace(orZero(req.Body.Confirm))
	}
	if confirm != deleteDataConfirm {
		return DeleteObservabilityData422JSONResponse{Errors: map[string][]string{"confirm": {"must be " + deleteDataConfirm}}}, nil
	}
	if f, body := s.historyCheck(); f == historyOff {
		return DeleteObservabilityData409JSONResponse{HistoryOffJSONResponse(body)}, nil
	} else if f == historyUnavailable {
		return DeleteObservabilityData503JSONResponse{HistoryUnavailableJSONResponse(body)}, nil
	}
	switch f, body, err := s.classify(s.History.Truncate(ctx)); {
	case err != nil:
		return nil, err
	case f == historyOff:
		return DeleteObservabilityData409JSONResponse{HistoryOffJSONResponse(body)}, nil
	case f == historyUnavailable:
		return DeleteObservabilityData503JSONResponse{HistoryUnavailableJSONResponse(body)}, nil
	}
	if err := s.record(ctx, user.ID, "observability.data_deleted", "Deleted stored history"); err != nil {
		return nil, err
	}
	return DeleteObservabilityData204Response{}, nil
}
