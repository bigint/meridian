package main

import (
	"errors"
	"io"
	"sync"
)

var errTakenBack = errors.New("the request body went to another address")

// Lent is a request body that, until the backend first reads it, can be taken back and sent to
// another address. Closing it leaves the body open, for that.
type Lent struct {
	mu        sync.Mutex
	body      io.ReadCloser
	read      bool
	takenBack bool
}

func newLent(body io.ReadCloser) *Lent {
	return &Lent{body: body}
}

func (l *Lent) Read(p []byte) (int, error) {
	l.mu.Lock()
	if l.takenBack {
		l.mu.Unlock()
		return 0, errTakenBack
	}
	l.read = true
	l.mu.Unlock()
	return l.body.Read(p)
}

func (l *Lent) Close() error {
	return nil
}

// Take is the body, unless the backend has started reading it.
func (l *Lent) Take() (io.ReadCloser, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.read || l.takenBack {
		return nil, false
	}
	l.takenBack = true
	return l.body, true
}
