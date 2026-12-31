package main

import (
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

// Variables, so tests needn't wait them out.
var (
	// uploadIdle is how long a request's body may bring nothing at all before the request is given
	// up. Any byte starts it again, so a large upload over a slow line takes as long as it takes.
	uploadIdle = 60 * time.Second
	// uploadLinger is how long what is left of a body is waited for once its request is answered.
	uploadLinger = 5 * time.Second
)

// Upload is a request's body as the visitor sends it. One that stalls would otherwise hold the app's
// connection, and its lease, for good. The deadline is the visitor's connection's, or its HTTP/2
// stream's, so it goes once the app answers: an answer may take as long as it likes.
type Upload struct {
	io.ReadCloser
	conn *http.ResponseController

	// Held while the body is being read.
	reading sync.Mutex
	mu      sync.Mutex
	stalled bool
	// Whether the deadline is still the upload's to set.
	watched bool
	ended   bool
}

func newUpload(body io.ReadCloser, conn *http.ResponseController) *Upload {
	return &Upload{ReadCloser: body, conn: conn, watched: true}
}

func (u *Upload) Read(p []byte) (int, error) {
	u.reading.Lock()
	defer u.reading.Unlock()
	u.mu.Lock()
	if u.watched {
		_ = u.conn.SetReadDeadline(time.Now().Add(uploadIdle))
	}
	u.mu.Unlock()
	n, err := u.ReadCloser.Read(p)
	if err != nil {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.ended = err == io.EOF
		if u.watched {
			u.stalled = errors.Is(err, os.ErrDeadlineExceeded)
			// net/http now watches the connection for the visitor leaving, which mustn't end with it.
			u.unwatch()
		}
	}
	return n, err
}

// Answered: the app has answered.
func (u *Upload) Answered() {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.watched {
		u.unwatch()
	}
}

func (u *Upload) unwatch() {
	u.watched = false
	_ = u.conn.SetReadDeadline(time.Time{})
}

// Stalled is whether the upload was given up.
func (u *Upload) Stalled() bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.stalled
}

// Done, last in the request's handler, bounds the wait for a body the app didn't read whole:
// net/http reads on to use the connection again.
func (u *Upload) Done() {
	if u == nil {
		return
	}
	u.mu.Lock()
	u.watched = false
	ended := u.ended
	if !ended {
		// A read still waiting ends first: net/http would end it itself, and the deadline with it.
		_ = u.conn.SetReadDeadline(time.Unix(1, 0))
	}
	u.mu.Unlock()
	if ended {
		return
	}
	u.reading.Lock()
	defer u.reading.Unlock()
	_ = u.conn.SetReadDeadline(time.Now().Add(uploadLinger))
}
