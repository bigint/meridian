package api

import (
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
)

const auditPage = 50

func (s *AppState) auditRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/audit", Handler: s.handleAuditList},
	}
}

// handleAuditList is who did what, newest first.
func (s *AppState) handleAuditList(w http.ResponseWriter, r *http.Request) error {
	if _, err := admin(r); err != nil {
		return err
	}
	params, err := auditParams(r)
	if err != nil {
		return err
	}
	var include []string
	exclude := []string{}
	if params.Kind != nil {
		include, exclude = auditPatterns(*params.Kind)
	}
	rows, err := s.Store.Read().Query(r.Context(),
		`SELECT a.id, a.at, a.actor, a.action, a.target_kind, a.target_id,
                CASE a.target_kind
                  WHEN 'service' THEN (SELECT name FROM services WHERE id = a.target_id)
                  WHEN 'deployment' THEN (SELECT ts.name FROM deployments td
                    JOIN services ts ON ts.id = td.service_id WHERE td.id = a.target_id)
                  WHEN 'server' THEN (SELECT name FROM servers WHERE id = a.target_id)
                  WHEN 'user' THEN (SELECT COALESCE(name, email_address) FROM users
                    WHERE id = a.target_id)
                  WHEN 'project' THEN p.name
                END AS target_name,
                a.project_id, p.name AS project_name,
                d.commit_sha, d.commit_message, a.details
         FROM audit_log a
         LEFT JOIN projects p ON p.id = a.project_id
         LEFT JOIN deployments d ON d.id = CASE
           WHEN a.target_kind = 'deployment' THEN a.target_id
           WHEN a.details->>'deployment' ~ '^[0-9a-f-]{36}$' THEN (a.details->>'deployment')::uuid
         END
         WHERE ($1::uuid IS NULL OR a.user_id = $1)
           AND ($2::uuid IS NULL OR a.project_id = $2)
           AND ($3::uuid IS NULL OR a.id < $3)
           AND ($4::text[] IS NULL OR a.action LIKE ANY ($4))
           AND NOT a.action LIKE ANY ($5)
         ORDER BY a.id DESC LIMIT $6`,
		params.User, params.Project, params.Before, include, exclude, int64(auditPage+1))
	if err != nil {
		return err
	}
	page, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.AuditRow, error) {
		var a model.AuditRow
		err := row.Scan(&a.ID, &a.At, &a.Actor, &a.Action, &a.TargetKind, &a.TargetID,
			&a.TargetName, &a.ProjectID, &a.ProjectName, &a.CommitSHA, &a.CommitMessage, &a.Details)
		return a, err
	})
	if err != nil {
		return err
	}
	out := model.AuditPage{Rows: page}
	if len(page) > auditPage {
		out.Rows = page[:auditPage]
		last := out.Rows[len(out.Rows)-1].ID
		out.Next = &last
	}
	return httpapi.WriteJSON(w, http.StatusOK, out)
}

// auditParams reads the query string: each a UUID or absent, and kind one of the kinds.
func auditParams(r *http.Request) (model.ListAuditParams, error) {
	var (
		params model.ListAuditParams
		err    error
	)
	values := r.URL.Query()
	if params.User, err = httpapi.QueryUUID(values, "user"); err != nil {
		return params, err
	}
	if params.Project, err = httpapi.QueryUUID(values, "project"); err != nil {
		return params, err
	}
	if params.Before, err = httpapi.QueryUUID(values, "before"); err != nil {
		return params, err
	}
	var kind model.AuditKind
	found, err := httpapi.QueryText(values, "kind", &kind)
	if err != nil {
		return params, err
	}
	if found {
		params.Kind = &kind
	}
	return params, nil
}

var auditDeploys = []string{
	"deployment.%",
	"service.apply",
	"service.redeploy",
	"service.deploy_latest",
	"service.deploy_push",
}

// auditPatterns is the `LIKE` patterns a kind takes in, and those it leaves out.
func auditPatterns(kind model.AuditKind) ([]string, []string) {
	switch kind {
	case model.AuditKindDeploys:
		return auditDeploys, []string{}
	case model.AuditKindServices:
		return []string{"service.%", "variables.%", "domain.%", "project.%"}, auditDeploys
	case model.AuditKindPeople:
		return []string{"session.%", "invite.%", "reset.%", "user.%", "settings.user"}, []string{}
	default:
		return []string{
			"server.%",
			"join_token.%",
			"settings.%",
			"cloudflare.%",
			// From when Meridian was its own edge.
			"edge.%",
			"github.%",
			"database.%",
			"notifications.%",
		}, []string{"settings.user"}
	}
}
