package agent

import (
	"context"
	"log/slog"
	"sync"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

// startCollecting starts collection; the channel closes once it has stopped and the shipped
// positions are saved.
func startCollecting(ctx context.Context, config Config, server proto.Config, engine *docker.Engine) (*shipper, <-chan struct{}, error) {
	sender, err := newSender(config, server)
	if err != nil {
		return nil, nil, err
	}
	positions := loadPositions()
	shipper := newShipper(sender, positions, ctx)
	metrics := newMetrics(engine, shipper)
	follower := newFollower(engine, shipper, positions)
	done := make(chan struct{})
	go func() {
		var sources sync.WaitGroup
		sources.Go(func() { metrics.Run(ctx) })
		sources.Go(func() { follower.Run(ctx) })
		sources.Go(shipper.Run)
		sources.Go(func() { positions.Run(ctx) })
		sources.Wait()
		// Every batch has stopped, so no taken batch can move a position after this last save.
		positions.Save()
		close(done)
	}()
	slog.Info("collection started: Meridian keeps this server's history")
	return shipper, done, nil
}
