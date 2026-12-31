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

func (n *node) Sweep() {
	if time.Now().Before(n.SweepAt) {
		return
	}
	n.SweptAt = time.Now()
	n.SweepAt = n.SweptAt.Add(sweepEvery)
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
