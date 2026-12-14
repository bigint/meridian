package client

// The websocket the node's link dials to Meridian.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/bigint/meridian/proto"
)

const (
	dialTimeout    = 30 * time.Second
	writeTimeout   = 5 * time.Second
	goodbyeTimeout = 1 * time.Second
)

var (
	// ErrConnectionClosed is the connection ending without a close frame.
	ErrConnectionClosed = errors.New("the connection closed")
	errDialTimeout      = fmt.Errorf("dial: no answer within %s", dialTimeout)
	errWriteTimeout     = fmt.Errorf("a write didn't finish within %s", writeTimeout)
)

// UpgradeError is Meridian answering the dial with something other than a websocket.
type UpgradeError struct {
	Status int
}

func (e *UpgradeError) Error() string {
	return "websocket upgrade refused: HTTP " + Status(e.Status)
}

// Refused is Meridian turning the token away: dialing again soon won't change that.
func (e *UpgradeError) Refused() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden
}

// CloseError is Meridian closing the socket.
type CloseError struct {
	Code   int
	Reason string
}

func (e *CloseError) Error() string {
	return fmt.Sprintf("Meridian closed the socket: %d %s", e.Code, e.Reason)
}

// Dialer dials Meridian's control socket.
type Dialer struct {
	endpoint string
	token    string
	client   *http.Client
}

func NewDialer(server proto.Config) *Dialer {
	base := strings.TrimRight(server.URL.String(), "/")
	return &Dialer{
		endpoint: "ws" + strings.TrimPrefix(base, "http") + proto.ControlPath,
		token:    server.Token,
		// A redirect is answered as a refused upgrade, never followed.
		client: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Message is one message read, or the error that ended reading.
type Message struct {
	Type websocket.MessageType
	Data []byte
	Err  error
}

// Socket is a dialed control socket. A reader reads it all the time, so pings are answered; what
// it reads comes on Reads, and each ping or pong on Pings.
type Socket struct {
	conn  *websocket.Conn
	Reads chan Message
	Pings chan struct{}
	// Closed when the socket is closed, so the reader never waits on a gone session.
	done chan struct{}
}

func (d *Dialer) Dial(ctx context.Context) (*Socket, error) {
	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	pings := make(chan struct{}, 1)
	heard := func() {
		select {
		case pings <- struct{}{}:
		default:
		}
	}
	header := http.Header{}
	header.Set("Authorization", "Bearer "+d.token)
	header.Set("User-Agent", UserAgent())
	conn, response, err := websocket.Dial(dialCtx, d.endpoint, &websocket.DialOptions{
		HTTPClient: d.client,
		HTTPHeader: header,
		OnPingReceived: func(context.Context, []byte) bool {
			heard()
			return true
		},
		OnPongReceived: func(context.Context, []byte) {
			heard()
		},
	})
	if err != nil {
		if response != nil && response.StatusCode != http.StatusSwitchingProtocols {
			return nil, &UpgradeError{Status: response.StatusCode}
		}
		if ctx.Err() == nil && errors.Is(dialCtx.Err(), context.DeadlineExceeded) {
			return nil, errDialTimeout
		}
		return nil, fmt.Errorf("dial: %w", err)
	}
	conn.SetReadLimit(proto.MaxControlBytes)
	socket := &Socket{
		conn:  conn,
		Reads: make(chan Message),
		Pings: pings,
		done:  make(chan struct{}),
	}
	go socket.read()
	return socket, nil
}

// read hands over each message until one fails, and that failure last.
func (s *Socket) read() {
	for {
		message := readMessage(s.conn.Read(context.Background()))
		select {
		case s.Reads <- message:
		case <-s.done:
			return
		}
		if message.Err != nil {
			return
		}
	}
}

func readMessage(kind websocket.MessageType, data []byte, err error) Message {
	if err == nil {
		return Message{Type: kind, Data: data}
	}
	var closed websocket.CloseError
	if errors.As(err, &closed) {
		code, reason := int(closed.Code), closed.Reason
		if closed.Code == websocket.StatusNoStatusRcvd {
			code, reason = int(websocket.StatusNormalClosure), ""
		}
		return Message{Err: &CloseError{Code: code, Reason: reason}}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return Message{Err: ErrConnectionClosed}
	}
	return Message{Err: fmt.Errorf("websocket: %w", err)}
}

// Send writes a text message, waiting at most a few seconds.
func (s *Socket) Send(text string) error {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	err := s.conn.Write(ctx, websocket.MessageText, []byte(text))
	if err == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errWriteTimeout
	}
	return fmt.Errorf("websocket: %w", err)
}

// Close says goodbye, but never waits long for it.
func (s *Socket) Close() {
	close(s.done)
	said := make(chan struct{})
	go func() {
		s.conn.Close(websocket.StatusNormalClosure, "")
		close(said)
	}()
	timer := time.NewTimer(goodbyeTimeout)
	defer timer.Stop()
	select {
	case <-said:
	case <-timer.C:
	}
}
