package cloudflare

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// want is where a domain's record must be, and for which service.
type want struct {
	Zone    string
	Service uuid.UUID
}

// records points every domain's record at target, the tunnel's.
func (p *pass) records(ctx context.Context, zones []zone, target string) error {
	wanted, err := p.wanted(ctx, zones)
	if err != nil {
		return err
	}
	p.formerEdge, err = formerEdge(ctx, p.store.Read())
	if err != nil {
		return storeError(err)
	}
	have, err := p.kept(ctx, zones, wanted)
	if err != nil {
		return err
	}
	drifted, err := p.drifted(ctx, have, target)
	if err != nil {
		return err
	}

	for _, name := range slices.Sorted(maps.Keys(wanted)) {
		want := wanted[name]
		p.targets[name] = target
		kept, isKept := have[name]
		if isKept && kept.Content == target && kept.ServiceID != nil && *kept.ServiceID == want.Service &&
			!drifted[kept.RecordID] {
			continue
		}
		var made *record
		if isKept {
			made, err = p.cf.putCname(ctx, want.Zone, kept.RecordID, name, target)
			if notFound(err) {
				// Deleted at Cloudflare since it was listed: make it again.
				if err := p.forget(ctx, kept); err != nil {
					return err
				}
				made, err = p.create(ctx, name, want.Zone, target)
			}
		} else {
			made, err = p.create(ctx, name, want.Zone, target)
		}
		if err != nil {
			p.domainProblem(name, fmt.Sprintf("%s: %s", name, err.Error()))
			continue
		}
		if made == nil {
			continue
		}
		record := madeRecord{
			ZoneID:    want.Zone,
			Name:      name,
			RecordID:  made.ID,
			Content:   target,
			ServiceID: want.Service,
		}
		if err := p.keepRecord(ctx, record); err != nil {
			return storeError(err)
		}
		p.moved = true
	}
	return nil
}

// keepRecord saves a record Meridian made, in a write of its own.
func (p *pass) keepRecord(ctx context.Context, record madeRecord) error {
	tx, err := p.store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := putDNSRecord(ctx, tx, record); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// kept is the saved records the wanted domains still use, by name; the rest are deleted.
func (p *pass) kept(ctx context.Context, zones []zone, wanted map[string]want) (map[string]DNSRecord, error) {
	visible := map[string]bool{}
	for _, z := range zones {
		visible[z.ID] = true
	}
	have := map[string]DNSRecord{}
	rows, err := DNSRecords(ctx, p.store.Read())
	if err != nil {
		return nil, storeError(err)
	}
	for _, row := range rows {
		if !visible[row.ZoneID] {
			// Out of the token's reach: deleting it would fail on every pass.
			p.problem(fmt.Sprintf(
				"%s is in a zone the token can no longer see: delete its record in Cloudflare by hand",
				row.Name))
			if err := p.forget(ctx, row); err != nil {
				return nil, err
			}
			continue
		}
		if w, ok := wanted[row.Name]; ok && w.Zone == row.ZoneID {
			have[row.Name] = row
			continue
		}
		if err := p.cf.deleteRecord(ctx, row.ZoneID, row.RecordID); err != nil {
			p.domainProblem(row.Name, fmt.Sprintf("%s wasn't deleted: %s", row.Name, err.Error()))
			continue
		}
		if err := p.forget(ctx, row); err != nil {
			return nil, err
		}
	}
	return have, nil
}

func (p *pass) wanted(ctx context.Context, zones []zone) (map[string]want, error) {
	wanted := map[string]want{}
	domains, err := OwnedDomains(ctx, p.store.Read())
	if err != nil {
		return nil, storeError(err)
	}
	for _, domain := range domains {
		name := domain.Name
		zone, ok := zoneFor(zones, name)
		switch {
		case !ok:
			p.outside[name] = true
		case zone.Account.ID != p.account:
			p.domainProblem(name, fmt.Sprintf(
				"%s is in another Cloudflare account than the tunnel; save CLOUDFLARE_API_TOKEN again", name))
		default:
			wanted[name] = want{Zone: zone.ID, Service: domain.ServiceID}
		}
	}
	return wanted, nil
}

// ours is whether Meridian may change a record it finds: one it made, or one that still points at
// its former edge address, which answers nothing now.
func (p *pass) ours(found *record) bool {
	if found.Kind != "CNAME" {
		return false
	}
	if found.Comment == recordComment {
		return true
	}
	return p.formerEdge != "" && strings.EqualFold(strings.TrimSuffix(found.Content, "."), p.formerEdge)
}

// create makes the domain's record. Nil, with no error, when a record Meridian may not change is in
// the way (that is a problem of the domain already).
func (p *pass) create(ctx context.Context, name string, zone string, target string) (*record, error) {
	found, err := p.cf.findRecord(ctx, zone, name)
	if err != nil {
		return nil, err
	}
	id := ""
	if found != nil {
		if !p.ours(found) {
			p.domainProblem(name, fmt.Sprintf(
				"%s already has a %s record Meridian didn't make; delete it in Cloudflare to serve the service there",
				name, found.Kind))
			return nil, nil
		}
		id = found.ID
	}
	return p.cf.putCname(ctx, zone, id, name, target)
}

// drifted is the records whose zone lists them changed by hand. A zone that can't be listed is a
// problem, and its records are taken as kept; records gone from a listed zone are forgotten.
func (p *pass) drifted(ctx context.Context, have map[string]DNSRecord, target string) (map[string]bool, error) {
	zoneSet := map[string]bool{}
	for _, r := range have {
		zoneSet[r.ZoneID] = true
	}
	drifted := map[string]bool{}
	var missing []DNSRecord
	for _, zone := range slices.Sorted(maps.Keys(zoneSet)) {
		records, err := p.cf.listRecords(ctx, zone)
		if err != nil {
			p.problem(fmt.Sprintf("The records in zone %s couldn't be read: %s", zone, err.Error()))
			continue
		}
		listed := map[string]record{}
		for _, r := range records {
			listed[r.ID] = r
		}
		for _, row := range have {
			if row.ZoneID != zone {
				continue
			}
			r, ok := listed[row.RecordID]
			switch {
			case !ok:
				missing = append(missing, row)
			case r.Kind != "CNAME" || r.Content != target || !r.Proxied:
				drifted[row.RecordID] = true
			}
		}
	}
	for _, row := range missing {
		delete(have, row.Name)
		if err := p.forget(ctx, row); err != nil {
			return nil, err
		}
	}
	return drifted, nil
}

func (p *pass) forget(ctx context.Context, row DNSRecord) error {
	tx, err := p.store.Write(ctx)
	if err != nil {
		return storeError(err)
	}
	defer tx.Rollback(context.Background())
	if err := deleteDNSRecord(ctx, tx, row.ID); err != nil {
		return storeError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return storeError(err)
	}
	p.moved = true
	return nil
}
