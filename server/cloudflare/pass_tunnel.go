package cloudflare

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"log/slog"

	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
	"github.com/bigint/meridian/server/world"
)

// rotate changes the tunnel's token. Old connectors keep their connections, and meridian-node stops
// the old one only once the new one connects, so no gap.
func (p *pass) rotate(ctx context.Context, tunnelID string) error {
	account := p.settings.AccountID
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	if err := p.cf.setTunnelSecret(ctx, account, tunnelID, base64.StdEncoding.EncodeToString(secret)); err != nil {
		return err
	}
	token, err := p.cf.tunnelToken(ctx, account, tunnelID)
	if err != nil {
		return err
	}
	sealed, err := p.vault.SealString(vault.BindingTunnelToken, token)
	if err != nil {
		return world.VaultError(err)
	}
	if err := p.setMade(ctx, &tunnelID, sealed); err != nil {
		return storeError(err)
	}
	slog.Info("cloudflare: the tunnel's token changed after a node lost its access")
	return nil
}

// setMade records the tunnel's id and sealed token, or none, in a write of its own.
func (p *pass) setMade(ctx context.Context, tunnelID *string, sealed []byte) error {
	tx, err := p.store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := setTunnelMade(ctx, tx, tunnelID, sealed, store.Now()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// newRow is named before Cloudflare makes the tunnel, so a pass that crashes after finds it by name.
func (p *pass) newRow(ctx context.Context) (*Tunnel, error) {
	suffix := make([]byte, 3)
	_, _ = rand.Read(suffix)
	name := "meridian-" + hex.EncodeToString(suffix)
	tx, err := p.store.Write(ctx)
	if err != nil {
		return nil, storeError(err)
	}
	defer tx.Rollback(context.Background())
	row, err := insertTunnel(ctx, tx, p.settings.AccountID, name, store.Now())
	if err != nil {
		return nil, storeError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, storeError(err)
	}
	return row, nil
}

// makeTunnel finds or makes the row's tunnel at Cloudflare, points it at the proxy and keeps its token.
func (p *pass) makeTunnel(ctx context.Context, row *Tunnel) (string, error) {
	account := p.settings.AccountID
	tunnel, err := p.cf.findTunnel(ctx, account, row.Name)
	if err != nil {
		return "", err
	}
	if tunnel == nil {
		tunnel, err = p.cf.createTunnel(ctx, account, row.Name)
		if err != nil {
			return "", err
		}
	}
	if err := p.cf.configureTunnel(ctx, account, tunnel.ID, origin); err != nil {
		return "", err
	}
	token, err := p.cf.tunnelToken(ctx, account, tunnel.ID)
	if err != nil {
		return "", err
	}
	sealed, err := p.vault.SealString(vault.BindingTunnelToken, token)
	if err != nil {
		return "", world.VaultError(err)
	}
	if err := p.setMade(ctx, &tunnel.ID, sealed); err != nil {
		return "", storeError(err)
	}
	return tunnel.ID, nil
}

// check reads the tunnel; nil when it is gone. A tunnel Cloudflare says is gone is looked for by
// name first: a new tunnel means a new token on every node.
func (p *pass) check(ctx context.Context, row *Tunnel, tunnelID string) (*apiTunnel, error) {
	account := p.settings.AccountID
	tunnel, err := p.cf.getTunnel(ctx, account, tunnelID)
	gone := false
	switch {
	case err == nil:
		gone = tunnel.deleted()
	case notFound(err):
		named, findErr := p.cf.findTunnel(ctx, account, row.Name)
		gone = findErr == nil && (named == nil || named.ID != tunnelID)
	}
	if gone {
		p.moved = true
		if err := p.setMade(ctx, nil, nil); err != nil {
			return nil, storeError(err)
		}
		return nil, nil
	}
	if err != nil {
		p.note(ctx, row, err)
		return nil, err
	}
	var status *string
	if tunnel.Status != "" {
		status = &tunnel.Status
	}
	connections := int64(len(tunnel.Connections))
	if !sameText(status, row.Status) || connections != row.Connections {
		p.moved = true
	}
	tx, err := p.store.Write(ctx)
	if err != nil {
		return nil, storeError(err)
	}
	defer tx.Rollback(context.Background())
	if err := setTunnelStatus(ctx, tx, status, connections, nil, store.Now()); err != nil {
		return nil, storeError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, storeError(err)
	}
	return tunnel, nil
}

func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// note keeps the tunnel's error on its row.
func (p *pass) note(ctx context.Context, row *Tunnel, cause error) {
	message := cause.Error()
	noted := func() error {
		tx, err := p.store.Write(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(context.Background())
		err = setTunnelStatus(ctx, tx, row.Status, row.Connections, &message, store.Now())
		if err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if err := noted(); err != nil {
		slog.Warn("cloudflare: note the tunnel's error", "error", err.Error())
	}
}

// dropTunnel deletes the row's tunnel at Cloudflare, then forgets the row.
func (p *pass) dropTunnel(ctx context.Context, row *Tunnel) error {
	if row.TunnelID != nil {
		if err := p.cf.deleteTunnel(ctx, row.AccountID, *row.TunnelID); err != nil {
			return err
		}
	}
	p.moved = true
	if err := p.forgetTunnel(ctx); err != nil {
		return storeError(err)
	}
	return nil
}
