// Docker restarts only some policies after a reboot, so restart units stopped before the current
// dockerd started.

package reconcile

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/node/client"
	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

// `USER_HZ`, 100 on every Linux.
const reviveTicksPerSecond = 100

func revive(engine *docker.Engine, apps map[string]struct{}, containers []docker.Summary) {
	if len(apps) == 0 {
		return
	}
	up := map[string]struct{}{}
	stopped := map[string][]string{}
	for _, container := range containers {
		app, ok := container.Labels[proto.AppLabel]
		if !ok {
			continue
		}
		if _, wanted := apps[app]; !wanted {
			continue
		}
		switch container.State {
		case docker.StateExited:
			stopped[app] = append(stopped[app], container.ID)
		case docker.StateRunning, docker.StateRestarting, docker.StatePaused:
			up[app] = struct{}{}
		}
	}
	for app := range up {
		delete(stopped, app)
	}
	if len(stopped) == 0 {
		return
	}
	since, ok := reviveDaemonStarted()
	if !ok {
		slog.Warn("can't tell when Docker started: units it stopped stay stopped")
		return
	}
	for app, ids := range stopped {
		// The last to stop is the one that served; older ones were replaced by deploys.
		var lastAt time.Time
		var lastID string
		for _, id := range ids {
			details, err := engine.Inspect(context.Background(), id)
			if err != nil {
				slog.Warn("look at a stopped container: "+err.Error(), "app", app)
				continue
			}
			if details == nil {
				continue
			}
			finished, ok := details.Finished()
			if !ok {
				continue
			}
			if lastID == "" || lastAt.Before(finished) {
				lastAt, lastID = finished, id
			}
		}
		if lastID == "" {
			continue
		}
		if !lastAt.Before(since) {
			continue
		}
		if err := engine.Start(context.Background(), lastID); err != nil {
			slog.Warn("start it again: "+err.Error(), "app", app)
			continue
		}
		slog.Info(fmt.Sprintf("started again: it stopped at %s with the host or Docker, which started at %s", lastAt.UTC().Format(time.RFC3339Nano), since.UTC().Format(time.RFC3339Nano)), "app", app)
	}
}

func reviveDaemonStarted() (time.Time, bool) {
	return reviveStarted(client.HostProc)
}

func reviveStarted(proc string) (time.Time, bool) {
	stat, err := os.ReadFile(filepath.Join(proc, "stat"))
	if err != nil {
		return time.Time{}, false
	}
	boot := int64(0)
	found := false
	for _, line := range strings.Split(string(stat), "\n") {
		rest, ok := strings.CutPrefix(line, "btime ")
		if !ok {
			continue
		}
		value, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
		if err != nil {
			return time.Time{}, false
		}
		boot, found = value, true
		break
	}
	if !found {
		return time.Time{}, false
	}
	entries, err := os.ReadDir(proc)
	if err != nil {
		return time.Time{}, false
	}
	var dockerd *int64
	for _, entry := range entries {
		if !reviveDigits(entry.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(proc, entry.Name(), "stat"))
		if err != nil {
			continue
		}
		ticks, ok := reviveDockerdTicks(string(data))
		if !ok {
			continue
		}
		if dockerd == nil || ticks < *dockerd {
			dockerd = &ticks
		}
	}
	started := boot
	if dockerd != nil {
		started += *dockerd / reviveTicksPerSecond
	}
	return time.Unix(started, 0).UTC(), true
}

func reviveDigits(name string) bool {
	for i := 0; i < len(name); i++ {
		if name[i] < '0' || name[i] > '9' {
			return false
		}
	}
	return true
}

// reviveDockerdTicks is when dockerd started, in ticks after boot. The name may hold any byte,
// so fields are counted after the last `)`; the start is field 22.
func reviveDockerdTicks(stat string) (int64, bool) {
	close := strings.LastIndex(stat, ")")
	if close < 0 {
		return 0, false
	}
	head, rest := stat[:close], stat[close+1:]
	_, name, ok := strings.Cut(head, "(")
	if !ok || name != "dockerd" {
		return 0, false
	}
	fields := strings.Fields(rest)
	if len(fields) < 20 {
		return 0, false
	}
	ticks, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil {
		return 0, false
	}
	return ticks, true
}
