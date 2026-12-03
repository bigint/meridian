package deploy

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// RemoveHost removes app's containers from the host d talks to: for each
// container labelled with the app, a role and destination, it removes the
// role's Torii service (once per role; Torii answering `torii: no service
// "<name>"` is fine) and then stops and removes the container. A container
// with the app's label but no role label is not a role's and is never
// touched. It takes the app's deploy lock for the duration.
func RemoveHost(ctx context.Context, d Docker, app, destination string, o Options) (err error) {
	o = o.withDefaults()
	release, err := takeLock(ctx, d, app, destination, o.ToriiImage, o.Holder)
	if err != nil {
		return err
	}
	defer func() {
		if rerr := release(); err == nil {
			err = rerr
		}
	}()

	all, err := d.List(ctx, map[string]string{"service": app, "destination": destination}, true)
	if err != nil {
		return err
	}
	var roles []string
	for _, c := range all {
		if role := c.Labels["role"]; role != "" && !slices.Contains(roles, role) {
			roles = append(roles, role)
		}
	}
	slices.Sort(roles)
	for _, role := range roles {
		service := Service(app, role, destination)
		code, out, err := d.Exec(ctx, toriiName, []string{"torii", "remove", service})
		if err != nil {
			return fmt.Errorf("torii remove %s: %w", service, err)
		}
		if code != 0 && strings.TrimSpace(out) != fmt.Sprintf("torii: no service %q", service) {
			return fmt.Errorf("torii remove %s: exit %d: %s", service, code, strings.TrimRight(out, "\n"))
		}
	}
	for _, c := range all {
		if c.Labels["role"] == "" {
			continue
		}
		if err := d.Stop(ctx, c.ID, stopTimeout); err != nil {
			return fmt.Errorf("stop %s: %w", c.Name, err)
		}
		if err := d.Remove(ctx, c.ID); err != nil {
			return fmt.Errorf("remove %s: %w", c.Name, err)
		}
	}
	return nil
}
