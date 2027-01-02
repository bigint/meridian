package cloudflare

// Records changed or deleted by hand at Cloudflare are put back; only Meridian's own record failing
// ends a pass early.

import (
	"context"
	"fmt"
	"time"

	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
	"github.com/bigint/meridian/server/world"
)

// unreported is when each of the tunnel's connectors no node reports was first found.
type unreported map[string]time.Time

// pass is one look at Cloudflare, putting the tunnel and the records right.
type pass struct {
	store      *store.Store
	vault      *vault.Vault
	world      *world.World
	account    string
	cf         *client
	unreported unreported
	problems   []string
	domains    map[string]string
	targets    map[string]string
	// The edge address of a Meridian that was its own edge; "" when it never was.
	formerEdge string
	// A set: each domain served with no record of Meridian's.
	outside map[string]bool
	moved   bool
}

func newPass(s *store.Store, v *vault.Vault, w *world.World, account string, cf *client, unreported unreported) *pass {
	return &pass{
		store:      s,
		vault:      v,
		world:      w,
		account:    account,
		cf:         cf,
		unreported: unreported,
		problems:   []string{},
		domains:    map[string]string{},
		targets:    map[string]string{},
		outside:    map[string]bool{},
	}
}

func (p *pass) problem(message string) {
	p.problems = append(p.problems, message)
}

func (p *pass) domainProblem(name string, message string) {
	p.domains[name] = message
	p.problems = append(p.problems, message)
}

func (p *pass) run(ctx context.Context) error {
	zones, err := p.cf.listZones(ctx)
	if err != nil {
		p.problem(fmt.Sprintf("The zones the token can see couldn't be read: %s", err.Error()))
		return nil
	}
	kept, err := SavedTunnel(ctx, p.store.Read())
	if err != nil {
		return storeError(err)
	}
	// No tunnel is made before there is an edge to run its connector.
	if p.edges() == 0 && kept == nil {
		return nil
	}
	target, connected, err := p.tunnel(ctx, kept)
	if err != nil || target == "" {
		return err
	}
	if err := p.records(ctx, zones, target); err != nil {
		return err
	}
	if !connected && len(p.targets) > 0 {
		p.problem("No edge server is connected to Cloudflare, so the public domains don't answer: " +
			"check that an edge server is online, or turn edge on for one that is")
	}
	return nil
}

// edges counts the edges, and warns of those past the connector limit.
func (p *pass) edges() int {
	edges := 0
	for _, n := range p.world.Targets.Fleet.Nodes {
		if n.IsEdge() {
			edges++
		}
	}
	if edges > world.MaxConnectors {
		p.problem(fmt.Sprintf("%d edges; %d run the tunnel's connector", edges, world.MaxConnectors))
	}
	return edges
}

// tunnel is the tunnel's target, and whether a connector is connected to it; the target is "" when
// there is no tunnel to point records at this pass.
func (p *pass) tunnel(ctx context.Context, kept *Tunnel) (target string, connected bool, err error) {
	row := kept
	if kept != nil && kept.AccountID != p.account {
		if err := p.dropTunnel(ctx, kept); err != nil {
			p.problem(fmt.Sprintf(
				"The tunnel %s in the old account wasn't deleted: %s; delete it in Cloudflare",
				kept.Name, err.Error()))
			if err := p.forgetTunnel(ctx); err != nil {
				return "", false, storeError(err)
			}
		}
		row = nil
	}
	if row == nil {
		row, err = p.newRow(ctx)
		if err != nil {
			return "", false, err
		}
	}
	var tunnelID string
	if row.TunnelID != nil {
		tunnelID = *row.TunnelID
	} else {
		id, err := p.makeTunnel(ctx, row)
		if err != nil {
			p.note(ctx, row, err)
			p.problem(fmt.Sprintf("No tunnel yet: %s", err.Error()))
			return "", false, nil
		}
		p.moved = true
		tunnelID = id
	}
	// Unread, it is taken as connected as it last was.
	connected = row.Connections > 0
	seen, err := p.check(ctx, row, tunnelID)
	switch {
	case err != nil:
		p.problem(fmt.Sprintf("The tunnel's status couldn't be read: %s", err.Error()))
	case seen == nil:
		p.problem("The tunnel was deleted at Cloudflare; Meridian makes it again")
		return "", false, nil
	default:
		connected = len(seen.Connections) > 0
	}
	due, err := rotationDue(ctx, p.store.Read())
	if err != nil {
		return "", false, storeError(err)
	}
	if due {
		if err := p.rotate(ctx, tunnelID); err != nil {
			p.problem(fmt.Sprintf(
				"The tunnel's token wasn't changed after a node lost its access: %s", err.Error()))
		} else {
			p.moved = true
		}
	} else if seen != nil {
		if err := p.retire(ctx, row, tunnelID, seen); err != nil {
			p.problem(fmt.Sprintf(
				"The tunnel's connectors that no live node runs with its token weren't hung up: %s",
				err.Error()))
		}
	}
	return tunnelTarget(tunnelID), connected, nil
}

// forgetTunnel deletes the kept tunnel row in a write of its own.
func (p *pass) forgetTunnel(ctx context.Context) error {
	tx, err := p.store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := deleteTunnelRow(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
