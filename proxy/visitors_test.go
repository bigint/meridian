package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// listening serves proxy as serve does, with room for so many visitors, and is its address.
func listeningAt(t *testing.T, proxy *Proxy, visitors *Visitors) string {
	t.Helper()
	inner, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gated := newGatedListener(inner, proxy.Gate, visitors)
	server := newServer(proxy)
	go gated.accept()
	go func() { _ = server.Serve(gated) }()
	t.Cleanup(func() { _ = server.Close() })
	return inner.Addr().String()
}

// held is a connection that got an answer and stays open; false when it was closed unanswered.
func held(t *testing.T, addr string) (net.Conn, bool) {
	t.Helper()
	conn, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: other.example.com\r\n\r\n")
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return conn, false
	}
	_, _ = io.Copy(io.Discard, response.Body)
	return conn, true
}

func TestVisitorsPerAddress(t *testing.T) {
	backend := echoHeaders()
	defer backend.Close()
	addr := listeningAt(t, publicProxy(t, backend, false, ""), newVisitors(10, 2))
	first, ok := held(t, addr)
	if _, again := held(t, addr); !ok || !again {
		t.Fatal("refused within the limit")
	}
	if _, ok := held(t, addr); ok {
		t.Fatal("a third connection from one address was served")
	}
	first.Close()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, ok := held(t, addr); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no room after a connection closed")
		}
	}
}

func TestVisitorsTotalAndCloudflare(t *testing.T) {
	visitors := newVisitors(3, 1)
	enter := func(addr string) bool {
		_, ok := visitors.Enter(netip.MustParseAddr(addr), nil)
		return ok
	}
	if !enter("162.158.1.2") || !enter("162.158.1.2") {
		t.Fatal("one of Cloudflare's addresses was held to one visitor's limit")
	}
	if !enter("203.0.113.5") || enter("203.0.113.6") {
		t.Fatal("the total isn't what limits different addresses")
	}
}

func TestLongHeadersAreRefused(t *testing.T) {
	backend := echoHeaders()
	defer backend.Close()
	addr := listeningAt(t, publicProxy(t, backend, false, ""), newVisitors(10, 10))
	for size, want := range map[int]int{32 << 10: http.StatusPermanentRedirect, 128 << 10: http.StatusRequestHeaderFieldsTooLarge} {
		request, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/", nil)
		request.Host = "app.example.com"
		request.Header.Set("Cookie", strings.Repeat("a", size))
		response, err := http.DefaultTransport.RoundTrip(request)
		if err != nil {
			t.Fatalf("%d bytes: %v", size, err)
		}
		response.Body.Close()
		if response.StatusCode != want {
			t.Errorf("%d bytes: got %d, want %d", size, response.StatusCode, want)
		}
	}
}

func shortUpload(t *testing.T, idle time.Duration) {
	was := uploadIdle
	uploadIdle = idle
	t.Cleanup(func() { uploadIdle = was })
}

func TestStalledUploadIsGivenUp(t *testing.T) {
	shortUpload(t, 200*time.Millisecond)
	gone := make(chan error, 1)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.Copy(io.Discard, r.Body)
		gone <- err
	}))
	defer backend.Close()
	addr := listeningAt(t, publicProxy(t, backend, true, ""), newVisitors(10, 10))
	conn, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.WriteString(conn, "POST / HTTP/1.1\r\nHost: app.example.com\r\nContent-Length: 100\r\n\r\nabc")
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, nil)
	if err != nil || response.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("got %v %v, want 408", response, err)
	}
	select {
	case err := <-gone:
		if err == nil {
			t.Fatal("the app took half a body as whole")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the app's connection is still held")
	}
}

func TestSlowUploadGoesThrough(t *testing.T) {
	shortUpload(t, 300*time.Millisecond)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(w, r.Body)
	}))
	defer backend.Close()
	addr := listeningAt(t, publicProxy(t, backend, true, ""), newVisitors(10, 10))
	body, writer := io.Pipe()
	go func() {
		// Longer in all than any one wait may be.
		for n := range 8 {
			time.Sleep(100 * time.Millisecond)
			_, _ = fmt.Fprint(writer, n)
		}
		writer.Close()
	}()
	request, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/", body)
	request.Host = "app.example.com"
	response, err := http.DefaultTransport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if got, err := io.ReadAll(response.Body); err != nil || string(got) != "01234567" {
		t.Fatalf("got %q %v", got, err)
	}
}

// The deadline is the upload's alone: a long answer, before or after the body's end, isn't cut, nor
// is the connection's next request.
func TestLongAnswerOutlivesUploadDeadline(t *testing.T) {
	shortUpload(t, 150*time.Millisecond)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		for range 4 {
			time.Sleep(100 * time.Millisecond)
			_, _ = io.WriteString(w, "data\n")
			_ = http.NewResponseController(w).Flush()
		}
	}))
	defer backend.Close()
	addr := listeningAt(t, publicProxy(t, backend, true, ""), newVisitors(10, 10))
	client := &http.Transport{MaxConnsPerHost: 1}
	defer client.CloseIdleConnections()
	for n := range 2 {
		request, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/", strings.NewReader("hello"))
		request.Host = "app.example.com"
		response, err := client.RoundTrip(request)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || strings.Count(string(got), "data") != 4 {
			t.Fatalf("request %d: got %q %v", n, got, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// Once the app answers, an upload may pause: both ways stay open as long as the app likes.
func TestPausedUploadBesideAnAnswer(t *testing.T) {
	shortUpload(t, 100*time.Millisecond)
	backend := echoAsItReads("")
	defer backend.Close()
	addr := listeningAt(t, publicProxy(t, backend, true, ""), newVisitors(10, 10))
	body, writer := io.Pipe()
	request, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/", body)
	request.Host = "app.example.com"
	response, err := http.DefaultTransport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	time.Sleep(300 * time.Millisecond)
	_, _ = io.WriteString(writer, "late\n")
	writer.Close()
	if got, err := io.ReadAll(response.Body); err != nil || string(got) != "late\n" {
		t.Fatalf("got %q %v", got, err)
	}
}

// An app that answers without reading leaves the rest of the upload: it is let go of soon, not held
// until the visitor goes.
func TestUnreadUploadIsLetGo(t *testing.T) {
	was := uploadLinger
	uploadLinger = 100 * time.Millisecond
	defer func() { uploadLinger = was }()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Else net/http reads the whole body before it answers.
		_ = http.NewResponseController(w).EnableFullDuplex()
		w.WriteHeader(http.StatusForbidden)
	}))
	defer backend.Close()
	addr := listeningAt(t, publicProxy(t, backend, true, ""), newVisitors(10, 10))
	conn, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.WriteString(conn, "POST / HTTP/1.1\r\nHost: app.example.com\r\nContent-Length: 100\r\n\r\nabc")
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, nil)
	if err != nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("got %v %v", response, err)
	}
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("the connection is still held: %v", err)
	}
}

func TestWebSocketOutlivesTheDeadlines(t *testing.T) {
	shortUpload(t, 100*time.Millisecond)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buffered, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
		_, _ = io.Copy(conn, buffered)
	}))
	defer backend.Close()
	addr := listeningAt(t, publicProxy(t, backend, true, ""), newVisitors(10, 10))
	conn, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: app.example.com\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, nil)
	if err != nil || response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("got %v %v", response, err)
	}
	time.Sleep(300 * time.Millisecond)
	_, _ = io.WriteString(conn, "ping\n")
	if got, err := reader.ReadString('\n'); err != nil || got != "ping\n" {
		t.Fatalf("got %q %v", got, err)
	}
}

func TestLogFieldsAreCut(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "https://app.example.com/"+strings.Repeat("p", 9000)+"?"+strings.Repeat("q", 9000), nil)
	request.Method = strings.Repeat("M", 9000)
	request.Header.Set("User-Agent", strings.Repeat("u", 9000))
	line := accessLine(request, request.Host+strings.Repeat("h", 9000), netip.MustParseAddr("203.0.113.5"), &Route{})
	if len(line.Path) != maxLoggedPath || len(line.Query) != maxLoggedPath || len(line.UserAgent) != maxLoggedAgent {
		t.Errorf("path %d, query %d, user agent %d bytes", len(line.Path), len(line.Query), len(line.UserAgent))
	}
	if len(line.Method) > 32 || len(line.Host) > 253 {
		t.Errorf("method %d, host %d bytes", len(line.Method), len(line.Host))
	}
}

// overHTTP2 serves proxy over TLS with the public listener's settings.
func overHTTP2(t *testing.T, proxy *Proxy) *httptest.Server {
	t.Helper()
	front := httptest.NewUnstartedServer(proxy)
	front.Config = newServer(proxy)
	front.EnableHTTP2 = true
	front.StartTLS()
	t.Cleanup(front.Close)
	return front
}

func TestUploadsOverHTTP2(t *testing.T) {
	shortUpload(t, 200*time.Millisecond)
	backend := echoAsItReads("ready\n")
	defer backend.Close()
	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	defer silent.Close()
	send := func(backend *httptest.Server) (*http.Response, *io.PipeWriter) {
		front := overHTTP2(t, publicProxy(t, backend, true, ""))
		body, writer := io.Pipe()
		request, _ := http.NewRequest(http.MethodPost, front.URL, body)
		request.Host = "app.example.com"
		response, err := front.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		if response.ProtoMajor != 2 {
			t.Fatalf("got %s", response.Proto)
		}
		return response, writer
	}

	answered, writer := send(backend)
	defer answered.Body.Close()
	time.Sleep(400 * time.Millisecond)
	_, _ = io.WriteString(writer, "late\n")
	writer.Close()
	if got, err := io.ReadAll(answered.Body); err != nil || string(got) != "ready\nlate\n" {
		t.Errorf("a paused upload beside its answer: got %q %v", got, err)
	}

	stalled, writer := send(silent)
	defer stalled.Body.Close()
	defer writer.Close()
	if stalled.StatusCode != http.StatusRequestTimeout {
		t.Errorf("a stalled upload: got %d, want 408", stalled.StatusCode)
	}
}
