package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/edge"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/store"
)

const (
	maxDomainName  = 253
	maxDomainLabel = 63
)

func (s *AppState) domainsRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "POST /api/services/{id}/domains", Handler: s.handleServiceDomainAdd},
		{Pattern: "DELETE /api/services/{id}/domains/{name}", Handler: s.handleServiceDomainRemove},
		{Pattern: "GET /api/services/{id}/domains", Handler: s.handleServiceDomains},
		{Pattern: "POST /api/services/{id}/domains/{name}/check", Handler: s.handleServiceDomainCheck},
	}
}

func normalDomain(raw string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(raw))
	bare := strings.TrimPrefix(lower, "https://")
	bare = strings.TrimPrefix(bare, "http://")
	bare = strings.TrimSuffix(bare, "/")
	name := strings.TrimSuffix(bare, ".")
	if len(name) > maxDomainName || !strings.Contains(name, ".") {
		return "", false
	}
	for _, label := range strings.Split(name, ".") {
		if !validLabel(label) {
			return "", false
		}
	}
	return name, true
}

func validLabel(label string) bool {
	if label == "" || len(label) > maxDomainLabel ||
		strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
		return false
	}
	for i := 0; i < len(label); i++ {
		b := label[i]
		if !(b >= 'a' && b <= 'z') && !(b >= '0' && b <= '9') && b != '-' {
			return false
		}
	}
	return true
}

func domainRefused(message string) error {
	return form.Invalid("name", message)
}

// handleServiceDomainAdd serves the service on a domain.
func (s *AppState) handleServiceDomainAdd(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.DomainInput](r)
	if err != nil {
		return err
	}
	if strings.TrimSpace(input.Name) == "" {
		return domainRefused("can't be blank")
	}
	name, ok := normalDomain(input.Name)
	if !ok {
		return domainRefused("isn't a domain name, such as shop.example.com")
	}
	// A service on Meridian's own name would sit on its origin, beside the session cookie.
	if host := s.Config.URL.Hostname(); host != "" && strings.EqualFold(host, name) {
		return domainRefused("is Meridian's own address")
	}
	ctx := r.Context()
	now := store.Now()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	settings, err := edge.Load(ctx, tx)
	if err != nil {
		return err
	}
	if edgeName(name, settings.Address) {
		return domainRefused("is Meridian's edge address")
	}
	_, err = tx.Exec(ctx,
		"INSERT INTO service_domains (service_id, name, created_at) VALUES ($1, $2, $3)",
		id, name, now)
	switch {
	case err == nil:
	case isUnique(err):
		return domainRefused("is already a service's domain")
	case isForeignKey(err):
		return httpapi.ErrNotFound("service")
	default:
		return err
	}
	target, err := audit.Service(ctx, tx, id)
	if err != nil {
		return err
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "domain.add", target,
		map[string]any{"name": name})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed(append(s.World.ServiceTopics(id), hub.TopicSettings))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleServiceDomainRemove stops serving the service on one of its own domains.
func (s *AppState) handleServiceDomainRemove(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	// A name that isn't a domain matches no row.
	name, _ := normalDomain(r.PathValue("name"))
	ctx := r.Context()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	done, err := tx.Exec(ctx,
		"DELETE FROM service_domains WHERE service_id = $1 AND name = $2", id, name)
	if err != nil {
		return err
	}
	if done.RowsAffected() == 0 {
		return httpapi.ErrNotFound("domain")
	}
	target, err := audit.Service(ctx, tx, id)
	if err != nil {
		return err
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "domain.remove", target,
		map[string]any{"name": name})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed(append(s.World.ServiceTopics(id), hub.TopicSettings))
	w.WriteHeader(http.StatusNoContent)
	return nil
}
