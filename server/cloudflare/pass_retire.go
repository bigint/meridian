package cloudflare

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/world"
)

// Past it, a live node's old-token connector is hung up once any new-token connector serves.
const staleFor = 10 * time.Minute

// Longer than a report takes from its look at the connectors to Meridian taking it: 30 s request
// plus the look.
const reportLag = time.Minute

// retire hangs up the tunnel's connectors no live node runs with its token. It tells whose each
// connector is by reported id and token hash, never by address or connect time.
func (p *pass) retire(ctx context.Context, row *Tunnel, tunnelID string, tunnel *apiTunnel) error {
	if row.Token == nil {
		return nil
	}
	token, err := world.OpenTunnelToken(p.vault, row.Token)
	if err != nil {
		return err
	}
	current := proto.TokenHash(token)
	// Read before the connectors: a report taken in between counts only on a later pass.
	reports, err := connectorReports(ctx, p.store.Read())
	if err != nil {
		return storeError(err)
	}
	// Nil while a node never reported, or there is no node.
	var allReported *time.Time
	for i, r := range reports {
		if r.ReportedAt == nil {
			allReported = nil
			break
		}
		if i == 0 || r.ReportedAt.Before(*allReported) {
			at := *r.ReportedAt
			allReported = &at
		}
	}
	reported, err := reportedConnectors(ctx, p.store.Read())
	if err != nil {
		return storeError(err)
	}
	connectors := tunnel.connectors()
	now := store.Now()
	unreported := p.unreported
	for id := range unreported {
		_, connected := connectors[id]
		_, isReported := reported[id]
		if !connected || isReported {
			delete(unreported, id)
		}
	}
	fresh := func(c reportedConnector) bool {
		return c.Live && c.TokenHash == current
	}
	serving := map[uuid.UUID]bool{}
	for id, serves := range connectors {
		if !serves {
			continue
		}
		if c, ok := reported[id]; ok && fresh(c) {
			serving[c.ServerID] = true
		}
	}
	overdue := now.Sub(row.UpdatedAt) > staleFor
	var hangUp []string
	waiting := 0
	lagging := map[string]bool{}
	for _, id := range sortedKeys(connectors) {
		stale := false
		c, ok := reported[id]
		switch {
		case ok && fresh(c):
			continue
		case ok && !c.Live:
			stale = true
		case ok:
			stale = len(serving) > 0 && (overdue || serving[c.ServerID])
		default:
			since, seen := unreported[id]
			if !seen {
				since = now
				unreported[id] = now
			}
			vouched := allReported != nil && allReported.Sub(since) >= reportLag
			if !vouched && now.Sub(since) > staleFor {
				for _, r := range reports {
					if r.ReportedAt == nil || r.ReportedAt.Sub(since) < reportLag {
						lagging[r.Name] = true
					}
				}
			}
			stale = len(serving) > 0 && vouched
		}
		if stale {
			hangUp = append(hangUp, id)
		} else {
			waiting++
		}
	}
	p.stillServing(serving, waiting, overdue, lagging)
	return p.hangUp(ctx, tunnelID, hangUp, unreported)
}

func (p *pass) stillServing(serving map[uuid.UUID]bool, waiting int, overdue bool, lagging map[string]bool) {
	if len(serving) == 0 && waiting > 0 && overdue {
		p.problem(fmt.Sprintf(
			"No node reports a connector with the tunnel's token that serves, so %d connector(s) no live node runs with it keep serving",
			waiting))
		return
	}
	if len(serving) > 0 && len(lagging) > 0 {
		names := sortedKeys(lagging)
		p.problem(fmt.Sprintf(
			"The tunnel's connectors that no node reports keep serving until every node reports its own; these haven't for a while: %s",
			strings.Join(names, ", ")))
	}
}

func (p *pass) hangUp(ctx context.Context, tunnelID string, hangUp []string, unreported unreported) error {
	account := p.settings.AccountID
	for _, clientID := range hangUp {
		if err := p.cf.dropConnector(ctx, account, tunnelID, clientID); err != nil {
			return err
		}
		delete(unreported, clientID)
	}
	if len(hangUp) > 0 {
		slog.Info("cloudflare: hung up the connectors no live node runs with the tunnel's token",
			"connectors", len(hangUp))
	}
	return nil
}
