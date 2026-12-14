package servers

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/bigint/meridian/server/agents"
	"github.com/bigint/meridian/server/store"
)

// ServerFor is the live server whose agent token the request carries; nil when there is none.
func ServerFor(ctx context.Context, headers http.Header, st *store.Store) (*Server, error) {
	_, server, err := TokenFor(ctx, headers, st)
	return server, err
}

// TokenFor is the agent token the request carries and its live server; nil when there is none.
func TokenFor(ctx context.Context, headers http.Header, st *store.Store) (*agents.Token, *Server, error) {
	bearer, ok := Bearer(headers)
	if !ok {
		return nil, nil, nil
	}
	token, err := agents.Find(ctx, st.Read(), bearer)
	if err != nil {
		return nil, nil, fmt.Errorf("servers: find token: %w", err)
	}
	if token == nil || token.ServerID == nil {
		return nil, nil, nil
	}
	server, err := Get(ctx, st.Read(), *token.ServerID)
	if err != nil {
		return nil, nil, fmt.Errorf("servers: find server: %w", err)
	}
	if server == nil || server.DeletedAt != nil {
		return nil, nil, nil
	}
	return token, server, nil
}

// Bearer is the token of an `Authorization: Bearer` header.
func Bearer(headers http.Header) (string, bool) {
	scheme, token, ok := strings.Cut(headers.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "bearer") {
		return "", false
	}
	return strings.TrimSpace(token), true
}
