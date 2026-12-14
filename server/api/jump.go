package api

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
)

const jumpLimit = 8

func (s *AppState) jumpRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/jump", Handler: s.handleJump},
	}
}

// handleJump is the services, servers and projects whose names match, best first.
func (s *AppState) handleJump(w http.ResponseWriter, r *http.Request) error {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		return httpapi.WriteJSON(w, http.StatusOK, model.JumpResults{Results: []model.JumpResult{}})
	}
	escaped := escapeLike(query)
	pattern := "%" + escaped + "%"
	prefix := escaped + "%"
	ctx := r.Context()
	read := s.Store.Read()

	services, err := jumpNames(ctx, read, model.JumpKindService,
		`SELECT id, name FROM services WHERE name ILIKE $1 ESCAPE '!'
           ORDER BY (name ILIKE $2 ESCAPE '!') DESC, length(name), name LIMIT $3`,
		pattern, prefix)
	if err != nil {
		return err
	}
	servers, err := jumpNames(ctx, read, model.JumpKindServer,
		`SELECT id, name FROM servers
           WHERE deleted_at IS NULL AND (name ILIKE $1 ESCAPE '!' OR hostname ILIKE $1 ESCAPE '!')
           ORDER BY (name ILIKE $2 ESCAPE '!') DESC, length(name), name LIMIT $3`,
		pattern, prefix)
	if err != nil {
		return err
	}
	projects, err := jumpNames(ctx, read, model.JumpKindProject,
		`SELECT id, name FROM projects WHERE name ILIKE $1 ESCAPE '!'
           ORDER BY (name ILIKE $2 ESCAPE '!') DESC, length(name), name LIMIT $3`,
		pattern, prefix)
	if err != nil {
		return err
	}

	results := slices.Concat(services, servers, projects)
	lower := strings.ToLower(query)
	// Stable, so equal names keep the order services, servers, projects.
	slices.SortStableFunc(results, func(a, b model.JumpResult) int {
		aStarts := strings.HasPrefix(strings.ToLower(a.Name), lower)
		bStarts := strings.HasPrefix(strings.ToLower(b.Name), lower)
		if aStarts != bStarts {
			if aStarts {
				return -1
			}
			return 1
		}
		if len(a.Name) != len(b.Name) {
			return len(a.Name) - len(b.Name)
		}
		return strings.Compare(a.Name, b.Name)
	})
	if len(results) > jumpLimit {
		results = results[:jumpLimit]
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.JumpResults{Results: results})
}

func jumpNames(ctx context.Context, read *pgxpool.Pool, kind model.JumpKind, sql string, pattern string, prefix string) ([]model.JumpResult, error) {
	rows, err := read.Query(ctx, sql, pattern, prefix, int64(jumpLimit))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.JumpResult, error) {
		var id uuid.UUID
		var name string
		err := row.Scan(&id, &name)
		return model.JumpResult{Kind: kind, ID: id, Name: name}, err
	})
}

// escapeLike escapes with the `!` the queries name as ESCAPE.
func escapeLike(text string) string {
	var escaped strings.Builder
	for _, c := range text {
		if c == '!' || c == '%' || c == '_' {
			escaped.WriteByte('!')
		}
		escaped.WriteRune(c)
	}
	return escaped.String()
}
