package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/node/link"
	"github.com/bigint/meridian/proto"
)

const (
	interval  = 5 * time.Second
	stateFile = "/var/lib/meridian-node/state.json"
)

// Config is how the node finds Meridian, its images, and the private network.
type Config struct {
	Meridian   proto.Config
	ProxyImage string
	NodeImage  string
	// The private network's interface; nil for a server alone.
	PrivateInterface *string
}

// ConfigFromEnv reads the node's settings from its environment.
func ConfigFromEnv() (Config, error) {
	var privateInterface *string
	if name, ok := proto.EnvSet("MERIDIAN_PRIVATE_INTERFACE"); ok {
		if name = strings.TrimSpace(name); name != "" {
			privateInterface = &name
		}
	}
	// It goes into firewall rules.
	if privateInterface != nil && !validInterface(*privateInterface) {
		return Config{}, fmt.Errorf("MERIDIAN_PRIVATE_INTERFACE %q is not a network interface's name", *privateInterface)
	}
	meridian, err := proto.ConfigFromEnv()
	if err != nil {
		return Config{}, err
	}
	proxyImage, err := proto.Required("MERIDIAN_PROXY_IMAGE")
	if err != nil {
		return Config{}, err
	}
	nodeImage, err := proto.Required("MERIDIAN_NODE_IMAGE")
	if err != nil {
		return Config{}, err
	}
	return Config{
		Meridian:         meridian,
		ProxyImage:       proxyImage,
		NodeImage:        nodeImage,
		PrivateInterface: privateInterface,
	}, nil
}

// validInterface is a network card's name, as Linux takes one.
func validInterface(name string) bool {
	if len(name) < 1 || len(name) >= 16 || name == "." || name == ".." {
		return false
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		letter := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
		if !letter && b != '-' && b != '_' && b != '.' {
			return false
		}
	}
	return true
}

// Run deploys what Meridian wants until ctx ends. latest is the desired state as the link last
// had it.
func Run(ctx context.Context, config Config, engine *docker.Engine, latest *link.Latest) error {
	node, err := openNode(config, engine, ctx)
	if err != nil {
		return err
	}
	node.Start()
	go reconcileWatch(ctx, node.Engine, node.Firewall)

	// A pass runs every few seconds to keep things as they should be, and at once when the state moves.
	next := time.Now()
	for {
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
			next = time.Now().Add(interval)
		case <-latest.Changed():
			timer.Stop()
			next = time.Now().Add(interval)
		}
		desired := latest.Get()
		err := node.Pass(desired)
		if err == nil || errors.Is(err, errPassCancelled) {
			continue
		}
		slog.Warn("pass: " + err.Error())
		if desired != nil {
			node.FailWaiting(desired, err)
		}
	}
}
