package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	linePath     = "/agent/live"
	lineProtocol = "meridian-agent.v1"

	// Meridian pings every 3s, so 10s of silence means the line is dead.
	lineReadTimeout    = 10 * time.Second
	lineConfirmTimeout = 15 * time.Second // open, but never ready
	lineBackoffBase    = 5 * time.Second  // first retry delay, doubled per failure
	lineBackoffMax     = time.Minute
	refusedBackoff     = maxBackoff // after errRefused
)

var (
	// errRefused means the server does not want this agent: a revoked token,
	// or a disconnect that says not to reconnect. The line backs off long.
	errRefused        = errors.New("refused by Meridian")
	errRejected       = errors.New("meridian doesn't know this server yet")
	errConfirmTimeout = errors.New("meridian didn't answer the hello in time")
)

// line is the agent's one outbound WebSocket into Meridian, /agent/live:
// JSON messages both ways. The agent says hello with its machine ID and
// Meridian answers ready. run owns the session lifecycle, send puts a frame
// on the wire while the line is ready, and the leases the server sends arrive
// on watches (stats) and tails (container logs).
type line struct {
	endpoint string
	origin   string
	token    string
	hello    []byte
	client   *http.Client
	log      *slog.Logger
	rand     func() float64

	// Tests shorten the timeouts and replace wait.
	readTimeout    time.Duration                                    // silence from the server that means a dead line
	confirmTimeout time.Duration                                    // how long a hello may go unanswered
	wait           func(ctx context.Context, d time.Duration) error // the pause between sessions

	watches chan int         // seconds from watch messages
	tails   chan tailRequest // tail messages

	mu sync.Mutex
	ws *wsConn // set only while ready: frames may be sent
}

func newLine(cfg config, log *slog.Logger, rnd func() float64) *line {
	// Neither can fail: loadConfig has checked the URL, and the hello is
	// all strings.
	u, _ := url.Parse(cfg.url)
	hello, _ := json.Marshal(struct {
		Type      string `json:"type"`
		MachineID string `json:"machine_id"`
	}{"hello", cfg.machineID})
	return &line{
		endpoint:       cfg.url + linePath,
		origin:         u.Scheme + "://" + u.Host,
		token:          cfg.token,
		hello:          hello,
		client:         newLineClient(cfg.pin),
		log:            log,
		rand:           rnd,
		readTimeout:    lineReadTimeout,
		confirmTimeout: lineConfirmTimeout,
		wait:           sleepCtx,
		watches:        make(chan int, 8),
		tails:          make(chan tailRequest, 32),
	}
}

// newLineClient has no overall Timeout, which would cut the stream off.
// Redirects are not followed: the Origin and token belong to one host.
func newLineClient(pin string) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			TLSClientConfig:       pinnedTLS(pin),
			ResponseHeaderTimeout: 10 * time.Second,
			DisableKeepAlives:     true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// serverMessage is what Meridian sends: ready, rejected, refused, ping, or a
// watch or tail lease.
type serverMessage struct {
	Type      string `json:"type"`
	Seconds   int    `json:"seconds"`
	Container string `json:"container"`
	Backlog   int    `json:"backlog"`
}

// run connects, serves one session at a time and backs off between them,
// until ctx ends.
func (l *line) run(ctx context.Context) {
	defer recoverPanic(l.log, "line")
	failures := 0
	for ctx.Err() == nil {
		confirmed, err := l.session(ctx)
		if ctx.Err() != nil {
			return
		}
		var delay time.Duration
		if errors.Is(err, errRefused) {
			failures = 0
			delay = jittered(refusedBackoff, l.rand())
			l.log.Error("meridian refused the live line; is the agent token valid?", "error", err, "retry_in", delay.Round(time.Second).String())
		} else {
			if confirmed { // a clean session resets the backoff
				failures = 0
			}
			failures++
			delay = retryDelay(failures, l.rand())
			l.log.Warn("live line down", "error", err, "retry_in", delay.Round(time.Millisecond).String())
		}
		if l.wait(ctx, delay) != nil {
			return
		}
	}
}

// session is one pass through dialing, hello and live. It returns why the
// session ended, and whether Meridian said ready.
func (l *line) session(ctx context.Context) (confirmed bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("recovered from panic: %v", r)
		}
	}()

	header := http.Header{}
	header.Set("Authorization", "Bearer "+l.token)
	header.Set("Origin", l.origin)
	header.Set("User-Agent", "meridian-agent/"+version)
	ws, err := dialWS(ctx, l.client, l.endpoint, header, lineProtocol, l.readTimeout)
	if err != nil {
		var he *handshakeError
		if errors.As(err, &he) && (he.status == http.StatusUnauthorized || he.status == http.StatusForbidden) {
			err = fmt.Errorf("%w: %w", errRefused, err)
		}
		return false, err
	}

	stopCtxWatch := context.AfterFunc(ctx, ws.shutdown)
	confirmDog := newWatchdog(l.confirmTimeout, ws.close)
	defer func() {
		stopCtxWatch()
		confirmDog.stop()
		l.setLive(nil)
		ws.shutdown()
	}()

	if err := ws.writeText(l.hello); err != nil {
		return false, err
	}
	for {
		raw, err := ws.readMessage()
		if err != nil {
			if confirmDog.didFire() {
				err = errConfirmTimeout
			}
			return confirmed, err
		}
		var m serverMessage
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		switch m.Type {
		case "ready":
			if !confirmed {
				confirmed = true
				confirmDog.stop()
				l.setLive(ws)
				l.log.Info("live line ready")
			}
		case "rejected":
			return confirmed, errRejected
		case "refused":
			return confirmed, fmt.Errorf("%w: the token was revoked", errRefused)
		case "watch", "tail":
			if confirmed {
				l.deliver(m)
			}
		}
		// Pings and unknown types need nothing: any message already showed
		// the server is alive.
	}
}

// deliver hands a {"type":"watch","seconds":n} message to the sampler and a
// {"type":"tail","container":id,"seconds":n,"backlog":n} message to the
// tailer. Neither waits: when its owner is busy the message is dropped, and
// the next renewal does the job.
func (l *line) deliver(msg serverMessage) {
	switch msg.Type {
	case "watch":
		select {
		case l.watches <- msg.Seconds:
		default:
			l.log.Debug("watch dropped: the sampler is busy")
		}
	case "tail":
		if !validContainerID(msg.Container) {
			return
		}
		req := tailRequest{container: msg.Container, seconds: msg.Seconds, backlog: min(max(msg.Backlog, 0), maxBacklog)}
		select {
		case l.tails <- req:
		default:
			l.log.Debug("tail dropped: the tailer is busy")
		}
	}
}

// send puts one frame, a JSON object, on the wire. Frames are never queued:
// unless the line is ready right now, the frame is dropped and send reports
// false.
func (l *line) send(frame []byte) bool {
	l.mu.Lock()
	ws := l.ws
	l.mu.Unlock()
	if ws == nil {
		return false
	}
	return ws.writeText(frame) == nil
}

func (l *line) setLive(ws *wsConn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ws = ws
}

// retryDelay is lineBackoffBase doubled per failure past the first, capped at
// lineBackoffMax, then jittered by ±20%.
func retryDelay(failures int, r float64) time.Duration {
	return jittered(doubled(lineBackoffBase, lineBackoffMax, failures-1), r)
}
