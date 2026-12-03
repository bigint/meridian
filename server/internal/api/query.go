package api

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/bigint/meridian/server/internal/mql"
	"github.com/bigint/meridian/server/internal/store/db"
)

// queryOutcome is how a query run ended: one of a result, history off,
// history unavailable, or a query or request that can't be answered.
type queryOutcome struct {
	result  QueryResult
	failure historyFailure
	history HistoryError
	invalid QueryError
}

func (s *server) RunProjectQuery(ctx context.Context, req RunProjectQueryRequestObject) (RunProjectQueryResponseObject, error) {
	if _, err := db.New(s.Store.ReadDB()).GetProject(ctx, req.Id); errors.Is(err, sql.ErrNoRows) {
		return RunProjectQuery404JSONResponse{Error: "No such project."}, nil
	} else if err != nil {
		return nil, err
	}
	o, err := s.runQuery(ctx, req.Id, req.Body)
	switch {
	case err != nil:
		return nil, err
	case o.failure == historyOff:
		return RunProjectQuery409JSONResponse{HistoryOffJSONResponse(o.history)}, nil
	case o.failure == historyUnavailable:
		return RunProjectQuery503JSONResponse{HistoryUnavailableJSONResponse(o.history)}, nil
	case o.failure == historyInvalid:
		return RunProjectQuery422JSONResponse{QueryInvalidJSONResponse(o.invalid)}, nil
	}
	return RunProjectQuery200JSONResponse(o.result), nil
}

func (s *server) RunFleetQuery(ctx context.Context, req RunFleetQueryRequestObject) (RunFleetQueryResponseObject, error) {
	o, err := s.runQuery(ctx, 0, req.Body)
	switch {
	case err != nil:
		return nil, err
	case o.failure == historyOff:
		return RunFleetQuery409JSONResponse{HistoryOffJSONResponse(o.history)}, nil
	case o.failure == historyUnavailable:
		return RunFleetQuery503JSONResponse{HistoryUnavailableJSONResponse(o.history)}, nil
	case o.failure == historyInvalid:
		return RunFleetQuery422JSONResponse{QueryInvalidJSONResponse(o.invalid)}, nil
	}
	return RunFleetQuery200JSONResponse(o.result), nil
}

// runQuery runs body's query in a project, or in the fleet when projectID
// is 0.
func (s *server) runQuery(ctx context.Context, projectID int64, body *QueryRequest) (queryOutcome, error) {
	if f, h := s.historyCheck(); f != historyOK {
		return queryOutcome{failure: f, history: h}, nil
	}
	if body == nil {
		msg := "Send a query, from and to."
		return queryOutcome{failure: historyInvalid, invalid: QueryError{Code: QueryErrorCode(mql.EParse), Message: msg}}, nil
	}
	res, err := mql.Run(ctx, s.History, s.Store, mql.Request{
		ProjectID:   projectID,
		Query:       body.Query,
		From:        time.Unix(body.From, 0),
		To:          time.Unix(body.To, 0),
		Page:        mql.Page{Before: orZero(body.Before), After: orZero(body.After), Limit: orZero(body.Limit)},
		NoHistogram: body.Histogram != nil && !*body.Histogram,
	})
	var qerr *mql.Error
	if errors.As(err, &qerr) {
		out := QueryError{Code: QueryErrorCode(qerr.Code), Message: qerr.Message}
		if qerr.Pos >= 0 {
			out.Pos = &qerr.Pos
		}
		return queryOutcome{failure: historyInvalid, invalid: out}, nil
	}
	if f, h, err := s.classify(err); err != nil || f != historyOK {
		return queryOutcome{failure: f, history: h}, err
	}

	out := QueryResult{
		Source:   QueryResultSource(res.Source),
		Columns:  res.Columns,
		Rows:     res.Rows,
		Before:   optional(res.Before),
		After:    optional(res.After),
		From:     res.From.Unix(),
		To:       res.To.Unix(),
		Warnings: nonNil(res.Warnings),
		Histogram: QueryHistogram{
			Step:    int64(res.Step / time.Second),
			Buckets: make([]QueryBucket, 0, len(res.Buckets)),
		},
	}
	if res.Oldest != nil {
		t := res.Oldest.Unix()
		out.Oldest = &t
	}
	for _, b := range res.Buckets {
		counts := make(map[string]int64, len(b.Counts))
		for g, n := range b.Counts {
			counts[g] = int64(n)
		}
		out.Histogram.Buckets = append(out.Histogram.Buckets, QueryBucket{T: b.T, Counts: counts})
	}
	return queryOutcome{result: out}, nil
}
