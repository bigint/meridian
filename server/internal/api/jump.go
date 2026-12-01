package api

import (
	"cmp"
	"context"
	"fmt"
	"github.com/bigint/meridian/server/internal/words"
	"slices"
	"strings"

	"github.com/bigint/meridian/server/internal/store/db"
)

const (
	// jumpLimit is how many matches the search menu shows.
	jumpLimit = 8
	// maxQuery is the longest search kept.
	maxQuery = 100
)

func (s *server) Jump(ctx context.Context, req JumpRequestObject) (JumpResponseObject, error) {
	query := trimQuery(orZero(req.Params.Q))
	out := JumpResults{Results: []JumpResult{}}
	if query == "" {
		return Jump200JSONResponse(out), nil
	}
	q := db.New(s.Store.ReadDB())
	pattern, prefix := "%"+escapeLike(query)+"%", escapeLike(query)+"%"
	apps, err := q.JumpApps(ctx, db.JumpAppsParams{Pattern: pattern, Prefix: prefix})
	if err != nil {
		return nil, fmt.Errorf("jump apps: %w", err)
	}
	servers, err := q.JumpServers(ctx, db.JumpServersParams{Pattern: pattern, Prefix: prefix})
	if err != nil {
		return nil, fmt.Errorf("jump servers: %w", err)
	}
	projects, err := q.JumpProjects(ctx, db.JumpProjectsParams{Pattern: pattern, Prefix: prefix})
	if err != nil {
		return nil, fmt.Errorf("jump projects: %w", err)
	}
	for _, a := range apps {
		out.Results = append(out.Results, JumpResult{Kind: JumpResultKindApp, Id: a.ID, Name: words.AppName(a.Service, a.Destination)})
	}
	for _, srv := range servers {
		out.Results = append(out.Results, JumpResult{Kind: JumpResultKindServer, Id: srv.ID, Name: srv.Name})
	}
	for _, p := range projects {
		out.Results = append(out.Results, JumpResult{Kind: JumpResultKindProject, Id: p.ID, Name: p.Name})
	}
	lower := strings.ToLower(query)
	rank := func(name string) int {
		if strings.HasPrefix(strings.ToLower(name), lower) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out.Results, func(x, y JumpResult) int {
		return cmp.Or(cmp.Compare(rank(x.Name), rank(y.Name)), cmp.Compare(len(x.Name), len(y.Name)), cmp.Compare(x.Name, y.Name))
	})
	out.Results = out.Results[:min(len(out.Results), jumpLimit)]
	return Jump200JSONResponse(out), nil
}

// escapeLike escapes LIKE's wildcards with the "!" the queries name as ESCAPE.
func escapeLike(s string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s)
}

// trimQuery is a search as typed: trimmed, and its first maxQuery characters.
func trimQuery(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxQuery {
		return string(r[:maxQuery])
	}
	return s
}
