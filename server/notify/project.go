package notify

// What each user hears about a project. Every user has their own switches for each project; a
// deployment that goes live or fails, and a domain that gets a new problem, are emailed to the
// users whose switches are on.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
)

// Switches is one user's switches for one project (TypeScript: NotificationSwitches). With no
// row, all is off.
type Switches struct {
	Enabled         bool `json:"enabled"`
	DeploySucceeded bool `json:"deploy_succeeded"`
	DeployFailed    bool `json:"deploy_failed"`
	DomainProblem   bool `json:"domain_problem"`
}

// defaultSwitches is off, with every kind ready once it's turned on.
func defaultSwitches() Switches {
	return Switches{
		Enabled:         false,
		DeploySucceeded: true,
		DeployFailed:    true,
		DomainProblem:   true,
	}
}

// LoadSwitches is the user's switches for the project.
func LoadSwitches(ctx context.Context, db store.DB, projectID uuid.UUID, userID uuid.UUID) (Switches, error) {
	var s Switches
	err := db.QueryRow(ctx,
		`SELECT enabled, deploy_succeeded, deploy_failed, domain_problem
         FROM project_notifications WHERE project_id = $1 AND user_id = $2`,
		projectID, userID).Scan(&s.Enabled, &s.DeploySucceeded, &s.DeployFailed, &s.DomainProblem)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultSwitches(), nil
	}
	if err != nil {
		return Switches{}, err
	}
	return s, nil
}

func SetSwitches(ctx context.Context, db store.DB, projectID uuid.UUID, userID uuid.UUID, switches Switches, now time.Time) error {
	_, err := db.Exec(ctx,
		`INSERT INTO project_notifications
           (project_id, user_id, enabled, deploy_succeeded, deploy_failed, domain_problem, updated_at)
         VALUES ($1, $2, $3, $4, $5, $6, $7)
         ON CONFLICT (project_id, user_id) DO UPDATE SET
           enabled = EXCLUDED.enabled, deploy_succeeded = EXCLUDED.deploy_succeeded,
           deploy_failed = EXCLUDED.deploy_failed, domain_problem = EXCLUDED.domain_problem,
           updated_at = EXCLUDED.updated_at`,
		projectID, userID, switches.Enabled, switches.DeploySucceeded, switches.DeployFailed,
		switches.DomainProblem, now)
	return err
}

// event is what a project's users can hear of.
type event int

const (
	eventDeploySucceeded event = iota
	eventDeployFailed
	eventDomainProblem
)

// listeners is the query for the email addresses of everyone listening for the event in a
// project.
func (e event) listeners() string {
	column := "domain_problem"
	switch e {
	case eventDeploySucceeded:
		column = "deploy_succeeded"
	case eventDeployFailed:
		column = "deploy_failed"
	}
	return `SELECT users.email_address FROM project_notifications
             JOIN users ON users.id = project_notifications.user_id
             WHERE project_notifications.project_id = $1 AND project_notifications.enabled
               AND project_notifications.` + column
}

func (e event) String() string {
	switch e {
	case eventDeploySucceeded:
		return "deploy succeeded"
	case eventDeployFailed:
		return "deploy failed"
	}
	return "domain or DNS problem"
}

// tell emails everyone listening for the event in the project. Nothing goes when email isn't
// set.
func tell(ctx context.Context, s *store.Store, v *vault.Vault, site *url.URL, projectID uuid.UUID, projectName string, event event, subject string, body string) error {
	rows, err := s.Read().Query(ctx, event.listeners(), projectID)
	if err != nil {
		return storeError(err)
	}
	to, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return storeError(err)
	}
	if len(to) == 0 {
		return nil
	}
	channel, err := LoadEmail(ctx, s.Read())
	if err != nil {
		return err
	}
	if channel == nil {
		return nil
	}
	password, err := channel.Secret(v)
	if err != nil {
		return err
	}
	body = fmt.Sprintf("%s\n\n--\nYou get this because you turned on %s emails for %s. "+
		"Change it in the project's Settings → Notifications:\n%s/projects/%s/settings/notifications\n",
		body, event, projectName, base(site), projectID)
	for _, address := range to {
		err := Deliver(ctx, channel.Settings, password, address, subject, body)
		if err != nil {
			slog.Warn("email a notification", "error", err.Error(), "event", event.String())
		}
	}
	return nil
}

func base(site *url.URL) string {
	return strings.TrimRight(site.String(), "/")
}

// finished is a deployment that went live or failed, with its service and project.
type finished struct {
	ID            uuid.UUID
	Status        deploy.Status
	Error         *string
	CommitSHA     *string
	CommitMessage *string
	ServiceName   string
	ProjectID     uuid.UUID
	ProjectName   string
}

// At most this many deployments a turn.
const batch = 100

// Deployments marks the deployments that went live or failed since the last turn as told,
// then emails them: each is told once, and an email that doesn't go isn't tried again. It returns
// how many it marked.
func Deployments(ctx context.Context, s *store.Store, v *vault.Vault, site *url.URL, now time.Time) (int, error) {
	finished, err := markFinished(ctx, s, now)
	if err != nil {
		return 0, storeError(err)
	}
	for _, d := range finished {
		failed := d.Status == deploy.StatusFailed
		event := eventDeploySucceeded
		subject := fmt.Sprintf("%s/%s is live", d.ProjectName, d.ServiceName)
		said := "is live"
		if failed {
			event = eventDeployFailed
			subject = fmt.Sprintf("%s/%s failed to deploy", d.ProjectName, d.ServiceName)
			said = "failed to deploy"
		}
		commit := ""
		if d.CommitSHA != nil {
			sha := *d.CommitSHA
			short := sha
			if len(sha) >= 7 && (len(sha) == 7 || utf8.RuneStart(sha[7])) {
				short = sha[:7]
			}
			message := ""
			if d.CommitMessage != nil && *d.CommitMessage != "" {
				first, _, _ := strings.Cut(*d.CommitMessage, "\n")
				message = strings.TrimSuffix(first, "\r")
			}
			commit = fmt.Sprintf("\nCommit: %s %s\n", short, message)
		}
		errorText := ""
		if failed && d.Error != nil {
			errorText = fmt.Sprintf("\nError: %s\n", *d.Error)
		}
		body := fmt.Sprintf("%s in %s %s.\n%s%s\n%s/deployments/%s",
			d.ServiceName, d.ProjectName, said, commit, errorText, base(site), d.ID)
		if err := tell(ctx, s, v, site, d.ProjectID, d.ProjectName, event, subject, body); err != nil {
			return 0, err
		}
	}
	return len(finished), nil
}

func markFinished(ctx context.Context, s *store.Store, now time.Time) ([]finished, error) {
	tx, err := s.Write(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.Background())
	rows, err := tx.Query(ctx,
		`WITH due AS (
           SELECT id FROM deployments
           WHERE notified_at IS NULL AND status IN ('active', 'failed', 'removed')
           ORDER BY id LIMIT $2 FOR UPDATE SKIP LOCKED
         )
         UPDATE deployments SET notified_at = $1
         FROM due, services, projects
         WHERE deployments.id = due.id AND services.id = deployments.service_id
           AND projects.id = services.project_id
         RETURNING deployments.id, deployments.status, deployments.error, deployments.commit_sha,
                   deployments.commit_message, services.name AS service_name,
                   projects.id AS project_id, projects.name AS project_name`,
		now, int64(batch))
	if err != nil {
		return nil, err
	}
	finished, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (finished, error) {
		var d finished
		err := row.Scan(&d.ID, &d.Status, &d.Error, &d.CommitSHA, &d.CommitMessage, &d.ServiceName,
			&d.ProjectID, &d.ProjectName)
		return d, err
	})
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return finished, nil
}

// DomainProblem is a domain and its new problem.
type DomainProblem struct {
	Domain  string
	Message string
}

// DomainProblems emails each new problem with a domain to whoever listens in the domain's
// project.
func DomainProblems(ctx context.Context, s *store.Store, v *vault.Vault, site *url.URL, problems []DomainProblem) error {
	for _, problem := range problems {
		var serviceID, projectID uuid.UUID
		var serviceName, projectName string
		err := s.Read().QueryRow(ctx,
			`SELECT services.id AS service_id, services.name AS service_name,
                    projects.id AS project_id, projects.name AS project_name
             FROM service_domains
             JOIN services ON services.id = service_domains.service_id
             JOIN projects ON projects.id = services.project_id
             WHERE service_domains.name = $1`,
			problem.Domain).Scan(&serviceID, &serviceName, &projectID, &projectName)
		// A domain no service has any more: nobody to tell.
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return storeError(err)
		}
		subject := fmt.Sprintf("%s has a problem", problem.Domain)
		body := fmt.Sprintf("%s, on %s in %s, has a problem:\n\n%s\n\n%s/services/%s",
			problem.Domain, serviceName, projectName, problem.Message, base(site), serviceID)
		err = tell(ctx, s, v, site, projectID, projectName, eventDomainProblem, subject, body)
		if err != nil {
			return err
		}
	}
	return nil
}
