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
	token, ok := Bearer(headers)
	if !ok {
		return nil, nil
	}
	found, err := agents.Find(ctx, st.Read(), token)
	if err != nil {
		return nil, fmt.Errorf("join: %w", err)
	}
	if found == nil || found.ServerID == nil {
		return nil, nil
	}
	server, err := Get(ctx, st.Read(), *found.ServerID)
	if err != nil {
		return nil, fmt.Errorf("join: %w", err)
	}
	if server == nil || server.DeletedAt != nil {
		return nil, nil
	}
	return server, nil
}

// Bearer is the token of an `Authorization: Bearer` header.
func Bearer(headers http.Header) (string, bool) {
	values := headers.Values("Authorization")
	if len(values) == 0 {
		return "", false
	}
	value := values[0]
	// Only visible ASCII reads as text.
	for i := range len(value) {
		c := value[i]
		if c != '\t' && (c < 32 || c > 126) {
			return "", false
		}
	}
	scheme, token, ok := strings.Cut(value, " ")
	if !ok || !strings.EqualFold(scheme, "bearer") {
		return "", false
	}
	return strings.TrimSpace(token), true
}
