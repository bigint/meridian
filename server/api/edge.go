package api

import (
	"net/http"
	"strings"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/edge"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

func (s *AppState) edgeRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/edge", Handler: s.handleEdgeGet},
		{Pattern: "PUT /api/edge", Handler: s.handleEdgeAddressSet},
	}
}

// handleEdgeGet is the edge address, its nameservers, and the records that delegate it to them.
func (s *AppState) handleEdgeGet(w http.ResponseWriter, r *http.Request) error {
	if _, err := signedIn(r); err != nil {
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
	names := map[string]string{}
	for _, server := range all {
		names[server.ID.String()] = server.Name
	}
	out := model.Edge{Nameservers: []model.EdgeNameserver{}, Records: []model.DNSRecordHint{}}
	if settings.Address != "" {
		out.Address = &settings.Address
	}
	nameservers := edge.Nameservers(all, settings.Address)
	for _, ns := range nameservers {
		shown := model.EdgeNameserver{
			Name:       ns.Name,
			ServerID:   ns.Server.String(),
			ServerName: names[ns.Server.String()],
			IPv4:       ns.IPv4.String(),
		}
		if ns.IPv6 != nil {
			ipv6 := ns.IPv6.String()
			shown.IPv6 = &ipv6
		}
		out.Nameservers = append(out.Nameservers, shown)
		out.Records = append(out.Records, model.DNSRecordHint{Type: "NS", Name: settings.Address, Value: ns.Name})
	}
	// IPv4 glue only: edges take visitors and answer DNS on IPv4.
	for _, ns := range nameservers {
		out.Records = append(out.Records, model.DNSRecordHint{Type: "A", Name: ns.Name, Value: ns.IPv4.String()})
	}
	return httpapi.WriteJSON(w, http.StatusOK, out)
}

// handleEdgeAddressSet sets the name every domain points at.
func (s *AppState) handleEdgeAddressSet(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	body, err := httpapi.ReadJSON[model.EdgeAddressInput](r)
	if err != nil {
		return err
	}
	if strings.TrimSpace(body.Address) == "" {
		return form.Invalid("address", "can't be blank")
	}
	address, ok := normalDomain(body.Address)
	if !ok {
		return form.Invalid("address", "isn't a domain name, such as edge.example.com")
	}
	if host := s.Config.URL.Hostname(); host != "" && strings.EqualFold(host, address) {
		return form.Invalid("address", "is Meridian's own address")
	}
	ctx := r.Context()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var taken bool
	err = tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM service_domains
           WHERE name = $1 OR name LIKE '%.' || $1)`, address).Scan(&taken)
	if err != nil {
		return err
	}
	if taken {
		return form.Invalid("address", "is a service's domain, or holds one")
	}
	if err := edge.SaveAddress(ctx, tx, address, store.Now()); err != nil {
		return err
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "edge.address_set", audit.Target{},
		map[string]any{"address": address})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed([]hub.Topic{hub.TopicSettings})
	w.WriteHeader(http.StatusNoContent)
	return nil
}
