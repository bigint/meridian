package api

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/clickhouse"
	"github.com/bigint/meridian/server/internal/history"
)

// historyFailure is how a history read failed, as the API answers it.
type historyFailure int

const (
	historyOK          historyFailure = iota
	historyOff                        // 409 E_HISTORY_OFF
	historyUnavailable                // 503 E_HISTORY_UNAVAILABLE
	historyInvalid                    // 422 E_PARAM
)

// historyState is whether history can be read at all now.
func (s *server) historyState() historyFailure {
	switch {
	case !s.History.Connected():
		return historyOff
	case !s.History.Ready():
		return historyUnavailable
	}
	return historyOK
}

// classify sorts a history read's error; err stays set only for a failure
// the API answers with a 500.
func (s *server) classify(err error) (historyFailure, HistoryError, error) {
	var param *history.ParamError
	switch {
	case err == nil:
		return historyOK, HistoryError{}, nil
	case errors.As(err, &param):
		return historyInvalid, HistoryError{Code: EPARAM, Message: &param.Message}, nil
	case errors.Is(err, clickhouse.ErrNotConnected):
		return historyOff, HistoryError{Code: EHISTORYOFF}, nil
	case errors.Is(err, clickhouse.ErrUnavailable), s.History.Connected() && !s.History.Ready():
		return historyUnavailable, HistoryError{Code: EHISTORYUNAVAILABLE}, nil
	}
	return historyOK, HistoryError{}, err
}

// historyCheck answers before any read when history is off or down.
func (s *server) historyCheck() (historyFailure, HistoryError) {
	switch f := s.historyState(); f {
	case historyOff:
		return f, HistoryError{Code: EHISTORYOFF}
	case historyUnavailable:
		return f, HistoryError{Code: EHISTORYUNAVAILABLE}
	}
	return historyOK, HistoryError{}
}

func points(ps []history.Point) []HistoryPoint {
	out := make([]HistoryPoint, 0, len(ps))
	for _, p := range ps {
		t := float64(p.T)
		out = append(out, HistoryPoint{&t, p.V})
	}
	return out
}

func idOf(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func (s *server) HistorySeries(ctx context.Context, req HistorySeriesRequestObject) (HistorySeriesResponseObject, error) {
	if f, body := s.historyCheck(); f == historyOff {
		return HistorySeries409JSONResponse{HistoryOffJSONResponse(body)}, nil
	} else if f == historyUnavailable {
		return HistorySeries503JSONResponse{HistoryUnavailableJSONResponse(body)}, nil
	}
	var metrics []string
	for _, m := range strings.Split(req.Params.Metrics, ",") {
		if m = strings.TrimSpace(m); m != "" {
			metrics = append(metrics, m)
		}
	}
	res, err := history.Series(ctx, s.History, s.Store, history.SeriesQuery{
		Scope: string(req.Params.Scope), ID: idOf(req.Params.Id), Metrics: metrics,
		Range: string(orZero(req.Params.Range)), By: string(orZero(req.Params.By)),
	})
	switch f, body, err := s.classify(err); {
	case err != nil:
		return nil, err
	case f == historyInvalid:
		return HistorySeries422JSONResponse{HistoryInvalidJSONResponse(body)}, nil
	case f == historyOff:
		return HistorySeries409JSONResponse{HistoryOffJSONResponse(body)}, nil
	case f == historyUnavailable:
		return HistorySeries503JSONResponse{HistoryUnavailableJSONResponse(body)}, nil
	}
	out := HistorySeries{
		From: res.From.Unix(), To: res.To.Unix(), Step: int(res.Step / time.Second),
		Series: make([]HistoryLine, 0, len(res.Series)), Deploys: make([]DeployMarker, 0, len(res.Deploys)),
		Warnings: nonNil(res.Warnings),
	}
	for _, l := range res.Series {
		out.Series = append(out.Series, HistoryLine{
			Key: l.Key, Metric: l.Metric, Group: optional(l.Group), Label: l.Label,
			Unit: HistoryUnit(l.Unit), Points: points(l.Points),
		})
	}
	for _, d := range res.Deploys {
		out.Deploys = append(out.Deploys, DeployMarker{At: d.At.Unix(), DeploymentId: d.DeploymentID, ServiceId: d.ServiceID, Label: d.Label})
	}
	return HistorySeries200JSONResponse(out), nil
}

func (s *server) HistorySummary(ctx context.Context, req HistorySummaryRequestObject) (HistorySummaryResponseObject, error) {
	if f, body := s.historyCheck(); f == historyOff {
		return HistorySummary409JSONResponse{HistoryOffJSONResponse(body)}, nil
	} else if f == historyUnavailable {
		return HistorySummary503JSONResponse{HistoryUnavailableJSONResponse(body)}, nil
	}
	res, err := history.Summary(ctx, s.History, s.Store, history.SummaryQuery{
		Scope: string(req.Params.Scope), ID: idOf(req.Params.Id), Range: string(orZero(req.Params.Range)),
	})
	switch f, body, err := s.classify(err); {
	case err != nil:
		return nil, err
	case f == historyInvalid:
		return HistorySummary422JSONResponse{HistoryInvalidJSONResponse(body)}, nil
	case f == historyOff:
		return HistorySummary409JSONResponse{HistoryOffJSONResponse(body)}, nil
	case f == historyUnavailable:
		return HistorySummary503JSONResponse{HistoryUnavailableJSONResponse(body)}, nil
	}
	out := HistorySummary{From: res.From.Unix(), To: res.To.Unix(), Tiles: make([]HistoryTile, 0, len(res.Tiles)), Warnings: nonNil(res.Warnings)}
	for _, t := range res.Tiles {
		out.Tiles = append(out.Tiles, HistoryTile{
			Key: HistoryTileKey(t.Key), Unit: HistoryUnit(t.Unit), Value: t.Value, Previous: t.Previous, Spark: points(t.Spark),
		})
	}
	return HistorySummary200JSONResponse(out), nil
}

func (s *server) HistoryTop(ctx context.Context, req HistoryTopRequestObject) (HistoryTopResponseObject, error) {
	if f, body := s.historyCheck(); f == historyOff {
		return HistoryTop409JSONResponse{HistoryOffJSONResponse(body)}, nil
	} else if f == historyUnavailable {
		return HistoryTop503JSONResponse{HistoryUnavailableJSONResponse(body)}, nil
	}
	res, err := history.Top(ctx, s.History, s.Store, history.TopQuery{
		Scope: string(req.Params.Scope), ID: idOf(req.Params.Id), Range: string(orZero(req.Params.Range)),
		By: string(req.Params.By), Limit: orZero(req.Params.Limit),
	})
	switch f, body, err := s.classify(err); {
	case err != nil:
		return nil, err
	case f == historyInvalid:
		return HistoryTop422JSONResponse{HistoryInvalidJSONResponse(body)}, nil
	case f == historyOff:
		return HistoryTop409JSONResponse{HistoryOffJSONResponse(body)}, nil
	case f == historyUnavailable:
		return HistoryTop503JSONResponse{HistoryUnavailableJSONResponse(body)}, nil
	}
	out := HistoryTop{Rows: make([]HistoryTopRow, 0, len(res.Rows)), Warnings: nonNil(res.Warnings)}
	for _, r := range res.Rows {
		out.Rows = append(out.Rows, HistoryTopRow{Key: r.Key, Requests: r.Requests, Errors: r.Errors, P95: r.P95, Bytes: r.Bytes})
	}
	return HistoryTop200JSONResponse(out), nil
}
