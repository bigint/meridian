package hub

// Hints every replica hears through Postgres: topics that moved, a Cloudflare kick, build log
// text, sessions and agent tokens that ended. Each replica acts on them for what it holds. They
// are hints, not records: one lost costs a refresh, so a listener that lost its connection
// refreshes everyone it serves.

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const channel = "signals"

// Postgres refuses a payload of 8000 bytes or more.
const maxPayload = 7000

// Escaped as JSON, a byte of build log takes at most 6.
const maxBuildText = 1000

const retry = time.Second

// signal is one hint. On the wire it is the string "kick", or an object whose one member names
// the hint: {"topics":[…]}, {"build":{…}}, {"end_session":{…}} or {"token":{…}}.
type signal struct {
	// Kick: the leader's Cloudflare pass should run.
	Kick       bool           `json:"-"`
	Topics     []string       `json:"topics,omitempty"`
	Build      *buildSignal   `json:"build,omitempty"`
	EndSession *sessionSignal `json:"end_session,omitempty"`
	Token      *tokenSignal   `json:"token,omitempty"`
}

type buildSignal struct {
	From       uuid.UUID `json:"from"`
	Deployment uuid.UUID `json:"deployment"`
	Text       string    `json:"text"`
}

type sessionSignal struct {
	From    uuid.UUID `json:"from"`
	Session uuid.UUID `json:"session"`
}

type tokenSignal struct {
	From  uuid.UUID `json:"from"`
	Token uuid.UUID `json:"token"`
}

// signalFields is a signal without its methods, for its object form.
type signalFields signal

func (s signal) MarshalJSON() ([]byte, error) {
	if s.Kick {
		return []byte(`"kick"`), nil
	}
	return json.Marshal(signalFields(s))
}

func (s *signal) UnmarshalJSON(data []byte) error {
	var word string
	if json.Unmarshal(data, &word) == nil {
		if word != "kick" {
			return errors.New("unknown signal")
		}
		*s = signal{Kick: true}
		return nil
	}
	return json.Unmarshal(data, (*signalFields)(s))
}

// say queues the signal; sendSignals sends them in order.
func (h *Hub) say(signal signal) {
	// Strings and ids only: it always encodes.
	payload, _ := json.Marshal(signal)
	h.said.push(string(payload))
}

// sayTopics tells every replica the topics, in as many signals as they need.
func (h *Hub) sayTopics(topics []Topic) {
	batch := []string{}
	size := 0
	for _, topic := range topics {
		text := topic.String()
		if size+len(text)+3 > maxPayload {
			h.say(signal{Topics: batch})
			batch = []string{}
			size = 0
		}
		size += len(text) + 3
		batch = append(batch, text)
	}
	if len(batch) > 0 {
		h.say(signal{Topics: batch})
	}
}

func (h *Hub) sayBuild(deployment uuid.UUID, text string) {
	rest := text
	for rest != "" {
		cut := min(len(rest), maxBuildText)
		for cut < len(rest) && cut > 0 && !utf8.RuneStart(rest[cut]) {
			cut--
		}
		if cut == 0 {
			// Not UTF-8: cut anywhere rather than never.
			cut = min(len(rest), maxBuildText)
		}
		h.say(signal{Build: &buildSignal{From: h.Replica(), Deployment: deployment, Text: rest[:cut]}})
		rest = rest[cut:]
	}
}

// sendSignals sends what was said, in order; what can't be sent still reaches this replica.
func (h *Hub) sendSignals(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.said.ready:
		}
		for _, payload := range h.said.take() {
			if ctx.Err() != nil {
				return
			}
			if err := h.store.Notify(ctx, channel, payload); err != nil {
				slog.Warn("live: couldn't signal the other replicas", "error", err.Error())
				h.heard(payload)
			}
		}
	}
}

func (h *Hub) heard(payload string) {
	var signal signal
	if err := json.Unmarshal([]byte(payload), &signal); err != nil {
		return
	}
	me := h.Replica()
	switch {
	case signal.Kick:
		select {
		case h.kick <- struct{}{}:
		default:
		}
	case signal.Topics != nil:
		topics := make([]Topic, 0, len(signal.Topics))
		for _, text := range signal.Topics {
			if topic, ok := ParseTopic(text); ok {
				topics = append(topics, topic)
			}
		}
		h.fanOut(topics)
	// This replica did each of these itself when it said it.
	case signal.Build != nil:
		if signal.Build.From != me {
			h.buildLogHere(signal.Build.Deployment, signal.Build.Text)
		}
	case signal.EndSession != nil:
		if signal.EndSession.From != me {
			session := signal.EndSession.Session
			h.closeReaders(func(s uuid.UUID) bool { return s == session })
		}
	case signal.Token != nil:
		if signal.Token.From != me {
			h.refuseToken(signal.Token.Token)
		}
	}
}

func (h *Hub) listen(ctx context.Context) {
	for {
		listener, err := Listen(ctx, h.store, channel)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Warn("live: couldn't listen for signals", "error", err.Error())
			if !Sleep(ctx, retry) {
				return
			}
			continue
		}
		h.hear(ctx, listener)
		listener.Close()
		if ctx.Err() != nil {
			return
		}
	}
}

// hear takes signals until the listener fails; then it is made again.
func (h *Hub) hear(ctx context.Context, listener *Listener) {
	for {
		notification, err := listener.Receive(ctx)
		if ctx.Err() != nil {
			return
		}
		switch {
		case err != nil:
			slog.Warn("live: lost the signals", "error", err.Error())
			h.RefreshAll()
			return
		case notification == nil:
			// Made again: what was sent meanwhile is lost.
			h.RefreshAll()
		default:
			h.heard(notification.Payload)
		}
	}
}
