package docker

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/moby/moby/client"
)

func (e *Engine) Start(ctx context.Context, id string) error {
	_, err := e.docker.ContainerStart(ctx, id, client.ContainerStartOptions{})
	if err != nil {
		return api("start "+Short(id), err)
	}
	return nil
}

func (e *Engine) Stop(ctx context.Context, id string, timeout time.Duration) error {
	seconds := int64(timeout / time.Second)
	if seconds > math.MaxInt32 {
		seconds = math.MaxInt32
	}
	t := int(seconds)
	// Docker answers once the container exits, which may take the whole stop timeout.
	after := timeout + callTimeout
	stopping, cancel := context.WithTimeout(ctx, after)
	defer cancel()
	_, err := e.docker.ContainerStop(stopping, id, client.ContainerStopOptions{Timeout: &t})
	if err == nil {
		return nil
	}
	if ctx.Err() == nil && stopping.Err() != nil {
		return fmt.Errorf("stop %s: no answer within %s", Short(id), after)
	}
	return api("stop "+Short(id), err)
}

// NoRestart keeps Docker from starting the container again: Docker restarts an exited
// `on-failure` container on daemon start, bringing an old version back.
func (e *Engine) NoRestart(ctx context.Context, id string) error {
	return e.SetRestart(ctx, id, Restart{Policy: RestartNo})
}

func (e *Engine) SetRestart(ctx context.Context, id string, restart Restart) error {
	policy := restart.policy()
	_, err := e.docker.ContainerUpdate(ctx, id, client.ContainerUpdateOptions{RestartPolicy: &policy})
	if err != nil {
		return api("update "+Short(id), err)
	}
	return nil
}

func (e *Engine) Retire(ctx context.Context, id string, timeout time.Duration) error {
	if err := e.NoRestart(ctx, id); err != nil {
		return err
	}
	return e.Stop(ctx, id, timeout)
}

func (e *Engine) Remove(ctx context.Context, id string) error {
	_, err := e.docker.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true})
	if err == nil || notFound(err) {
		return nil
	}
	return api("remove "+Short(id), err)
}

// LastLogged is what follows needle on the last line that has it, among the lines since the unix
// time since; nil when no line has it. A tail above 0 reads only that many last lines.
func (e *Engine) LastLogged(ctx context.Context, id string, since int64, tail uint32, needle string) (*string, error) {
	action := "logs " + Short(id)
	tailText := "all"
	if tail > 0 {
		tailText = strconv.FormatUint(uint64(tail), 10)
	}
	if since < math.MinInt32 || since > math.MaxInt32 {
		since = 0
	}
	logs, err := e.docker.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Since:      strconv.FormatInt(since, 10),
		Tail:       tailText,
	})
	if err != nil {
		return nil, api(action, err)
	}
	defer logs.Close()
	var found *string
	search := func(line []byte) {
		_, rest, has := strings.Cut(strings.ToValidUTF8(string(line), "\uFFFD"), needle)
		if has {
			rest = strings.TrimRightFunc(rest, unicode.IsSpace)
			found = &rest
		}
	}
	// A line may span Docker's frames: each stream keeps its partial last line.
	var out, errs []byte
	frames := bufio.NewReader(logs)
	for {
		stderr, message, err := readFrame(frames)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, api(action, err)
		}
		stream := &out
		if stderr {
			stream = &errs
		}
		*stream = append(*stream, message...)
		end := bytes.LastIndexByte(*stream, '\n')
		if end < 0 {
			continue
		}
		partial := bytes.Clone((*stream)[end+1:])
		for _, line := range bytes.Split((*stream)[:end+1], []byte("\n")) {
			search(line)
		}
		*stream = partial
	}
	search(out)
	search(errs)
	return found, nil
}

func (e *Engine) Rename(ctx context.Context, id string, to string) error {
	_, err := e.docker.ContainerRename(ctx, id, client.ContainerRenameOptions{NewName: to})
	if err != nil {
		return api("rename "+Short(id)+" to "+to, err)
	}
	return nil
}
