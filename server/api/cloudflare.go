package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/cloudflare"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/model"
)

func (s *AppState) cloudflareRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/cloudflare", Handler: s.handleCloudflareGet},
		{Pattern: "PUT /api/cloudflare/token", Handler: s.handleCloudflareTokenSet},
		{Pattern: "DELETE /api/cloudflare/token", Handler: s.handleCloudflareTokenDelete},
	}
}

// handleCloudflareGet is the token, the tunnel, and every service's domain with its DNS record.
func (s *AppState) handleCloudflareGet(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	db := s.Store.Read()
	tunnel, err := cloudflare.SavedTunnel(ctx, db)
	if err != nil {
		return err
	}
	tokenSet, err := cloudflare.HasToken(ctx, db)
	if err != nil {
		return err
	}
	last, err := s.Cloudflare.Last(ctx)
	if err != nil {
		return err
	}
	records, err := cloudflare.DNSRecords(ctx, db)
	if err != nil {
		return err
	}
	made := map[string]string{}
	for _, record := range records {
		made[record.Name] = record.Content
	}
	owned, err := cloudflare.OwnedDomains(ctx, db)
	if err != nil {
		return err
	}
	domains := make([]model.CloudflareDomain, 0, len(owned))
	for _, d := range owned {
		var target *string
		if t, ok := last.Targets[d.Name]; ok {
			target = &t
		}
		dns, dnsError := dnsState(tokenSet, last, target, made, d.Name)
		domains = append(domains, model.CloudflareDomain{
			Name:        d.Name,
			ServiceID:   d.ServiceID,
			ServiceName: d.ServiceName,
			ProjectID:   d.ProjectID,
			ProjectName: d.ProjectName,
			DNS:         dns,
			DNSError:    dnsError,
			Target:      target,
		})
	}
	status, tone, problems := cloudflareOverall(tokenSet, tunnel, last.Problems)
	var shown *model.CloudflareTunnel
	if tunnel != nil {
		shown = &model.CloudflareTunnel{
			Name:        tunnel.Name,
			Status:      tunnel.Status,
			Connections: int(tunnel.Connections),
			Error:       tunnel.Error,
			CheckedAt:   tunnel.CheckedAt,
		}
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.Cloudflare{
		TokenSet: tokenSet,
		Status:   status,
		Tone:     tone,
		Problems: problems,
		Tunnel:   shown,
		Domains:  domains,
	})
}

func dnsState(tokenSet bool, last cloudflare.Status, target *string, made map[string]string, name string) (*model.DnsState, *string) {
	if !tokenSet {
		return nil, nil
	}
	if problem, ok := last.Domains[name]; ok {
		return new(model.DnsStateProblem), &problem
	}
	if slices.Contains(last.Outside, name) {
		return new(model.DnsStateOutside), nil
	}
	if content, ok := made[name]; ok && target != nil && content == *target {
		return new(model.DnsStateOk), nil
	}
	return new(model.DnsStatePending), nil
}

func cloudflareOverall(tokenSet bool, tunnel *cloudflare.Tunnel, lastProblems []string) (*string, *model.Tone, []string) {
	var status *string
	var tone *model.Tone
	problems := []string{}
	if !tokenSet {
		return status, tone, problems
	}
	if tunnel == nil || tunnel.TunnelID == nil {
		status = new("Making the tunnel")
		tone = new(model.ToneWarn)
	} else {
		word := "connections"
		if tunnel.Connections == 1 {
			word = "connection"
		}
		checked := "not checked yet"
		if tunnel.Status != nil {
			checked = *tunnel.Status
		}
		status = new(fmt.Sprintf("Tunnel %s, %d %s", checked, tunnel.Connections, word))
		if tunnel.Status != nil && *tunnel.Status == "healthy" {
			tone = new(model.ToneOk)
		} else {
			tone = new(model.ToneWarn)
		}
	}
	if tunnel != nil && tunnel.Error != nil {
		problems = append(problems, "Tunnel: "+*tunnel.Error)
	}
	problems = append(problems, lastProblems...)
	if len(problems) > 0 {
		tone = new(model.ToneBad)
	}
	return status, tone, problems
}

func cloudflareValueError(message string) error {
	return form.Invalid("value", message)
}

// handleCloudflareTokenSet checks the token with Cloudflare, then keeps it sealed.
func (s *AppState) handleCloudflareTokenSet(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	body, err := httpapi.ReadJSON[model.CloudflareToken](r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	value := strings.TrimSpace(body.Value)
	if value == "" {
		return cloudflareValueError("can't be blank")
	}
	if err := s.Cloudflare.SaveToken(ctx, value); err != nil {
		return cloudflareRefused(err)
	}
	err = audit.RecordAlone(ctx, s.Store, me.User.Actor(), "cloudflare.token_set",
		audit.Target{}, map[string]any{})
	if err != nil {
		return err
	}
	s.Live.Changed([]hub.Topic{hub.TopicSettings})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func cloudflareRefused(err error) error {
	var refusal *cloudflare.Error
	if !errors.As(err, &refusal) {
		slog.Warn("save the Cloudflare token", "error", err.Error())
		return cloudflareValueError("Cloudflare didn't answer; try again in a minute")
	}
	message := strings.Join(refusal.Messages, "; ")
	switch {
	case refusal.Status == 404 || refusal.Status == 422:
		return cloudflareValueError(message)
	case message == "":
		return cloudflareValueError(fmt.Sprintf("Cloudflare refused it: it answered %d", refusal.Status))
	}
	return cloudflareValueError("Cloudflare refused it: " + message)
}

// handleCloudflareTokenDelete forgets the token, after deleting the tunnel and records Meridian
// made.
func (s *AppState) handleCloudflareTokenDelete(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	left, err := s.Cloudflare.Disconnect(ctx)
	if err != nil {
		return err
	}
	err = audit.RecordAlone(ctx, s.Store, me.User.Actor(), "cloudflare.token_delete",
		audit.Target{}, map[string]any{})
	if err != nil {
		return err
	}
	s.Live.Changed([]hub.Topic{hub.TopicSettings})
	return httpapi.WriteJSON(w, http.StatusOK, model.CloudflareRemoved{Left: left})
}
