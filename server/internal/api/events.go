package api

import (
	"context"
	"fmt"
	"github.com/bigint/meridian/server/internal/words"
	"strings"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	// eventsPerPage is the activity page's size.
	eventsPerPage = 50
)

func (s *server) ListEvents(ctx context.Context, req ListEventsRequestObject) (ListEventsResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	pattern := ""
	if action := orZero(req.Params.Action); action != "" {
		pattern = escapeLike(action) + "%"
	}
	project := orZero(req.Params.ProjectId)
	// Past the last page, however far, is the last page. The first page
	// needs no count.
	page := max(orZero(req.Params.Page), 1)
	if page > 1 {
		n, err := q.CountEvents(ctx, db.CountEventsParams{Pattern: pattern, ProjectID: project})
		if err != nil {
			return nil, fmt.Errorf("count events: %w", err)
		}
		page = min(page, max(int((n+eventsPerPage-1)/eventsPerPage), 1))
	}
	rows, err := q.ListEventsPage(ctx, db.ListEventsPageParams{Pattern: pattern, ProjectID: project, Lim: eventsPerPage + 1, Off: int64(page-1) * eventsPerPage})
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	out := EventPage{Events: []EventInfo{}, Page: page, More: len(rows) > eventsPerPage}
	for _, r := range rows[:min(len(rows), eventsPerPage)] {
		out.Events = append(out.Events, EventInfo{
			Id: r.ID, Action: r.Action, Summary: eventSummary(r.Action, r.Details), ActorName: actorName(r),
			SubjectType: nullString(r.SubjectType), SubjectId: nullInt(r.SubjectID), CreatedAt: r.CreatedAt.Time.UTC(),
		})
	}
	return ListEvents200JSONResponse(out), nil
}

// actorName is who asked for it: a person, or else Meridian itself.
func actorName(r db.ListEventsPageRow) string {
	if strings.TrimSpace(r.ActorName.String) != "" {
		return r.ActorName.String
	}
	if r.ActorEmail.Valid {
		return r.ActorEmail.String
	}
	return "Meridian"
}

// eventSummary is the event's own summary, or its action made readable:
// "project.created" reads "Project.created".
func eventSummary(action string, details store.Details) string {
	if s, ok := details["summary"].(string); ok && s != "" {
		return s
	}
	return words.Humanize(strings.TrimSuffix(action, "_id"))
}
