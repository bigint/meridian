package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/torii/internal/control"
)

func TestDeployCommandArgs(t *testing.T) {
	name, req, wait, err := parseDeploy([]string{"shop-web", "--target", "abc:3000", "--host", "a.test", "--host", "b.test", "--tls",
		"--health-path", "/up", "--health-timeout", "30s", "--drain-timeout", "10s", "--log-request-header", "CF-Connecting-IP",
		"--wait", "1m45s"})
	if err != nil {
		t.Fatal(err)
	}
	want := control.DeployRequest{Target: "abc:3000", Hosts: []string{"a.test", "b.test"}, TLS: true,
		HealthPath: "/up", HealthTimeout: "30s", DrainTimeout: "10s", LogRequestHeaders: []string{"CF-Connecting-IP"}}
	if name != "shop-web" || !reflect.DeepEqual(req, want) || wait != 105*time.Second {
		t.Fatalf("got %q %+v wait=%v", name, req, wait)
	}
}

func TestDeployFlagsBeforeName(t *testing.T) {
	name, req, wait, err := parseDeploy([]string{"--target", "x:1", "--host", "a.test", "svc"})
	if err != nil || name != "svc" || req.Target != "x:1" || wait != 0 {
		t.Fatalf("%q %+v %v %v", name, req, wait, err)
	}
}

func TestDeployArgErrors(t *testing.T) {
	for _, a := range [][]string{{}, {"a", "b", "--target", "x"}, {"a", "--bogus"},
		{"a", "--wait", "soon"}, {"a", "--wait", "-1s"}} {
		if _, _, _, err := parseDeploy(a); err == nil {
			t.Errorf("%v: want error", a)
		}
	}
}

func TestDeployRequestJSONTags(t *testing.T) {
	// Field names the server reports in errors must match the wire names.
	f, _ := reflect.TypeOf(control.DeployRequest{}).FieldByName("HealthPath")
	if f.Tag.Get("json") != "health_path" {
		t.Fatalf("tag = %q", f.Tag)
	}
}

func TestDeployWaitTimesOut(t *testing.T) {
	// A control socket that never answers.
	dir, err := os.MkdirTemp("", "t")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	gone := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet { // the list the CLI reads after timing out
			io.WriteString(w, "[]")
			return
		}
		io.Copy(io.Discard, r.Body) // the server notices a gone client once the body is read
		<-r.Context().Done()
		close(gone)
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })

	start := time.Now()
	err = deployWithin(context.Background(), control.Dial(sock), "svc",
		control.DeployRequest{Target: "x:1", Hosts: []string{"a.test"}}, 100*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
	select {
	case <-gone:
	case <-time.After(2 * time.Second):
		t.Fatal("server request context did not end")
	}
}

// The --wait deadline can pass after the swap, while the old target drains:
// the message must then say it switched, not that it did not.
func TestDeployWaitReportsWhatIsLive(t *testing.T) {
	for name, tc := range map[string]struct {
		target, want string
	}{
		"switched":     {"x:1", "while draining; switched to x:1"},
		"not switched": {"old:1", "not switched to x:1"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, err := os.MkdirTemp("", "t")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(dir) })
			sock := filepath.Join(dir, "s.sock")
			l, err := net.Listen("unix", sock)
			if err != nil {
				t.Fatal(err)
			}
			srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					fmt.Fprintf(w, `[{"name":"svc","target":%q,"hosts":["a.test"]}]`, tc.target)
					return
				}
				io.Copy(io.Discard, r.Body)
				<-r.Context().Done() // still draining when the caller gives up
			})}
			go srv.Serve(l)
			t.Cleanup(func() { srv.Close() })

			err = deployWithin(context.Background(), control.Dial(sock), "svc",
				control.DeployRequest{Target: "x:1", Hosts: []string{"a.test"}}, 100*time.Millisecond)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}
