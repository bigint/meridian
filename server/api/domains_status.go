package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/publicsuffix"

	"github.com/bigint/meridian/server/acme"
	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/edge"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

// isApex is whether name is a registrable domain itself, such as example.com or example.co.uk,
// which can't hold a CNAME.
func isApex(name string) bool {
	registrable, err := publicsuffix.EffectiveTLDPlusOne(name)
	return err == nil && registrable == name
}

// recordHints are the records that send name to the edge address: a CNAME, or at an apex an
// ALIAS, with A records to each nameserver's address where the DNS host has no ALIAS.
func recordHints(name string, address string, nameservers []edge.NS) (records, anchors []model.DNSRecordHint) {
	records, anchors = []model.DNSRecordHint{}, []model.DNSRecordHint{}
	if address == "" {
		return records, anchors
	}
	if !isApex(name) {
		return append(records, model.DNSRecordHint{Type: "CNAME", Name: name, Value: address}), anchors
	}
	records = append(records, model.DNSRecordHint{Type: "ALIAS", Name: name, Value: address})
	for _, ns := range nameservers {
		anchors = append(anchors, model.DNSRecordHint{Type: "A", Name: name, Value: ns.IPv4.String()})
	}
	return records, anchors
}

// edgeName is whether name is the edge address or one of its own names, such as its nameservers.
func edgeName(name string, address string) bool {
	return address != "" && (name == address || strings.HasSuffix(name, "."+address))
}

// handleServiceDomains is each of a service's domains, with its certificate and the records to set.
func (s *AppState) handleServiceDomains(w http.ResponseWriter, r *http.Request) error {
	if _, err := signedIn(r); err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	db := s.Store.Read()
	settings, err := edge.Load(ctx, db)
	if err != nil {
		return err
	}
	all, err := servers.AliveIn(ctx, db, nil)
	if err != nil {
		return err
	}
	nameservers := edge.Nameservers(all, settings.Address)
	rows, err := db.Query(ctx,
		`SELECT service_domains.name, certificates.state, certificates.not_after,
		        certificates.last_error, certificates.next_try_at
		 FROM service_domains
		 LEFT JOIN certificates ON certificates.name = service_domains.name
		 WHERE service_domains.service_id = $1
		 ORDER BY service_domains.created_at, service_domains.name`, id)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.ServiceDomain, error) {
		var domain model.ServiceDomain
		var state *string
		var notAfter, nextTry *time.Time
		var lastError *string
		if err := row.Scan(&domain.Name, &state, &notAfter, &lastError, &nextTry); err != nil {
			return domain, err
		}
		if state != nil {
			certificate := &model.DomainCertificate{
				State:     model.CertificateState(*state),
				NotAfter:  notAfter,
				LastError: lastError,
			}
			if nextTry != nil && nextTry.Year() < 9999 {
				certificate.NextTryAt = nextTry
			}
			domain.Certificate = certificate
		}
		domain.Records, domain.Anchors = recordHints(domain.Name, settings.Address, nameservers)
		return domain, nil
	})
	if err != nil {
		return err
	}
	if out == nil {
		out = []model.ServiceDomain{}
	}
	return httpapi.WriteJSON(w, http.StatusOK, out)
}

// handleServiceDomainCheck has Meridian look at a domain again now: its owner changed its DNS.
func (s *AppState) handleServiceDomainCheck(w http.ResponseWriter, r *http.Request) error {
	if _, err := atLeast(r, auth.RoleMember); err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	name, _ := normalDomain(r.PathValue("name"))
	ctx := r.Context()
	tx, err := s.Store.Shared(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var exists bool
	err = tx.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM service_domains WHERE service_id = $1 AND name = $2)", id, name).
		Scan(&exists)
	if err != nil {
		return err
	}
	if !exists {
		return httpapi.ErrNotFound("domain")
	}
	if err := acme.CheckNow(ctx, tx, name, store.Now()); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed(append(s.World.ServiceTopics(id), hub.TopicSettings))
	w.WriteHeader(http.StatusNoContent)
	return nil
}
