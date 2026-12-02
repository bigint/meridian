package node

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
)

func TestHTTPSourceSendsETagAnd304(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/agent/desired" || r.Header.Get("Authorization") != "Bearer tok" ||
			!strings.HasPrefix(r.Header.Get("User-Agent"), "kaji-node/") {
			t.Errorf("bad request: %s %v", r.URL.Path, r.Header)
		}
		if r.Header.Get("If-None-Match") == `"rev1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"rev2"`)
		_ = json.NewEncoder(w).Encode(nodeapi.Desired{Revision: "rev2"})
	}))
	defer srv.Close()
	s := NewHTTPSource(srv.URL, "tok", srv.Client())
	_, changed, err := s.Desired(context.Background(), `"rev1"`)
	if err != nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	d, changed, err := s.Desired(context.Background(), "")
	if err != nil || !changed || d.Revision != "rev2" {
		t.Fatalf("d=%+v changed=%v err=%v", d, changed, err)
	}
}

func TestHTTPSource403IsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "secret-body-text")
	}))
	defer srv.Close()
	_, _, err := NewHTTPSource(srv.URL, "tok", srv.Client()).Desired(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "secret-body-text") {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTPSourceBodyLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"revision":"` + strings.Repeat("a", 9<<20) + `"}`))
	}))
	defer srv.Close()
	_, _, err := NewHTTPSource(srv.URL, "tok", srv.Client()).Desired(context.Background(), "")
	if err == nil {
		t.Fatal("want error for a 9 MiB body")
	}
}

func TestReportPostsJSON(t *testing.T) {
	var got nodeapi.Report
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/agent/reports" ||
			r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("bad request: %s %s %v", r.Method, r.URL.Path, r.Header)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	err := NewHTTPSource(srv.URL+"/", "tok", srv.Client()).Report(context.Background(),
		nodeapi.Report{Units: []nodeapi.UnitReport{{Key: "app", Status: "succeeded"}}})
	if err != nil || len(got.Units) != 1 || got.Units[0].Key != "app" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

func TestReportNon2xxIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
	}))
	defer srv.Close()
	err := NewHTTPSource(srv.URL, "tok", srv.Client()).Report(context.Background(), nodeapi.Report{})
	if err == nil || !strings.Contains(err.Error(), "413") {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTPSourceQuotesBareRevision(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("If-None-Match")
		w.WriteHeader(http.StatusNotModified)
	}))
	defer srv.Close()
	if _, _, err := NewHTTPSource(srv.URL, "tok", srv.Client()).Desired(context.Background(), "rev1"); err != nil {
		t.Fatal(err)
	}
	if got != `"rev1"` {
		t.Fatalf("If-None-Match = %q, want %q", got, `"rev1"`)
	}
}

func TestReport429CarriesRetryAfter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	err := NewHTTPSource(srv.URL, "tok", srv.Client()).Report(context.Background(), nodeapi.Report{})
	var later *RetryAfterError
	if !errors.As(err, &later) || later.After != time.Minute {
		t.Fatalf("err = %v, want a RetryAfterError of 1m", err)
	}
}

func TestReport4xxIsRejected(t *testing.T) {
	for _, code := range []int{http.StatusBadRequest, http.StatusRequestEntityTooLarge} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "A unit's key must be 1 to 100 characters.", code)
		}))
		err := NewHTTPSource(srv.URL, "tok", srv.Client()).Report(context.Background(), nodeapi.Report{})
		srv.Close()
		var rejected *RejectedError
		if !errors.As(err, &rejected) || rejected.Status != code || !strings.Contains(rejected.Message, "100 characters") {
			t.Errorf("%d: err = %v, want a RejectedError carrying Meridian's reason", code, err)
		}
	}
}

func TestReportAuthFailureIsNotRejected(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
		}))
		err := NewHTTPSource(srv.URL, "tok", srv.Client()).Report(context.Background(), nodeapi.Report{})
		srv.Close()
		var rejected *RejectedError
		if err == nil || errors.As(err, &rejected) {
			t.Errorf("%d: err = %v, want an error the node retries", code, err)
		}
	}
}
