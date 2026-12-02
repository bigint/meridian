package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/internal/docker"
)

// hashLabel holds the hash of the spec an accessory container was created
// from, so a later up can tell whether anything changed.
const hashLabel = "meridian.accessory.hash"

// AccessoryName is the container name of accessory name of app, and the value
// of its service label.
func AccessoryName(app, name string) string { return app + "-" + name }

func findAccessory(cfg *appconfig.Config, name string) (appconfig.Accessory, error) {
	var names []string
	for _, a := range cfg.Accessories {
		if a.Name == name {
			return a, nil
		}
		names = append(names, a.Name)
	}
	if len(names) == 0 {
		return appconfig.Accessory{}, fmt.Errorf("no accessory %q: the config has none", name)
	}
	return appconfig.Accessory{}, fmt.Errorf("no accessory %q; the config has: %s", name, strings.Join(names, ", "))
}

// registryHost is the registry an image reference is pulled from. The first
// path element names one only if it looks like a host, as Docker decides.
func registryHost(image string) string {
	first, _, ok := strings.Cut(image, "/")
	if ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return first
	}
	return "docker.io"
}

// accessoryAuth is the registry login for the accessory's image: the app's,
// and only when the image comes from the app's registry.
func accessoryAuth(cfg *appconfig.Config, a appconfig.Accessory) bool {
	return cfg.Registry.Server != "" && registryHost(a.Image) == cfg.Registry.Server
}

// accessorySpec is the container spec and its hash.
func accessorySpec(cfg *appconfig.Config, a appconfig.Accessory, secrets map[string]string) (docker.ContainerSpec, string) {
	env := map[string]string{}
	maps.Copy(env, a.Env.Clear)
	for _, entry := range a.Env.Secret {
		name, source := appconfig.SecretRef(entry)
		env[name] = secrets[source]
	}
	var envList []string
	for _, k := range slices.Sorted(maps.Keys(env)) {
		envList = append(envList, k+"="+env[k])
	}

	// A struct, not a map, so the encoding is canonical.
	b, _ := json.Marshal(struct {
		Image   string
		Cmd     []string
		Env     []string
		Ports   []string
		Volumes []string
		Network string `json:",omitempty"` // omitted when default, so old hashes hold
	}{a.Image, a.Cmd, envList, a.Ports, a.Volumes, a.Network})
	sum := sha256.Sum256(b)
	hash := hex.EncodeToString(sum[:])

	name := AccessoryName(cfg.App, a.Name)
	net := network
	if a.Network != "" {
		net = a.Network
	}
	return docker.ContainerSpec{
		Image:   a.Image,
		Cmd:     a.Cmd,
		Env:     envList,
		Labels:  map[string]string{"service": name, hashLabel: hash},
		Volumes: a.Volumes,
		Ports:   a.Ports,
		Network: net,
	}, hash
}

// AccessoryUp starts accessory name on each of its hosts if it is absent,
// replaces it if its image, command, env, ports, volumes or network changed, and
// leaves it alone otherwise.
func AccessoryUp(ctx context.Context, cfg *appconfig.Config, name string, o Options) error {
	o, err := o.normalize()
	if err != nil {
		return err
	}
	a, err := findAccessory(cfg, name)
	if err != nil {
		return err
	}
	var needed []string
	for _, entry := range a.Env.Secret {
		_, source := appconfig.SecretRef(entry)
		needed = append(needed, source)
	}
	useAuth := accessoryAuth(cfg, a)
	if useAuth && cfg.Registry.Password != "" {
		needed = append(needed, cfg.Registry.Password)
	}
	secrets, err := readSecrets(o, needed)
	if err != nil {
		return err
	}
	spec, hash := accessorySpec(cfg, a, secrets)
	var auth *docker.RegistryAuth
	if useAuth {
		auth = &docker.RegistryAuth{
			Server:   cfg.Registry.Server,
			Username: cfg.Registry.Username,
			Password: registryPassword(secrets[cfg.Registry.Password]),
		}
	}

	out := &syncWriter{w: o.Out}
	return eachHost(ctx, a.Hosts, o, func(ctx context.Context, host string, d Docker) (err error) {
		release, err := lockHost(ctx, d, cfg, o)
		if err != nil {
			return err
		}
		defer func() {
			if rerr := release(); err == nil {
				err = rerr
			}
		}()

		if a.Network != "" && a.Network != network {
			if err := d.EnsureNetwork(ctx, a.Network); err != nil {
				return err
			}
		}
		cname := AccessoryName(cfg.App, a.Name)
		c, err := d.Inspect(ctx, cname)
		switch {
		case errors.Is(err, docker.ErrNotFound):
		case err != nil:
			return err
		case c.Labels[hashLabel] == hash:
			if c.State == "running" {
				out.printf("%s: %s is up to date", host, cname)
				return nil
			}
			if err := d.Start(ctx, c.ID); err != nil {
				return err
			}
			out.printf("%s: started %s", host, cname)
			return settleRunning(ctx, d, c.ID, cname, o)
		default:
			out.printf("%s: replacing %s", host, cname)
			// Pull first, so a bad image leaves the old one running.
			if err := pullImage(ctx, d, a.Image, auth); err != nil {
				return err
			}
			if err := d.Stop(ctx, c.ID, stopTimeout); err != nil {
				return err
			}
			if err := d.Remove(ctx, c.ID); err != nil {
				return err
			}
			return createAccessory(ctx, d, host, cname, spec, o, out)
		}
		if err := pullImage(ctx, d, a.Image, auth); err != nil {
			return err
		}
		return createAccessory(ctx, d, host, cname, spec, o, out)
	})
}

// AccessoryDown stops and removes accessory name on each of its hosts. Its
// volumes are kept. An accessory that is not there is not an error.
func AccessoryDown(ctx context.Context, cfg *appconfig.Config, name string, o Options) error {
	o, err := o.normalize()
	if err != nil {
		return err
	}
	a, err := findAccessory(cfg, name)
	if err != nil {
		return err
	}
	out := &syncWriter{w: o.Out}
	return eachHost(ctx, a.Hosts, o, func(ctx context.Context, host string, d Docker) (err error) {
		release, err := lockHost(ctx, d, cfg, o)
		if err != nil {
			return err
		}
		defer func() {
			if rerr := release(); err == nil {
				err = rerr
			}
		}()

		cname := AccessoryName(cfg.App, a.Name)
		c, err := d.Inspect(ctx, cname)
		if errors.Is(err, docker.ErrNotFound) {
			out.printf("%s: %s is not there", host, cname)
			return nil
		}
		if err != nil {
			return err
		}
		if err := d.Stop(ctx, c.ID, stopTimeout); err != nil {
			return err
		}
		if err := d.Remove(ctx, c.ID); err != nil {
			return err
		}
		out.printf("%s: removed %s (volumes kept)", host, cname)
		return nil
	})
}

// lockHost takes the app's deploy lock, so an accessory change never races a
// deploy. The lock container is created from the Torii image, which is
// therefore pulled first; the network is ensured for the accessory.
func lockHost(ctx context.Context, d Docker, cfg *appconfig.Config, o Options) (func() error, error) {
	if err := pullImage(ctx, d, o.ToriiImage, nil); err != nil {
		return nil, err
	}
	release, err := takeLock(ctx, d, cfg.App, cfg.Destination, o.ToriiImage, o.Holder)
	if err != nil {
		return nil, err
	}
	if err := d.EnsureNetwork(ctx, network); err != nil {
		_ = release()
		return nil, err
	}
	return release, nil
}

func pullImage(ctx context.Context, d Docker, ref string, auth *docker.RegistryAuth) error {
	pctx, cancel := context.WithTimeout(ctx, pullTimeout)
	defer cancel()
	return d.Pull(pctx, ref, auth)
}

func createAccessory(ctx context.Context, d Docker, host, cname string, spec docker.ContainerSpec, o Options, out *syncWriter) error {
	id, err := d.Create(ctx, cname, spec)
	if err != nil {
		return err
	}
	if err := d.Start(ctx, id); err != nil {
		return err
	}
	out.printf("%s: started %s", host, cname)
	return settleRunning(ctx, d, id, cname, o)
}

// settleRunning checks that the container is still running after o.Settle.
func settleRunning(ctx context.Context, d Docker, id, cname string, o Options) error {
	if err := sleep(ctx, o.Settle); err != nil {
		return err
	}
	c, err := d.Inspect(ctx, id)
	if err != nil {
		return err
	}
	if c.State != "running" {
		return fmt.Errorf("%s is %s after start", cname, c.State)
	}
	return nil
}
