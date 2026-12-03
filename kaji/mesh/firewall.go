//go:build linux

package mesh

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// containerRules let containers on one server reach those on another
// through wg0. Docker's own rules would drop forwarded traffic between a
// bridge and another interface; DOCKER-USER runs first.
var containerRules = [][]string{
	{"-s", ContainerRange, "-d", ContainerRange, "-j", "ACCEPT"},
	{"-i", Interface, "-d", ContainerRange, "-j", "ACCEPT"},
	{"-o", Interface, "-s", ContainerRange, "-j", "ACCEPT"},
}

// meshInRule lets the mesh reach containers by their address. Docker 28 and
// later drop, in the raw table, any packet for a container's address that
// didn't come in on its bridge, before DOCKER-USER sees it; accepting the
// mesh's packets first ends the raw chain ahead of those drops.
var meshInRule = []string{"PREROUTING", "-i", Interface, "-d", ContainerRange, "-j", "ACCEPT"}

// allowContainers adds the raw rule and each rule to DOCKER-USER unless it
// is there.
func allowContainers(ctx context.Context) error {
	if iptables(ctx, append([]string{"-t", "raw", "-C"}, meshInRule...)...) != nil {
		rule := append([]string{"-t", "raw", "-I", meshInRule[0], "1"}, meshInRule[1:]...)
		if err := iptables(ctx, rule...); err != nil {
			return err
		}
	}
	if err := iptables(ctx, "-N", "DOCKER-USER"); err != nil && !strings.Contains(err.Error(), "exists") {
		return err
	}
	for _, rule := range containerRules {
		if iptables(ctx, append([]string{"-C", "DOCKER-USER"}, rule...)...) == nil {
			continue
		}
		if err := iptables(ctx, append([]string{"-I", "DOCKER-USER"}, rule...)...); err != nil {
			return err
		}
	}
	return nil
}

func iptables(ctx context.Context, args ...string) error {
	out, err := exec.CommandContext(ctx, "iptables", append([]string{"-w"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("iptables %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
