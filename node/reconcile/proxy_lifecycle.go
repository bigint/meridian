package reconcile

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/node/network"
	"github.com/bigint/meridian/proto"
)

func (p proxyHandle) Ensure(shutdown context.Context) error {
	engine := p.Engine
	if err := engine.Recover(context.Background(), proxySwap); err != nil {
		return err
	}
	proxy, err := engine.Inspect(context.Background(), proto.ProxyName)
	if err != nil {
		return err
	}
	holder, err := p.holder(shutdown)
	if err != nil {
		return err
	}
	if proxy != nil {
		if proxyJoins(proxy, holder) {
			if proxy.State != docker.StateRunning {
				if err := engine.Start(context.Background(), proxy.ID); err != nil {
					return err
				}
				slog.Info("started " + proto.ProxyName)
			}
			ready := p.waitReady(nil, shutdown)
			if ready == nil || errors.Is(ready, errCancelled) {
				return ready
			}
			// An upgrade cut short leaves it without its control socket. It may still serve, so the
			// next one takes over from it.
			slog.Warn("replacing " + proto.ProxyName + ": " + ready.Error())
			if err := engine.Pull(shutdown, p.Image, nil); err != nil {
				return err
			}
			return p.takeOver(shutdown)
		}
		// Its network is gone: made again in the holder's.
		if err := engine.Remove(context.Background(), proxy.ID); err != nil {
			return err
		}
	}
	if err := engine.Pull(shutdown, p.Image, nil); err != nil {
		return err
	}
	return p.create(proto.ProxyName, p.Image, holder.ID, shutdown)
}

func (p proxyHandle) holder(shutdown context.Context) (*docker.Details, error) {
	engine := p.Engine
	spec := proxyHolderSpec(p.Image, p.Address)
	holder, err := engine.Inspect(context.Background(), proxyHolderName)
	if err != nil {
		return nil, err
	}
	if holder != nil {
		if proxySameHolder(holder, spec) {
			if holder.State == docker.StateRunning {
				return holder, nil
			}
			if err := engine.Start(context.Background(), holder.ID); err != nil {
				return nil, err
			}
			return p.inspectHolder()
		}
		if p.Address != nil {
			slog.Info("making "+proxyHolderName+" again", "address", p.Address.String())
		} else {
			slog.Info("making " + proxyHolderName + " again")
		}
		if err := engine.Remove(context.Background(), holder.ID); err != nil {
			return nil, err
		}
	}
	if err := engine.Pull(shutdown, p.Image, nil); err != nil {
		return nil, err
	}
	id, err := engine.Create(context.Background(), proxyHolderName, spec)
	if err != nil {
		return nil, err
	}
	if err := engine.Start(context.Background(), id); err != nil {
		return nil, err
	}
	slog.Info("started " + proxyHolderName)
	return p.inspectHolder()
}

func proxySameHolder(holder *docker.Details, spec docker.Spec) bool {
	return holder.Labels[proxyHolderLabel] == spec.Labels[proxyHolderLabel]
}

func (p proxyHandle) inspectHolder() (*docker.Details, error) {
	holder, err := p.Engine.Inspect(context.Background(), proxyHolderName)
	if err != nil {
		return nil, err
	}
	if holder == nil {
		return nil, errors.New(proxyHolderName + " is gone")
	}
	return holder, nil
}

// Outdated is the upgrade the proxy needs, or nil. The image is pulled first, so a failed pull
// changes nothing.
func (p proxyHandle) Outdated(shutdown context.Context) (*proxyUpgrade, error) {
	engine := p.Engine
	proxy, err := engine.Inspect(context.Background(), proto.ProxyName)
	if err != nil {
		return nil, err
	}
	if proxy == nil {
		return nil, nil
	}
	if err := engine.Pull(shutdown, p.Image, nil); err != nil {
		return nil, err
	}
	want := proxyHolderSpec(p.Image, p.Address)
	holder, err := engine.Inspect(context.Background(), proxyHolderName)
	if err != nil {
		return nil, err
	}
	inHolder := holder != nil &&
		holder.State == docker.StateRunning &&
		proxySameHolder(holder, want) &&
		proxyJoins(proxy, holder)
	if inHolder {
		imageID, err := engine.ImageID(context.Background(), p.Image)
		if err != nil {
			return nil, err
		}
		if proxy.ImageID == imageID {
			return nil, nil
		}
	}
	return &proxyUpgrade{
		Old:    proxy.ImageID,
		Beside: inHolder && proxy.State == docker.StateRunning,
	}, nil
}

// Upgrade replaces the proxy. Call with no deploy running and tunnel connectors stopped: until a
// proxy answers they'd fail requests.
func (p proxyHandle) Upgrade(upgrade *proxyUpgrade, shutdown context.Context) error {
	slog.Info("replacing " + proto.ProxyName + " with " + p.Image)
	old := upgrade.Old
	if upgrade.Beside {
		if err := p.takeOver(shutdown); err != nil {
			return err
		}
	} else if err := p.replace(p.Image, shutdown); err != nil {
		// Shutting down: the new one may yet answer, and the next start looks again.
		if !errors.Is(err, errCancelled) {
			if back := p.replace(old, shutdown); back != nil {
				slog.Warn(proto.ProxyName + " back on its previous image: " + back.Error())
			} else {
				slog.Info(proto.ProxyName + " runs its previous image again")
			}
		}
		return err
	}
	// Kept while the new proxy or the holder runs it too.
	if err := p.Engine.RemoveImage(context.Background(), old); err != nil {
		slog.Debug(err.Error())
	}
	return nil
}

func (p proxyHandle) takeOver(shutdown context.Context) error {
	engine := p.Engine
	holder, err := p.inspectHolder()
	if err != nil {
		return err
	}
	old, err := engine.Inspect(context.Background(), proto.ProxyName)
	if err != nil {
		return err
	}
	if old == nil {
		return errors.New(proto.ProxyName + " is gone")
	}
	next, err := engine.Inspect(context.Background(), proxySwap.Next)
	if err != nil {
		return err
	}
	if next != nil {
		if err := engine.Remove(context.Background(), next.ID); err != nil {
			return err
		}
	}
	if err := p.create(proxySwap.Next, p.Image, holder.ID, shutdown); err != nil {
		if gone := engine.Remove(context.Background(), proxySwap.Next); gone != nil {
			slog.Warn(gone.Error())
		}
		return err
	}
	return engine.TakeOver(context.Background(), proxySwap, old.ID, proto.StopTimeout)
}

func (p proxyHandle) replace(image string, shutdown context.Context) error {
	engine := p.Engine
	proxy, err := engine.Inspect(context.Background(), proto.ProxyName)
	if err != nil {
		return err
	}
	if proxy != nil {
		if proxy.State == docker.StateRunning {
			if err := engine.Stop(context.Background(), proxy.ID, proto.StopTimeout); err != nil {
				return err
			}
		}
		if err := engine.Remove(context.Background(), proxy.ID); err != nil {
			return err
		}
	}
	holder, err := p.holder(shutdown)
	if err != nil {
		return err
	}
	return p.create(proto.ProxyName, image, holder.ID, shutdown)
}

func (p proxyHandle) create(name string, image string, holder string, shutdown context.Context) error {
	// Tells one container start from another.
	instance := rand.Text()
	hostMemory, err := p.Engine.Memory(context.Background())
	if err != nil {
		return err
	}
	id, err := p.Engine.Create(context.Background(), name, proxySpec(image, holder, instance, hostMemory))
	if err != nil {
		return err
	}
	if err := p.Engine.Start(context.Background(), id); err != nil {
		return err
	}
	slog.Info("started " + name + " (" + image + ")")
	if err := p.waitReady(&instance, shutdown); err != nil {
		return err
	}
	if p.Offline == nil {
		return nil
	}
	err = p.SetPeering(p.Offline.Peering())
	// In force, but not saved: no reason to go back to a proxy whose control socket this one took.
	var refused *proto.ControlServerError
	if errors.As(err, &refused) && refused.Status == http.StatusInternalServerError {
		slog.Warn(err.Error())
		return nil
	}
	return err
}

// Listener is the proxy's address on the private network while it runs; "" when it doesn't.
func (p proxyHandle) Listener() (string, error) {
	proxy, err := p.Engine.Inspect(context.Background(), proto.ProxyName)
	if err != nil || proxy == nil || proxy.State != docker.StateRunning {
		return "", err
	}
	holder, err := p.Engine.Inspect(context.Background(), proxyHolderName)
	if err != nil || holder == nil {
		return "", err
	}
	return holder.Addresses[network.Network], nil
}

// waitReady waits for the proxy to answer. Matching instance keeps the old proxy from passing for
// the new one.
func (p proxyHandle) waitReady(instance *string, shutdown context.Context) error {
	deadline := time.Now().Add(proxyReadyTimeout)
	for {
		left := max(time.Until(deadline), 0)
		last := p.readyOnce(instance, left)
		if last == nil {
			return nil
		}
		if time.Now().Add(proxyReadyInterval).After(deadline) {
			return fmt.Errorf("%s not ready after %s: %w", proto.ProxyName, proxyReadyTimeout, last)
		}
		timer := time.NewTimer(proxyReadyInterval)
		select {
		case <-shutdown.Done():
			timer.Stop()
			return errCancelled
		case <-timer.C:
		}
	}
}

// readyOnce asks the proxy once, waiting at most left: nil when it is the one wanted.
func (p proxyHandle) readyOnce(instance *string, left time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), left)
	defer cancel()
	call := "list"
	var err error
	var have string
	if instance == nil {
		_, err = proto.ProxyList(ctx)
	} else {
		call = "instance"
		have, err = proto.ProxyInstance(ctx)
	}
	if err != nil {
		return controlError(call, ctx, left, err)
	}
	if instance != nil && have != *instance {
		return errOldProxy
	}
	return nil
}

// proxyJoins is whether the proxy runs in the holder's network, started since the holder.
func proxyJoins(proxy *docker.Details, holder *docker.Details) bool {
	if proxy.NetworkMode != "container:"+holder.ID {
		return false
	}
	if proxy.State != docker.StateRunning {
		return true
	}
	// A start time not known counts as before any.
	proxyStarted, proxyKnown := proxy.Started()
	holderStarted, holderKnown := holder.Started()
	if !holderKnown {
		return true
	}
	if !proxyKnown {
		return false
	}
	return !proxyStarted.Before(holderStarted)
}
