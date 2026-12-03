package api

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/bigint/meridian/server/internal/cloudflare"
	"github.com/bigint/meridian/server/internal/events"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// normalDomain is raw as a domain is kept: lower case, without a scheme or
// a trailing dot. ok is false when it isn't a domain name.
func normalDomain(raw string) (string, bool) {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimPrefix(strings.TrimPrefix(d, "https://"), "http://")
	d = strings.TrimSuffix(strings.TrimSuffix(d, "/"), ".")
	if len(d) > 253 || !strings.Contains(d, ".") {
		return "", false
	}
	for _, label := range strings.Split(d, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return "", false
			}
		}
	}
	return d, true
}

func domainError(message string) AddServiceDomain422JSONResponse {
	return AddServiceDomain422JSONResponse{Errors: map[string][]string{"name": {message}}}
}

// AddServiceDomain serves a service on a domain of its own too. With
// Cloudflare connected, the token must see a zone it is in.
func (s *server) AddServiceDomain(ctx context.Context, req AddServiceDomainRequestObject) (AddServiceDomainResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	raw := ""
	if req.Body != nil {
		raw = req.Body.Name
	}
	if strings.TrimSpace(raw) == "" {
		return domainError("can't be blank"), nil
	}
	name, ok := normalDomain(raw)
	if !ok {
		return domainError("isn't a domain name, such as shop.example.com"), nil
	}
	q := db.New(s.Store.ReadDB())
	svc, err := q.GetService(ctx, req.Id)
	if errors.Is(err, sql.ErrNoRows) {
		return AddServiceDomain404JSONResponse{Error: msgNoService}, nil
	} else if err != nil {
		return nil, err
	}
	taken, err := q.DomainTaken(ctx, db.DomainTakenParams{Domain: sql.NullString{String: name, Valid: true}, Name: name})
	if err != nil {
		return nil, err
	}
	if taken {
		return domainError("is already a service's domain"), nil
	}
	if msg, err := s.zoneProblem(ctx, name); err != nil {
		return nil, err
	} else if msg != "" {
		return domainError(msg), nil
	}
	now := s.clock()
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if err := q.AddServiceDomain(ctx, db.AddServiceDomainParams{ServiceID: svc.ID, Name: name, CreatedAt: store.Time{Time: now}}); err != nil {
			return err
		}
		return events.Record(ctx, q, events.Event{Action: "service.domain_added", ActorID: user.ID, At: now,
			Subject: &events.Subject{Type: "Service", ID: svc.ID}, Details: store.Details{"summary": "Added " + name + " to " + svc.Name}})
	})
	if err != nil {
		return nil, err
	}
	s.changed()
	return AddServiceDomain204Response{}, nil
}

// zoneProblem says why Cloudflare can't serve name, when it is connected and
// the token sees no zone it is in; "" when it can, or isn't connected yet.
func (s *server) zoneProblem(ctx context.Context, name string) (string, error) {
	if s.Tunnels == nil {
		return "", nil
	}
	token, ok, err := cloudflare.Token(ctx, s.Store, s.Vault)
	if err != nil || !ok {
		return "", err
	}
	zones, err := s.Tunnels.Client(token).ListZones(ctx)
	if err != nil {
		s.Log.Warn("list Cloudflare zones", "error", err)
		return "Cloudflare didn't answer; try again in a minute", nil
	}
	if _, ok := cloudflare.ZoneFor(zones, name); !ok {
		return "isn't in a zone the Cloudflare token can see: add its domain to the Cloudflare account first", nil
	}
	return "", nil
}

// RemoveServiceDomain stops serving a service on one of its own domains.
func (s *server) RemoveServiceDomain(ctx context.Context, req RemoveServiceDomainRequestObject) (RemoveServiceDomainResponseObject, error) {
	user, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	name, _ := normalDomain(req.Name)
	now := s.clock()
	err = s.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		svc, err := q.GetService(ctx, req.Id)
		if err != nil {
			return err
		}
		n, err := q.DeleteServiceDomain(ctx, db.DeleteServiceDomainParams{ServiceID: svc.ID, Name: name})
		if err != nil {
			return err
		}
		if n == 0 {
			return sql.ErrNoRows
		}
		return events.Record(ctx, q, events.Event{Action: "service.domain_removed", ActorID: user.ID, At: now,
			Subject: &events.Subject{Type: "Service", ID: svc.ID}, Details: store.Details{"summary": "Removed " + name + " from " + svc.Name}})
	})
	if errors.Is(err, sql.ErrNoRows) {
		return RemoveServiceDomain404JSONResponse{Error: "That domain isn't one of the service's."}, nil
	} else if err != nil {
		return nil, err
	}
	s.changed()
	return RemoveServiceDomain204Response{}, nil
}
