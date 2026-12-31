package api

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/store/storetest"
	"github.com/bigint/meridian/server/world"
)

const (
	testEmail    = "owner@example.com"
	testPassword = "correct horse battery"
)

// testAPI is the API on a database of its own, and the cookie of its Owner.
type testAPI struct {
	*AppState
	router http.Handler
	cookie string
}

func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	st := storetest.Open(t)
	ctx := context.Background()
	worlds, err := world.Load(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	s := NewAppState(config.Config{SecretKey: "test"}, st, presence.Started{}, worlds)
	owner, err := s.Auth.CreateFirstUser(ctx, auth.FirstRunRequest{
		SetupCode: s.Auth.SetupCode(), EmailAddress: testEmail, Password: testPassword,
	})
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := s.startSession(ctx, owner, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &testAPI{AppState: s, router: s.Router(nil), cookie: cookie}
}

// do sends the Owner's request, and reads the answer into out unless it is nil.
func (a *testAPI) do(t *testing.T, method string, path string, body any, out any) *httptest.ResponseRecorder {
	t.Helper()
	sent := io.Reader(http.NoBody)
	if body != nil {
		text, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		sent = strings.NewReader(string(text))
	}
	r := httptest.NewRequest(method, path, sent)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Cookie", strings.Split(a.cookie, ";")[0])
	w := httptest.NewRecorder()
	a.router.ServeHTTP(w, r)
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s answered %d %q: %v", method, path, w.Code, w.Body, err)
		}
	}
	return w
}
