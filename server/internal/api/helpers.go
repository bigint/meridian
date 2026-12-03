package api

import (
	"context"
	"errors"
	"time"

	"github.com/bigint/meridian/server/internal/auth"
)

var errNotFound = errors.New("not found")

func (s *server) clock() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *server) actor(ctx context.Context) (auth.User, error) {
	u, ok := UserFrom(ctx)
	if !ok {
		return auth.User{}, errors.New("action: no user in the context")
	}
	return u, nil
}

// changed tells other open pages that something they show moved.
func (s *server) changed() {
	if s.Live != nil {
		s.Live.Changed()
	}
	// A service placed, moved or gone changes its DNS record.
	if s.Tunnels != nil {
		s.Tunnels.Kick()
	}
}
