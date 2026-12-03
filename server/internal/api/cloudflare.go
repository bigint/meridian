package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/bigint/meridian/server/internal/cloudflare"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// GetCloudflare is Cloudflare's state: the zone, each node's tunnel, the
// records Meridian made, and what the last pass couldn't do.
func (s *server) GetCloudflare(ctx context.Context, _ GetCloudflareRequestObject) (GetCloudflareResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	out := GetCloudflare200JSONResponse{
		CanConnect: s.Vault != nil && s.Tunnels != nil,
		Problems:   []string{}, Tunnels: []CloudflareTunnel{}, Records: []CloudflareRecord{},
	}
	row, err := q.GetCloudflare(ctx)
	switch {
	case err == nil:
		out.Connected, out.ZoneName, out.AccountId = true, &row.ZoneName, &row.AccountID
	case !errors.Is(err, sql.ErrNoRows):
		return nil, err
	default:
		return out, nil
	}
	if s.Tunnels != nil {
		last := s.Tunnels.Last()
		if !last.At.IsZero() {
			at := last.At.UTC()
			out.CheckedAt = &at
		}
		out.Problems = append(out.Problems, last.Problems...)
	}
	tunnels, err := q.ListTunnels(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range tunnels {
		if t.ServerDeletedAt.Valid {
			continue
		}
		out.Tunnels = append(out.Tunnels, CloudflareTunnel{
			Server: NamedRef{Id: t.ServerID, Name: t.ServerName}, Name: t.Name, TunnelId: nullString(t.TunnelID),
			Status: nullString(t.Status), Connections: int(t.Connections), Error: nullString(t.Error), CheckedAt: nullTime(t.CheckedAt),
		})
	}
	records, err := q.ListDNSRecords(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range records {
		rec := CloudflareRecord{Name: r.Name, Project: nullString(r.ProjectName)}
		if r.ServiceID.Valid && r.ServiceName.Valid {
			rec.Service = &NamedRef{Id: r.ServiceID.Int64, Name: r.ServiceName.String}
		}
		out.Records = append(out.Records, rec)
	}
	return out, nil
}

// ConnectCloudflare checks the token against the zone and keeps both. A
// blank token keeps the one Meridian has, so the zone can change alone.
func (s *server) ConnectCloudflare(ctx context.Context, req ConnectCloudflareRequestObject) (ConnectCloudflareResponseObject, error) {
	user, _ := UserFrom(ctx)
	var in CloudflareRequest
	if req.Body != nil {
		in = *req.Body
	}
	if s.Vault == nil || s.Tunnels == nil {
		return ConnectCloudflare422JSONResponse{Errors: map[string][]string{"api_token": {"can't be kept without MERIDIAN_SECRETS_KEY"}}}, nil
	}
	token := strings.TrimSpace(in.ApiToken)
	zone := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in.Zone), "."))
	invalid := map[string][]string{}
	if zone == "" {
		invalid["zone"] = []string{"can't be blank"}
	}
	if token == "" {
		have, err := cloudflare.Load(ctx, s.Store, s.Vault)
		switch {
		case errors.Is(err, cloudflare.ErrNotConnected):
			invalid["api_token"] = []string{"can't be blank"}
		case err != nil:
			return nil, err
		default:
			token = have.Token
		}
	}
	if len(invalid) > 0 {
		return ConnectCloudflare422JSONResponse{Errors: invalid}, nil
	}
	settings, err := s.Tunnels.Connect(ctx, token, zone)
	var cf *cloudflare.Error
	switch {
	case errors.As(err, &cf) && cf.Status == http.StatusNotFound:
		return ConnectCloudflare422JSONResponse{Errors: map[string][]string{"zone": {strings.Join(cf.Messages, "; ")}}}, nil
	case errors.As(err, &cf):
		return ConnectCloudflare422JSONResponse{Errors: map[string][]string{"api_token": {"was refused by Cloudflare: " + strings.Join(cf.Messages, "; ")}}}, nil
	case err != nil:
		s.Log.Warn("connect Cloudflare", "error", err)
		return ConnectCloudflare422JSONResponse{Errors: map[string][]string{"api_token": {"Cloudflare didn't answer; try again in a minute"}}}, nil
	}
	if err := s.record(ctx, user.ID, "cloudflare.connected", "Connected Cloudflare for "+settings.ZoneName); err != nil {
		return nil, err
	}
	s.changed()
	return ConnectCloudflare204Response{}, nil
}

// DisconnectCloudflare deletes what Meridian made at Cloudflare and forgets
// the token, the zone and the domains in it.
func (s *server) DisconnectCloudflare(ctx context.Context, _ DisconnectCloudflareRequestObject) (DisconnectCloudflareResponseObject, error) {
	user, _ := UserFrom(ctx)
	out := DisconnectCloudflare200JSONResponse{Left: []string{}}
	if s.Tunnels == nil {
		return out, nil
	}
	left, err := s.Tunnels.Disconnect(ctx)
	if err != nil {
		return nil, err
	}
	out.Left = append(out.Left, left...)
	if err := s.record(ctx, user.ID, "cloudflare.disconnected", "Disconnected Cloudflare"); err != nil {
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
