package main

import (
	"bufio"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/bigint/meridian/proto"
)

// statusClientClosed is nginx's status for a client gone before its response; only ever logged.
const statusClientClosed = 499

// Pending is a request's access line still to write; writing it lets the target go.
type Pending struct {
	Log    *AccessLog
	Line   proto.AccessLine
	Start  time.Time
	Remote bool
	// Nil for another node's copy.
	Lease *Lease
	// "" for none.
	Trace string
}

// Stamp: another node's proxy's trace goes further, so it stands; an app's own never does.
func (p *Pending) Stamp(headers http.Header) {
	if p.Remote && len(headers.Values(xMeridianTrace)) > 0 {
		return
	}
	headers.Del(xMeridianTrace)
	if p.Trace != "" {
		headers.Set(xMeridianTrace, p.Trace)
	}
}

func (p *Pending) Write(status uint16, bytes int64) {
	p.Line.Time = time.Now().UTC().Format(time.RFC3339Nano)
	p.Line.Status = status
	p.Line.Duration = int64(time.Since(p.Start))
	p.Line.RespContentLength = bytes
	p.Log.Write(&p.Line)
	p.Lease.Release()
	p.Lease = nil
}

func (p *Pending) Retarget(target, service string, lease *Lease) {
	p.Line.Target = target
	p.Line.Service = service
	p.Remote = lease == nil
	p.Lease.Release()
	p.Lease = lease
}

// Respond streams the backend's answer. Its line is written at the end, or with 499 when the
// client goes away first.
func (p *Pending) Respond(w http.ResponseWriter, r *http.Request, response *http.Response) {
	defer response.Body.Close()
	removeHopByHop(response.Header)
	p.Stamp(response.Header)
	headers := w.Header()
	for name, values := range response.Header {
		headers[name] = values
	}
	// net/http would guess a Content-Type where the backend sent none.
	if _, ok := headers["Content-Type"]; !ok {
		headers["Content-Type"] = nil
	}
	w.WriteHeader(response.StatusCode)
	status := uint16(response.StatusCode)

	controller := http.NewResponseController(w)
	buffer := make([]byte, 32*1024)
	var bytes int64
	for {
		n, err := response.Body.Read(buffer)
		if n > 0 {
			bytes += int64(n)
			if _, err := w.Write(buffer[:n]); err != nil {
				p.Write(statusClientClosed, bytes)
				return
			}
			if err := controller.Flush(); err != nil {
				p.Write(statusClientClosed, bytes)
				return
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			if r.Context().Err() != nil {
				p.Write(statusClientClosed, bytes)
				return
			}
			// The backend failed mid-body: the client's status stands, and its connection ends
			// so it can't take the body as whole.
			p.Write(status, bytes)
			panic(http.ErrAbortHandler)
		}
	}
	for name, values := range response.Trailer {
		headers[http.TrailerPrefix+name] = values
	}
	p.Write(status, bytes)
}

// RespondEmpty answers status with no body.
func (p *Pending) RespondEmpty(w http.ResponseWriter, status int) {
	p.Stamp(w.Header())
	w.WriteHeader(status)
	p.Write(uint16(status), 0)
}

// Upgrade hands the connection to the backend; the access line is written, with 101, once both
// sides close.
func (p *Pending) Upgrade(w http.ResponseWriter, response *http.Response) {
	p.Stamp(response.Header)
	upstream := response.Body
	client, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		upstream.Close()
		slog.Debug("upgrade failed", "error", err)
		p.Write(http.StatusSwitchingProtocols, 0)
		return
	}
	response.Body = nil
	response.ContentLength = 0
	if err := response.Write(buffered); err == nil {
		err = buffered.Flush()
	}
	if err != nil {
		client.Close()
		upstream.Close()
		slog.Debug("upgrade failed", "error", err)
		p.Write(http.StatusSwitchingProtocols, 0)
		return
	}
	backend, ok := upstream.(io.ReadWriteCloser)
	if !ok {
		client.Close()
		upstream.Close()
		slog.Debug("upgrade failed", "error", "the backend's connection can't be written to")
		p.Write(http.StatusSwitchingProtocols, 0)
		return
	}
	go func() {
		sent := copyBoth(client, buffered.Reader, backend)
		p.Write(http.StatusSwitchingProtocols, sent)
	}()
}

// copyBoth copies both ways until both sides are done, passing on each side's end,
// and is the bytes sent to the client: 0 when either way failed.
func copyBoth(client net.Conn, fromClient *bufio.Reader, backend io.ReadWriteCloser) int64 {
	var once sync.Once
	failed := false
	fail := func() {
		once.Do(func() {
			failed = true
			client.Close()
			backend.Close()
		})
	}
	var toClient int64
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := io.Copy(backend, fromClient); err != nil {
			fail()
			return
		}
		if err := closeWrite(backend); err != nil {
			fail()
		}
	})
	wg.Go(func() {
		n, err := io.Copy(client, backend)
		toClient = n
		if err != nil {
			fail()
			return
		}
		if err := closeWrite(client); err != nil {
			fail()
		}
	})
	wg.Wait()
	client.Close()
	backend.Close()
	if failed {
		return 0
	}
	return toClient
}

// closeWrite tells the other side nothing more is coming, where the connection can say so.
func closeWrite(conn any) error {
	closer, ok := conn.(interface{ CloseWrite() error })
	if !ok {
		return nil
	}
	return closer.CloseWrite()
}

// notFound is not logged: never proxied.
func notFound(w http.ResponseWriter, trace string) {
	if trace != "" {
		w.Header().Set(xMeridianTrace, trace)
	}
	writePlain(w, http.StatusNotFound, "404 page not found\n")
}

func writePlain(w http.ResponseWriter, status int, body string) {
	headers := w.Header()
	headers.Set("Content-Type", "text/plain; charset=utf-8")
	headers.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}
