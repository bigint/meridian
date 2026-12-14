// Without a TTY a line may span frames with the other stream's in between, so each stream
// assembles its own.

package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bigint/meridian/proto"
	"github.com/moby/moby/client"
)

const maxTimestamp = 40

// One byte past the longest line is enough to know the message is too long.
const maxRawLine = maxTimestamp + 1 + proto.MaxMessageBytes + 1

// LogsFrom is where a read of the logs starts: LogsFromTail(n) or LogsFromAfter(at).
type LogsFrom struct {
	tail  uint32
	after *time.Time
}

// LogsFromTail starts n lines from the end.
func LogsFromTail(n uint32) LogsFrom {
	return LogsFrom{tail: n}
}

// LogsFromAfter starts with the first line stamped after at.
func LogsFromAfter(at time.Time) LogsFrom {
	return LogsFrom{after: &at}
}

type Line struct {
	At      *time.Time
	T       string
	Stream  proto.LineStream
	Message string
}

func (l Line) LogLine() proto.LogLine {
	return proto.LogLine{T: l.T, S: l.Stream, M: l.Message}
}

// LogReader is a container's log lines, as Docker sends them. Docker is asked only when the first
// line is wanted.
type LogReader struct {
	ctx     context.Context
	docker  *client.Client
	id      string
	options client.ContainerLogsOptions
	body    io.ReadCloser
	frames  *bufio.Reader
	out     splitter
	err     splitter
	ready   []Line
	// Docker's `since` takes whole seconds, so lines at or before this are left out here.
	after   *time.Time
	started bool
	ended   bool
	// How it ended, given once; io.EOF after that.
	endErr error
}

func openLogs(ctx context.Context, docker *client.Client, id string, follow bool, from LogsFrom) *LogReader {
	options := client.ContainerLogsOptions{
		Follow:     follow,
		ShowStdout: true,
		ShowStderr: true,
		Timestamps: true,
	}
	if from.after == nil {
		options.Tail = strconv.FormatUint(uint64(from.tail), 10)
	} else {
		since := from.after.Unix()
		if since < math.MinInt32 || since > math.MaxInt32 {
			since = 0
		}
		options.Since = strconv.FormatInt(since, 10)
		options.Tail = "all"
	}
	return &LogReader{
		ctx:     ctx,
		docker:  docker,
		id:      id,
		options: options,
		out:     splitter{stream: proto.LineStreamOut},
		err:     splitter{stream: proto.LineStreamErr},
		after:   from.after,
	}
}

// Next is the next line; io.EOF once the stream has ended. Another error is given once, after
// which the stream has ended: Opened tells whether it ever opened.
func (r *LogReader) Next() (Line, error) {
	for {
		if len(r.ready) > 0 {
			line := r.ready[0]
			r.ready = r.ready[1:]
			return line, nil
		}
		if r.ended {
			err := r.endErr
			r.endErr = io.EOF
			return Line{}, err
		}
		stderr, message, err := r.readFrame()
		if errors.Is(err, io.EOF) {
			r.finish(io.EOF)
			continue
		}
		if err != nil {
			r.finish(api("read the logs", err))
			continue
		}
		r.started = true
		splitter := &r.out
		if stderr {
			splitter = &r.err
		}
		for _, line := range splitter.write(message) {
			r.keep(line)
		}
	}
}

// Opened is whether Docker sent anything: an error from Next before that is a stream that never
// opened.
func (r *LogReader) Opened() bool {
	return r.started
}

// Close ends the stream. It is not for a Next that is still waiting: end the Logs ctx to stop
// that.
func (r *LogReader) Close() error {
	r.ended = true
	r.endErr = io.EOF
	r.ready = nil
	if r.body == nil {
		return nil
	}
	return r.body.Close()
}

func (r *LogReader) readFrame() (bool, []byte, error) {
	if r.body == nil {
		body, err := r.docker.ContainerLogs(r.ctx, r.id, r.options)
		if err != nil {
			return false, nil, err
		}
		r.body = body
		r.frames = bufio.NewReader(body)
	}
	return readFrame(r.frames)
}

func (r *LogReader) finish(err error) {
	if line, ok := r.out.flush(); ok {
		r.keep(line)
	}
	if line, ok := r.err.flush(); ok {
		r.keep(line)
	}
	r.ended = true
	r.endErr = err
	if r.body != nil {
		r.body.Close()
	}
}

func (r *LogReader) keep(line Line) {
	early := r.after != nil && line.At != nil && !line.At.After(*r.after)
	if !early {
		r.ready = append(r.ready, line)
	}
}

// readFrame reads one of Docker's log frames from a container without a TTY: [stream, 0, 0, 0,
// size as big-endian u32], then size bytes; stream 2 is stderr. Bytes at the end that make no
// whole frame come as stdout.
func readFrame(frames *bufio.Reader) (bool, []byte, error) {
	var header [8]byte
	n, err := io.ReadFull(frames, header[:])
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return false, header[:n], nil
	}
	if err != nil {
		return false, nil, err
	}
	if header[0] > 2 || header[1] != 0 || header[2] != 0 || header[3] != 0 {
		return false, nil, fmt.Errorf("invalid multiplexed frame header: %v", header)
	}
	message := make([]byte, binary.BigEndian.Uint32(header[4:]))
	n, err = io.ReadFull(frames, message)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return false, message[:n], nil
	}
	if err != nil {
		return false, nil, err
	}
	return header[0] == 2, message, nil
}

type splitter struct {
	stream proto.LineStream
	buf    []byte
}

func (s *splitter) write(chunk []byte) []Line {
	var lines []Line
	for len(chunk) > 0 {
		newline := bytes.IndexByte(chunk, '\n')
		part := chunk
		if newline >= 0 {
			part = chunk[:newline]
		}
		room := max(maxRawLine-len(s.buf), 0)
		s.buf = append(s.buf, part[:min(len(part), room)]...)
		if newline < 0 {
			break
		}
		if line, ok := s.flush(); ok {
			lines = append(lines, line)
		}
		chunk = chunk[newline+1:]
	}
	return lines
}

func (s *splitter) flush() (Line, bool) {
	if len(s.buf) == 0 {
		return Line{}, false
	}
	line := parseLine(s.buf, s.stream)
	s.buf = s.buf[:0]
	return line, true
}

func parseLine(raw []byte, stream proto.LineStream) Line {
	space := bytes.IndexByte(raw, ' ')
	if space > 0 && space <= maxTimestamp && utf8.Valid(raw[:space]) {
		t := string(raw[:space])
		at, err := time.Parse(time.RFC3339, t)
		if err == nil {
			return Line{At: &at, T: t, Stream: stream, Message: cleanMessage(raw[space+1:])}
		}
	}
	return Line{Stream: stream, Message: cleanMessage(raw)}
}

// cleanMessage is at most proto.MaxMessageBytes, the ellipsis included.
func cleanMessage(raw []byte) string {
	raw = bytes.TrimSuffix(raw, []byte("\r"))
	message := strings.ToValidUTF8(string(raw), "\uFFFD")
	if len(message) <= proto.MaxMessageBytes {
		return message
	}
	cut := proto.MaxMessageBytes - len(proto.Ellipsis)
	for cut > 0 && !utf8.RuneStart(message[cut]) {
		cut--
	}
	return message[:cut] + proto.Ellipsis
}
