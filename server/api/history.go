package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/history"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
)

func (s *AppState) historyRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/history/series", Handler: s.handleHistorySeries},
		{Pattern: "GET /api/history/summary", Handler: s.handleHistorySummary},
		{Pattern: "GET /api/history/top", Handler: s.handleHistoryTop},
		{Pattern: "GET /api/servers/{id}/heaviest", Handler: s.handleServerHeaviest},
	}
}

// errHistoryDown answers a history read while ClickHouse isn't answering.
var errHistoryDown = httpapi.ErrUnavailable("History isn't available: ClickHouse isn't answering.")

func historyInvalid(message string) error {
	return httpapi.ErrMessage(http.StatusUnprocessableEntity, message)
}

// historyCheck is 503 while ClickHouse isn't answering.
func historyCheck(ch *clickhouse.Client) error {
	if ch.Ready() {
		return nil
	}
	return errHistoryDown
}

// historyFailed: a query that timed out doesn't mark ClickHouse down but can't be answered now
// either.
func historyFailed(ch *clickhouse.Client, err error) error {
	switch {
	case errors.Is(err, clickhouse.ErrUnavailable), errors.Is(err, clickhouse.ErrTimeout),
		clickhouse.IsDown(err), !ch.Ready():
		return errHistoryDown
	}
	if limit, ok := clickhouse.LimitOf(err); ok {
		return historyInvalid(limit.String() + " Pick a shorter range.")
	}
	return httpapi.ErrInternal(err)
}

func historyReadFailed(ch *clickhouse.Client, err error) error {
	var paramErr history.ParamError
	if errors.As(err, &paramErr) {
		return historyInvalid(paramErr.Message)
	}
	return historyFailed(ch, err)
}

func historyScope(scope model.HistoryScope, id *uuid.UUID) (history.Scope, error) {
	read, err := history.NewScope(scope, id)
	if err != nil {
		return history.Scope{}, historyInvalid(err.Error())
	}
	return read, nil
}

// handleHistorySeries is stored metrics over a range, one line per metric (or per group with by).
func (s *AppState) handleHistorySeries(w http.ResponseWriter, r *http.Request) error {
	if _, err := signedIn(r); err != nil {
		return err
	}
	values := r.URL.Query()
	var (
		params model.HistorySeriesParams
		err    error
	)
	if err := httpapi.QueryRequired(values, "scope", &params.Scope); err != nil {
		return err
	}
	if params.ID, err = httpapi.QueryUUID(values, "id"); err != nil {
		return err
	}
	if !values.Has("metrics") {
		return httpapi.ErrUnreadable
	}
	params.Metrics = values.Get("metrics")
	if _, err := httpapi.QueryText(values, "range", &params.Range); err != nil {
		return err
	}
	var by model.SeriesBy
	found, err := httpapi.QueryText(values, "by", &by)
	if err != nil {
		return err
	}
	if found {
		params.By = &by
	}

	if err := historyCheck(s.Clickhouse); err != nil {
		return err
	}
	metrics := []string{}
	for _, metric := range strings.Split(params.Metrics, ",") {
		if metric = strings.TrimSpace(metric); metric != "" {
			metrics = append(metrics, metric)
		}
	}
	scope, err := historyScope(params.Scope, params.ID)
	if err != nil {
		return err
	}
	query := history.SeriesQuery{
		Scope:   scope,
		Metrics: metrics,
		Range:   params.Range,
		By:      params.By,
	}
	series, err := history.Series(r.Context(), s.Clickhouse, s.Store, query)
	if err != nil {
		return historyReadFailed(s.Clickhouse, err)
	}
	return httpapi.WriteJSON(w, http.StatusOK, series)
}

// handleHistorySummary is headline tiles over a range, each with the range before.
func (s *AppState) handleHistorySummary(w http.ResponseWriter, r *http.Request) error {
	if _, err := signedIn(r); err != nil {
		return err
	}
	values := r.URL.Query()
	var (
		params model.HistorySummaryParams
		err    error
	)
	if err := httpapi.QueryRequired(values, "scope", &params.Scope); err != nil {
		return err
	}
	if params.ID, err = httpapi.QueryUUID(values, "id"); err != nil {
		return err
	}
	if _, err := httpapi.QueryText(values, "range", &params.Range); err != nil {
		return err
	}

	if err := historyCheck(s.Clickhouse); err != nil {
		return err
	}
	scope, err := historyScope(params.Scope, params.ID)
	if err != nil {
		return err
	}
	summary, err := history.Summary(r.Context(), s.Clickhouse, s.Store, scope, params.Range)
	if err != nil {
		return historyReadFailed(s.Clickhouse, err)
	}
	return httpapi.WriteJSON(w, http.StatusOK, summary)
}

// handleHistoryTop is the fleet's busiest services, countries or statuses over a range.
func (s *AppState) handleHistoryTop(w http.ResponseWriter, r *http.Request) error {
	if _, err := signedIn(r); err != nil {
		return err
	}
	values := r.URL.Query()
	var (
		params model.HistoryTopParams
		err    error
	)
	if _, err := httpapi.QueryText(values, "range", &params.Range); err != nil {
		return err
	}
	if err := httpapi.QueryRequired(values, "by", &params.By); err != nil {
		return err
	}
	if params.Limit, err = httpapi.QueryUint32(values, "limit"); err != nil {
		return err
	}

	if err := historyCheck(s.Clickhouse); err != nil {
		return err
	}
	top, err := history.Top(r.Context(), s.Clickhouse, s.Store, params.Range, params.By, params.Limit)
	if err != nil {
		return historyReadFailed(s.Clickhouse, err)
	}
	return httpapi.WriteJSON(w, http.StatusOK, top)
}

// handleServerHeaviest is a server's unhealthy containers, then its heaviest running ones over a
// range.
func (s *AppState) handleServerHeaviest(w http.ResponseWriter, r *http.Request) error {
	if _, err := signedIn(r); err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	values := r.URL.Query()
	var params model.ServerHeaviestParams
	if _, err := httpapi.QueryText(values, "range", &params.Range); err != nil {
		return err
	}
	if err := httpapi.QueryRequired(values, "by", &params.By); err != nil {
		return err
	}

	if err := historyCheck(s.Clickhouse); err != nil {
		return err
	}
	heaviest, err := history.Heaviest(r.Context(), s.Clickhouse, s.Store, id, params.Range, params.By)
	if err != nil {
		return historyReadFailed(s.Clickhouse, err)
	}
	return httpapi.WriteJSON(w, http.StatusOK, heaviest)
}
