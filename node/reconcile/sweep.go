// Runs at the end of a pass, when no deploy sits between pulling an image and creating its
// container.

package reconcile

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

const sweepEvery = 24 * time.Hour
const sweepFirst = 10 * time.Minute

// oldTunnelLabel marks the Cloudflare tunnel connectors older releases ran.
const oldTunnelLabel = "meridian.tunnel.hash"

func (n *node) Sweep() {
	if time.Now().Before(n.SweepAt) {
		return
	}
	n.SweepAt = time.Now().Add(sweepEvery)
	n.dropOldTunnel()
	images, err := n.Engine.Unused(context.Background())
	if err != nil {
		slog.Warn("sweep: " + err.Error())
		return
	}
	removed := 0
	for _, image := range images {
		if n.Shutdown.Err() != nil {
			break
		}
		if err := n.Engine.RemoveUnused(context.Background(), image); err != nil {
			slog.Warn("sweep: " + err.Error())
			continue
		}
		removed++
	}
	if removed > 0 {
		slog.Info(fmt.Sprintf("sweep: removed %d unused images", removed))
	}
}

// dropOldTunnel removes the Cloudflare tunnel connectors an older release left running: visitors
// now reach the edges directly. Their images go with this sweep.
func (n *node) dropOldTunnel() {
	old, err := n.Engine.ListLabelled(context.Background(), oldTunnelLabel)
	if err != nil {
		slog.Warn("sweep: " + err.Error())
		return
	}
	for _, container := range old {
		if err := n.Engine.Remove(context.Background(), container.ID); err != nil {
			slog.Warn("sweep: " + err.Error())
			continue
		}
		slog.Info("sweep: removed the old tunnel connector " + container.Name)
	}
}
