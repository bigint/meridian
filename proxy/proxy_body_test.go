package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// echoAsItReads answers with its headers and first, then each line of the request as it arrives.
func echoAsItReads(first string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		controller := http.NewResponseController(w)
		_ = controller.EnableFullDuplex()
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, first)
		_ = controller.Flush()
		lines := bufio.NewReader(r.Body)
		for {
			line, err := lines.ReadString('\n')
			_, _ = io.WriteString(w, line)
			_ = controller.Flush()
			if err != nil {
				return
			}
		}
	}))
}

func TestAnswerWhileTheUploadArrives(t *testing.T) {
	t.Run("body first", func(t *testing.T) { answerWhileTheUploadArrives(t, "ready\n") })
	t.Run("headers alone first", func(t *testing.T) { answerWhileTheUploadArrives(t, "") })
}

func answerWhileTheUploadArrives(t *testing.T, first string) {
	backend := echoAsItReads(first)
	defer backend.Close()
	front := httptest.NewServer(publicProxy(t, backend, true, ""))
	defer front.Close()
	conn, err := net.Dial("tcp", front.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = fmt.Fprint(conn, "POST / HTTP/1.1\r\nHost: app.example.com\r\nTransfer-Encoding: chunked\r\n\r\n")
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatalf("no answer while the upload is open: %v", err)
	}
	lines := bufio.NewReader(response.Body)
	if first != "" {
		if got, err := lines.ReadString('\n'); err != nil || got != first {
			t.Fatalf("first came %q (%v)", got, err)
		}
	}
	for i := range 3 {
		line := fmt.Sprintf("line %d\n", i)
		_, _ = fmt.Fprintf(conn, "%x\r\n%s\r\n", len(line), line)
		got, err := lines.ReadString('\n')
		if err != nil || got != line {
			t.Fatalf("line %d came back as %q (%v)", i, got, err)
		}
	}
	_, _ = fmt.Fprint(conn, "0\r\n\r\n")
	if rest, err := io.ReadAll(lines); err != nil || strings.TrimSpace(string(rest)) != "" {
		t.Fatalf("at the end: %q %v", rest, err)
	}
}
