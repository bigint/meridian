// The service's volume stays until Meridian lists the service as deleted.

package reconcile

import (
	"context"
	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

// removeApp stops and removes an app's containers. An app with no containers asks
// nothing of the proxy, which a server that never ran a unit doesn't have.
func removeApp(engine *docker.Engine, proxy proxyHandle, app string) error {
	removed, err := engine.List(context.Background(), [][2]string{{proto.AppLabel, app}})
	if err != nil {
		return err
	}
	if len(removed) == 0 {
		return nil
	}
	if err := proxy.Remove(app); err != nil {
		return err
	}
	ids := make([]string, 0, len(removed))
	for _, container := range removed {
		ids = append(ids, container.ID)
	}
	if err := proxy.Unroute(ids); err != nil {
		return err
	}
	for _, container := range removed {
		if err := engine.Stop(context.Background(), container.ID, proxyStopTimeout); err != nil {
			return err
		}
		if err := engine.Remove(context.Background(), container.ID); err != nil {
			return err
		}
	}
	deployRemoveImages(engine, removed, "")
	return nil
}
