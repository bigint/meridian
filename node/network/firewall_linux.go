// Docker inserts at the top of these chains, so every pass moves our jump back on top.

package network

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/bigint/meridian/proto"
)

// Docker drops forwarded traffic between a bridge and another interface; `DOCKER-USER` runs
// first.
const forwardFrom = "DOCKER-USER"

// Same-bridge packets pass iptables only while br_netfilter is loaded and this is 1.
const bridgeFiltered = "/proc/sys/net/bridge/bridge-nf-call-iptables"

// firewallChain is one chain of ours and the chain that jumps to it. Rules are written as
// `iptables -S` lists them, so the listing can be checked line for line.
type firewallChain struct {
	table string
	from  string
	name  string
	rules [][]string
}

// chains is the rules that change only with the server's own settings; write writes the rest.
func chains(dns bool, private *string) [2]firewallChain {
	var raw [][]string
	input := [][]string{{"-i", buildBridge, "-j", "DROP"}}
	if private != nil {
		// Docker 28+ drops, in raw, container packets not from their bridge.
		raw = append(raw, []string{"-d", proto.ContainerRange, "-i", *private, "-j", "ACCEPT"})
		// Other servers reach this one's containers, never the bridge's own address.
		input = append(input, []string{
			"-d", proto.ContainerRange, "-i", *private,
			"-m", "conntrack", "!", "--ctstate", "RELATED,ESTABLISHED", "-j", "DROP",
		})
	}
	// Builds run code from any repo: keep them off every private, CGNAT and link-local address.
	for _, privateRange := range privateRanges {
		raw = append(raw, []string{"-d", privateRange, "-i", buildBridge, "-j", "DROP"})
	}
	// ufw drops unasked host traffic; match by bridge, not source, which can be forged.
	if dns {
		for _, protocol := range []string{"udp", "tcp"} {
			input = append(input, []string{
				"-d", proto.ContainerRange, "-i", Network,
				"-p", protocol, "-m", protocol, "--dport", "53", "-j", "ACCEPT",
			})
		}
	}
	// Apps reach the server for DNS alone; replies to what the server opened still come back.
	input = append(input, []string{
		"-i", Network, "-m", "conntrack", "!", "--ctstate", "RELATED,ESTABLISHED", "-j", "DROP",
	})
	return [2]firewallChain{
		{table: "raw", from: "PREROUTING", name: "MERIDIAN-PREROUTING", rules: raw},
		{table: "filter", from: "INPUT", name: "MERIDIAN-INPUT", rules: input},
	}
}

const lockWait = "10"

const firewallCallTimeout = 30 * time.Second

// exitError is a firewall command that ran and failed.
type exitError struct {
	command string
	// The exit code; -1 for a command a signal ended.
	code int
	// How it ended, such as `exit status 1`.
	status string
	// Its stdout then its stderr.
	output string
}

func (e *exitError) Error() string {
	return fmt.Sprintf("%s: %s: %s", e.command, e.status, e.output)
}

// failed is err as a command that ran and failed; nil for any other error.
func failed(err error) *exitError {
	var exited *exitError
	if errors.As(err, &exited) {
		return exited
	}
	return nil
}

func ensureRules(ctx context.Context, dns bool, private *string) error {
	for _, chain := range chains(dns, private) {
		if err := ensureChain(ctx, chain); err != nil {
			return err
		}
	}
	return nil
}

// write writes who may reach whom among containers, whole and in one step.
func (f *Firewall) write(isolation Isolation) error {
	ctx := f.shutdown
	if err := newChain(ctx, "filter", forwardFrom); err != nil {
		return err
	}
	listed, err := iptables(ctx, "-t", "filter", "-S")
	if err != nil {
		return err
	}
	rules := isolation.rules(isolation.stale(listed))
	_, err = run(ctx, "iptables-restore", []string{"-w", lockWait, "--noflush"}, &rules)
	if err != nil {
		return err
	}
	if err := ensureJump(ctx, "mangle", "PREROUTING", serversChain); err != nil {
		return err
	}
	if err := ensureJump(ctx, "mangle", "FORWARD", forwardChain); err != nil {
		return err
	}
	if err := ensureJump(ctx, "nat", "POSTROUTING", keepChain); err != nil {
		return err
	}
	if err := dropChain(ctx, "nat", "PREROUTING", formerPublicChain); err != nil {
		return err
	}
	return ensureJump(ctx, "filter", forwardFrom, forwardChain)
}

// filtersBridge is false where two containers of one server reach each other past these rules.
func filtersBridge() bool {
	value, err := os.ReadFile(bridgeFiltered)
	return err == nil && strings.TrimSpace(string(value)) == "1"
}

func ensureChain(ctx context.Context, chain firewallChain) error {
	if err := newChain(ctx, chain.table, chain.name); err != nil {
		return err
	}
	holds, err := holdsJust(ctx, chain)
	if err != nil {
		return err
	}
	if !holds {
		// Emptied first, so rules it held before go.
		if _, err := iptables(ctx, "-t", chain.table, "-F", chain.name); err != nil {
			return err
		}
		for _, rule := range chain.rules {
			args := append([]string{"-t", chain.table, "-A", chain.name}, rule...)
			if _, err := iptables(ctx, args...); err != nil {
				return err
			}
		}
	}
	return ensureJump(ctx, chain.table, chain.from, chain.name)
}

func ensureJump(ctx context.Context, table string, from string, name string) error {
	listed, err := iptables(ctx, "-t", table, "-S", from)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(listed, "\n") {
		if strings.HasPrefix(line, "-A ") {
			if line == "-A "+from+" -j "+name {
				return nil
			}
			break
		}
	}
	for {
		present, err := present(ctx, "-t", table, "-C", from, "-j", name)
		if err != nil {
			return err
		}
		if !present {
			break
		}
		if _, err := iptables(ctx, "-t", table, "-D", from, "-j", name); err != nil {
			return err
		}
	}
	_, err = iptables(ctx, "-t", table, "-I", from, "1", "-j", name)
	return err
}

// dropChain removes a chain and the jump to it, if it is there.
func dropChain(ctx context.Context, table string, from string, name string) error {
	_, err := iptables(ctx, "-t", table, "-S", name)
	if failed(err) != nil {
		return nil
	}
	if err != nil {
		return err
	}
	for {
		present, err := present(ctx, "-t", table, "-C", from, "-j", name)
		if err != nil {
			return err
		}
		if !present {
			break
		}
		if _, err := iptables(ctx, "-t", table, "-D", from, "-j", name); err != nil {
			return err
		}
	}
	for _, step := range []string{"-F", "-X"} {
		if _, err := iptables(ctx, "-t", table, step, name); err != nil {
			return err
		}
	}
	return nil
}

func holdsJust(ctx context.Context, chain firewallChain) (bool, error) {
	listed, err := iptables(ctx, "-t", chain.table, "-S", chain.name)
	if err != nil {
		return false, err
	}
	var have []string
	for _, line := range strings.Split(listed, "\n") {
		if strings.HasPrefix(line, "-A ") {
			have = append(have, line)
		}
	}
	if len(have) != len(chain.rules) {
		return false, nil
	}
	for n, rule := range chain.rules {
		if have[n] != "-A "+chain.name+" "+strings.Join(rule, " ") {
			return false, nil
		}
	}
	return true, nil
}

func newChain(ctx context.Context, table string, name string) error {
	_, err := iptables(ctx, "-t", table, "-N", name)
	if exited := failed(err); exited != nil && strings.Contains(exited.output, "exists") {
		return nil
	}
	return err
}

// present is whether iptables finds the rule. Only exit 1 means missing; anything else says
// nothing, and inserting could add the rule twice.
func present(ctx context.Context, check ...string) (bool, error) {
	_, err := iptables(ctx, check...)
	if err == nil {
		return true, nil
	}
	if exited := failed(err); exited != nil && exited.code == 1 {
		return false, nil
	}
	return false, err
}

func iptables(ctx context.Context, args ...string) (string, error) {
	return run(ctx, "iptables", append([]string{"-w", lockWait}, args...), nil)
}

// cut ends the connections the kernel tracks to and from each address, so one let through for the
// project that held it stops once another holds it. None to end is no failure.
func (f *Firewall) cut(addresses []netip.Addr) {
	for _, address := range addresses {
		text := address.String()
		for _, side := range []string{"-s", "-d"} {
			_, err := run(f.shutdown, "conntrack", []string{"-D", side, text}, nil)
			if err == nil || failed(err) != nil {
				continue
			}
			slog.Warn(fmt.Sprintf("connections of %s weren't cut: %s", text, err.Error()))
		}
	}
}

// run runs the program, giving input on its stdin, and gives its stdout. ctx is the shutdown.
func run(ctx context.Context, program string, args []string, input *string) (string, error) {
	command := program + " " + strings.Join(args, " ")
	calling, cancel := context.WithTimeout(ctx, firewallCallTimeout)
	defer cancel()
	cmd := exec.CommandContext(calling, program, args...)
	// The program reads its input to the end before it changes anything. One that exits before
	// reading it all says why on stderr, which is still read.
	if input != nil {
		cmd.Stdin = strings.NewReader(*input)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", errors.New(command + ": stopped by shutdown")
	}
	if calling.Err() != nil {
		return "", fmt.Errorf("%s: no answer within %s", command, firewallCallTimeout)
	}
	if err == nil {
		return stdout.String(), nil
	}
	var exited *exec.ExitError
	if !errors.As(err, &exited) {
		return "", fmt.Errorf("%s: %w", command, err)
	}
	return "", &exitError{
		command: command,
		code:    exited.ExitCode(),
		status:  exited.ProcessState.String(),
		output:  strings.TrimSpace(stdout.String() + stderr.String()),
	}
}
