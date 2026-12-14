package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/store"
)

const (
	minRetentionDays int64 = 1
	maxRetentionDays int64 = 365
)

func (s *AppState) databaseRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/database", Handler: s.handleDatabaseGet},
		{Pattern: "PUT /api/database/retention", Handler: s.handleDatabaseRetention},
		{Pattern: "DELETE /api/database/history", Handler: s.handleDatabaseHistoryDelete},
	}
}

// postgresHealth: a failure here is rare, so the page says so rather than failing.
func (s *AppState) postgresHealth(ctx context.Context) model.PostgresHealth {
	var out model.PostgresHealth
	about, err := s.Store.About(ctx)
	if err != nil {
		slog.Warn("ask Postgres about itself", "error", err.Error())
		return out
	}
	out.Ready = true
	out.Version = about.Version
	out.Bytes = &about.Bytes
	return out
}

func (s *AppState) clickhouseHealth(ctx context.Context) (model.ClickHouseHealth, error) {
	retention, err := clickhouse.SavedRetention(ctx, s.Store)
	if err != nil {
		return model.ClickHouseHealth{}, err
	}
	ch := s.Clickhouse
	out := model.ClickHouseHealth{
		EventDays:   retention.EventDays,
		MetricsDays: retention.MetricsDays,
		Tables:      []model.ClickHouseTable{},
	}
	if !ch.Ready() {
		return out, nil
	}
	tables, version, err := ch.Stats(ctx)
	if err != nil {
		// Down meanwhile: the page says so.
		if !clickhouseDown(err) && ch.Ready() {
			slog.Warn("read ClickHouse's tables", "error", err.Error())
		}
		return out, nil
	}
	out.Ready = true
	out.Version = version
	for _, t := range tables {
		out.Tables = append(out.Tables, model.ClickHouseTable{
			Table: t.Table,
			Rows:  t.Rows,
			Bytes: t.Bytes,
		})
	}
	return out, nil
}

// clickhouseDown says whether ClickHouse was down, not just this read.
func clickhouseDown(err error) bool {
	return errors.Is(err, clickhouse.ErrUnavailable) || clickhouse.IsDown(err)
}

// handleDatabaseGet is the health of Postgres and ClickHouse, ClickHouse's retention and its
// tables.
func (s *AppState) handleDatabaseGet(w http.ResponseWriter, r *http.Request) error {
	if _, err := admin(r); err != nil {
		return err
	}
	ctx := r.Context()
	var (
		postgres model.PostgresHealth
		ch       model.ClickHouseHealth
		chErr    error
		wait     sync.WaitGroup
	)
	wait.Go(func() { postgres = s.postgresHealth(ctx) })
	wait.Go(func() { ch, chErr = s.clickhouseHealth(ctx) })
	wait.Wait()
	if chErr != nil {
		return chErr
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.Database{Postgres: postgres, Clickhouse: ch})
}

// handleDatabaseRetention saves how long history keeps data; applied at once while ClickHouse
// answers.
func (s *AppState) handleDatabaseRetention(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.RetentionInput](r)
	if err != nil {
		return err
	}
	errs := form.FieldErrors{}
	for _, field := range []struct {
		name string
		days int64
	}{
		{"event_days", input.EventDays},
		{"metrics_days", input.MetricsDays},
	} {
		if field.days < minRetentionDays || field.days > maxRetentionDays {
			errs.Add(field.name, fmt.Sprintf("must be %d–%d days",
				minRetentionDays, maxRetentionDays))
		}
	}
	if err := errs.Err(); err != nil {
		return err
	}
	retention := clickhouse.Retention{EventDays: input.EventDays, MetricsDays: input.MetricsDays}
	ctx := r.Context()
	now := store.Now()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := clickhouse.SaveRetention(ctx, tx, retention, now); err != nil {
		return err
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "database.retention", audit.Target{},
		map[string]any{"event_days": input.EventDays, "metrics_days": input.MetricsDays})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	// While ClickHouse is down this logs; the keeper applies it when ClickHouse is back.
	s.Clickhouse.ApplySavedRetention(ctx, s.Store)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleDatabaseHistoryDelete empties every history table, keeping the schema.
func (s *AppState) handleDatabaseHistoryDelete(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	if err := historyCheck(s.Clickhouse); err != nil {
		return err
	}
	ctx := r.Context()
	if err := s.Clickhouse.Truncate(ctx); err != nil {
		return historyFailed(s.Clickhouse, err)
	}
	err = audit.RecordAlone(ctx, s.Store, me.User.Actor(), "database.history_delete",
		audit.Target{}, map[string]any{})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
