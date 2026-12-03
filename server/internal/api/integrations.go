package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/cloudflare"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/github"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// The keys Meridian reaches other services with, as Integrations lists them.
const (
	keyGitHub          = "GITHUB_PAT"
	keyCloudflareToken = "CLOUDFLARE_API_TOKEN"
)

var integrationKeys = []string{keyGitHub, keyCloudflareToken}

// ListIntegrations is every key, whether it is set, and how it is doing.
func (s *server) ListIntegrations(ctx context.Context, _ ListIntegrationsRequestObject) (ListIntegrationsResponseObject, error) {
	out := ListIntegrations200JSONResponse{CanKeep: s.Vault != nil, Keys: make([]Integration, 0, len(integrationKeys))}
	gh, err := s.gitHubIntegration(ctx)
	if err != nil {
		return nil, err
	}
	token, err := s.cloudflareIntegration(ctx)
	if err != nil {
		return nil, err
	}
	out.Keys = append(out.Keys, gh, token)
	if out.Tunnels, out.Domains, err = s.tunnelAndDomains(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// tunnelAndDomains is the Cloudflare tunnel, when there is one, and every
// service's domain with its DNS record as Meridian last made it.
func (s *server) tunnelAndDomains(ctx context.Context) ([]IntegrationTunnel, []IntegrationDomain, error) {
	q := db.New(s.Store.ReadDB())
	tunnels := []IntegrationTunnel{}
	target := ""
	t, err := q.GetTunnel(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return nil, nil, err
	default:
		tunnels = append(tunnels, IntegrationTunnel{
			Name: t.Name, Id: nullString(t.TunnelID), Status: nullString(t.Status), Connections: int(t.Connections),
			Error: nullString(t.Error), CheckedAt: nullTime(t.CheckedAt),
		})
		if t.TunnelID.Valid {
			target = cloudflare.TunnelTarget(t.TunnelID.String)
		}
	}
	connected, err := cloudflare.HasToken(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.ListDomainsWithOwners(ctx)
	if err != nil {
		return nil, nil, err
	}
	records, err := q.ListDNSRecords(ctx)
	if err != nil {
		return nil, nil, err
	}
	made := map[string]string{}
	for _, r := range records {
		made[r.Name] = r.Content
	}
	var problems map[string]string
	if s.Tunnels != nil {
		problems = s.Tunnels.Last().Domains
	}
	domains := make([]IntegrationDomain, 0, len(rows))
	for _, r := range rows {
		d := IntegrationDomain{
			Name: r.Name, ServiceId: r.ServiceID, ServiceName: r.ServiceName, ProjectId: r.ProjectID, ProjectName: r.ProjectName,
		}
		if target != "" {
			d.Target = ptr(target)
		}
		if connected {
			content, ok := made[r.Name]
			msg, failed := problems[r.Name]
			switch {
			case failed:
				d.Dns, d.DnsError = ptr(IntegrationDomainDns("problem")), ptr(msg)
			case ok && content == target && target != "":
				d.Dns = ptr(IntegrationDomainDns("ok"))
			default:
				d.Dns = ptr(IntegrationDomainDns("pending"))
			}
		}
		domains = append(domains, d)
	}
	return tunnels, domains, nil
}

func (s *server) gitHubIntegration(ctx context.Context) (Integration, error) {
	it := Integration{Key: keyGitHub, Secret: true, Problems: []string{}}
	from, err := s.gitHubFrom(ctx)
	if err != nil {
		return it, err
	}
	it.Set, it.From = from != nil, from
	it.Removable = from != nil && *from == IntegrationFromSettings
	return it, nil
}

func (s *server) cloudflareIntegration(ctx context.Context) (Integration, error) {
	token := Integration{Key: keyCloudflareToken, Secret: true, Problems: []string{}}
	q := db.New(s.Store.ReadDB())
	has, err := cloudflare.HasToken(ctx, q)
	if err != nil || !has {
		return token, err
	}
	token.Set, token.Removable = true, true
	token.From = ptr(IntegrationFromSettings)
	t, err := q.GetTunnel(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows) || (err == nil && !t.TunnelID.Valid):
		token.Tone, token.Status = ptr(IntegrationTone("warn")), ptr("Making the tunnel")
	case err != nil:
		return token, err
	default:
		token.Status = ptr(tunnelStatus(t))
		token.Tone = ptr(IntegrationTone("ok"))
		if t.Status.String != "healthy" {
			token.Tone = ptr(IntegrationTone("warn"))
		}
		if t.Error.Valid {
			token.Problems = append(token.Problems, t.Error.String)
		}
	}
	if s.Tunnels != nil {
		token.Problems = append(token.Problems, s.Tunnels.Last().Problems...)
	}
	if len(token.Problems) > 0 {
		token.Tone = ptr(IntegrationTone("bad"))
	}
	return token, nil
}

// tunnelStatus is the tunnel in a few words: Cloudflare's word for it and
// how many connections the nodes hold open.
func tunnelStatus(t db.Tunnel) string {
	status := t.Status.String
	if status == "" {
		status = "not checked yet"
	}
	return fmt.Sprintf("Tunnel %s, %d connection%s", status, t.Connections, plural(int(t.Connections)))
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func ptr[T any](v T) *T { return &v }

func valueError(message string) SetIntegration422JSONResponse {
	return SetIntegration422JSONResponse{Errors: map[string][]string{"value": {message}}}
}

// SetIntegration checks a key's value with the service it is for, then
// keeps it.
func (s *server) SetIntegration(ctx context.Context, req SetIntegrationRequestObject) (SetIntegrationResponseObject, error) {
	user, _ := UserFrom(ctx)
	value := ""
	if req.Body != nil {
		value = strings.TrimSpace(req.Body.Value)
	}
	switch req.Key {
	case keyGitHub, keyCloudflareToken:
	default:
		return SetIntegration404JSONResponse{Error: "No such key."}, nil
	}
	switch {
	case value == "":
		return valueError("can't be blank"), nil
	case s.Vault == nil:
		return valueError("can't be kept without MERIDIAN_SECRETS_KEY"), nil
	}
	var summary string
	switch req.Key {
	case keyGitHub:
		apiURL := s.GitHub.APIURL
		if apiURL == "" {
			apiURL = "https://api.github.com/"
		}
		login, err := github.CheckToken(ctx, &http.Client{Timeout: 15 * time.Second}, apiURL, value)
		if err != nil {
			return valueError(err.Error()), nil
		}
		if err := github.SaveToken(ctx, s.Store, s.Vault, value, s.clock()); err != nil {
			return nil, err
		}
		if err := s.useGitHub(ctx); err != nil {
			return nil, err
		}
		summary = "Saved GITHUB_PAT for " + login
	case keyCloudflareToken:
		if s.Tunnels == nil {
			return valueError("can't be kept without MERIDIAN_SECRETS_KEY"), nil
		}
		account, err := s.Tunnels.SaveToken(ctx, value)
		if msg, ok := cloudflareRefusal(err); ok {
			return valueError(msg), nil
		} else if err != nil {
			s.Log.Warn("save the Cloudflare token", "error", err)
			return valueError("Cloudflare didn't answer; try again in a minute"), nil
		}
		summary = "Saved CLOUDFLARE_API_TOKEN for " + account
	}
	if err := s.record(ctx, user.ID, "integration.set", summary); err != nil {
		return nil, err
	}
	s.changed()
	return SetIntegration204Response{}, nil
}

// cloudflareRefusal is what Cloudflare refused, as a form error reads.
func cloudflareRefusal(err error) (string, bool) {
	var cf *cloudflare.Error
	if !errors.As(err, &cf) {
		return "", false
	}
	msg := strings.Join(cf.Messages, "; ")
	switch cf.Status {
	case http.StatusNotFound, http.StatusUnprocessableEntity:
		return msg, true
	}
	if msg == "" {
		msg = fmt.Sprintf("it answered %d", cf.Status)
	}
	return "Cloudflare refused it: " + msg, true
}

// DeleteIntegration forgets a key. Forgetting CLOUDFLARE_API_TOKEN first
// deletes the tunnel and the records Meridian made.
func (s *server) DeleteIntegration(ctx context.Context, req DeleteIntegrationRequestObject) (DeleteIntegrationResponseObject, error) {
	user, _ := UserFrom(ctx)
	out := DeleteIntegration200JSONResponse{Left: []string{}}
	switch req.Key {
	case keyGitHub:
		if err := github.DeleteToken(ctx, s.Store); err != nil {
			return nil, err
		}
		if err := s.useGitHub(ctx); err != nil {
			return nil, err
		}
	case keyCloudflareToken:
		if s.Tunnels == nil {
			return out, nil
		}
		left, err := s.Tunnels.Disconnect(ctx)
		if err != nil {
			return nil, err
		}
		out.Left = append(out.Left, left...)
	default:
		return DeleteIntegration404JSONResponse{Error: "That key can't be removed."}, nil
	}
	if err := s.record(ctx, user.ID, "integration.removed", "Removed "+req.Key); err != nil {
		return nil, err
	}
	s.changed()
	return out, nil
}

// record keeps an event about Meridian's own settings.
func (s *server) record(ctx context.Context, actor int64, action, summary string) error {
	return s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		return events.Record(ctx, db.New(tx), events.Event{
			Action: action, ActorID: actor, Details: store.Details{"summary": summary}, At: s.clock(),
		})
	})
}
