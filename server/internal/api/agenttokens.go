package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

func (s *server) ListAgentTokens(ctx context.Context, _ ListAgentTokensRequestObject) (ListAgentTokensResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	tokens, err := q.ListAgentTokens(ctx)
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	servers, err := q.ListServersOrdered(ctx)
	if err != nil {
		return nil, fmt.Errorf("list servers: %w", err)
	}
	now := s.clock()
	version := s.Config.Version
	if version == "dev" {
		version = "latest"
	}
	meridianURL := ""
	if s.Config.URL != nil {
		meridianURL = strings.TrimSuffix(s.Config.URL.String(), "/")
	}
	out := AgentTokenList{
		Tokens: []AgentTokenInfo{}, Silent: []ServerSummary{}, Never: []ServerSummary{},
		// Servers join from Servers → Add server; a token here is for an
		// agent run by hand.
		// The mounts and the socket's group are install.sh's: the agent runs
		// as a non-root user and reads the host through /host.
		Install: fmt.Sprintf(`docker run -d --name meridian-agent --restart unless-stopped \
  -e MERIDIAN_URL=%s -e MERIDIAN_TOKEN=<token> \
  --group-add "$(stat -c %%g /var/run/docker.sock)" \
  -v /var/run/docker.sock:/var/run/docker.sock:ro -v /proc:/host/proc:ro \
  -v /etc/machine-id:/host/etc/machine-id:ro -v /etc/hostname:/host/etc/hostname:ro \
  ghcr.io/bigint/meridian-agent:%s`, meridianURL, version),
	}
	for _, t := range tokens {
		info := AgentTokenInfo{
			Id: t.ID, Label: t.Label, Fleet: t.Fleet, CreatedAt: t.CreatedAt.Time.UTC(),
			LastUsedAt: nullTime(t.LastUsedAt), RevokedAt: nullTime(t.RevokedAt),
		}
		if t.ServerID.Valid {
			info.Server = &NamedRef{Id: t.ServerID.Int64, Name: t.ServerName.String}
		}
		out.Tokens = append(out.Tokens, info)
	}
	for _, srv := range servers {
		switch {
		case !srv.LastSeenAt.Valid:
			out.Never = append(out.Never, serverSummary(srv, now))
		case ingest.Stale(srv, now):
			out.Silent = append(out.Silent, serverSummary(srv, now))
		}
	}
	if err := counted(ctx, q, now, out.Never); err != nil {
		return nil, err
	}
	if err := counted(ctx, q, now, out.Silent); err != nil {
		return nil, err
	}
	return ListAgentTokens200JSONResponse(out), nil
}

func (s *server) CreateAgentToken(ctx context.Context, req CreateAgentTokenRequestObject) (CreateAgentTokenResponseObject, error) {
	user, ok := UserFrom(ctx)
	if !ok {
		return nil, errors.New("create token: no user in the context")
	}
	in := orZero(req.Body)
	if errs := requireKeys(required("label", in.Label), required("fleet", in.Fleet)); len(errs) > 0 {
		return CreateAgentToken422JSONResponse{Errors: errs}, nil
	}
	label := strings.TrimSpace(in.Label.orZero())
	if label == "" {
		return CreateAgentToken422JSONResponse{Errors: map[string][]string{"label": {"can't be blank"}}}, nil
	}
	now := s.clock()
	var row db.AgentToken
	var token string
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		var err error
		if row, token, err = agents.Create(ctx, q, label, in.Fleet.orZero(), now); err != nil {
			return err
		}
		return events.Record(ctx, q, events.Event{
			Action: "agent_token.created", ActorID: user.ID, Subject: &events.Subject{Type: "AgentToken", ID: row.ID},
			Details: store.Details{"summary": "Created agent token “" + label + "”"}, At: now,
		})
	})
	if err != nil {
		return nil, err
	}
	return CreateAgentToken201JSONResponse{Id: row.ID, Token: token}, nil
}

func (s *server) RevokeAgentToken(ctx context.Context, req RevokeAgentTokenRequestObject) (RevokeAgentTokenResponseObject, error) {
	user, ok := UserFrom(ctx)
	if !ok {
		return nil, errors.New("revoke token: no user in the context")
	}
	now := s.clock()
	err := s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		row, revoked, err := agents.Revoke(ctx, q, req.Id, now)
		if errors.Is(err, agents.ErrNotFound) {
			return errNotFound
		} else if err != nil {
			return err
		}
		if !revoked {
			return nil // already revoked: nothing new to record
		}
		return events.Record(ctx, q, events.Event{
			Action: "agent_token.revoked", ActorID: user.ID, Subject: &events.Subject{Type: "AgentToken", ID: row.ID},
			Details: store.Details{"summary": "Revoked agent token “" + row.Label + "”"}, At: now,
		})
	})
	if errors.Is(err, errNotFound) {
		return RevokeAgentToken404JSONResponse{Error: "Not found."}, nil
	}
	if err != nil {
		return nil, err
	}
	// Its open lines close at once, rather than at the next recheck.
	if s.Live != nil {
		s.Live.DisconnectToken(req.Id)
	}
	return RevokeAgentToken204Response{}, nil
}
