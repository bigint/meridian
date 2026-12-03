package api

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/auth"
)

// peopleServer is a signed-up server whose clocks, the API's and auth's, a
// test may move.
func peopleServer(t *testing.T) (*testServer, string, *time.Time) {
	t.Helper()
	s := newServer(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	s.deps.Now = clock
	s.deps.Auth = auth.NewService(s.deps.Store, s.deps.Config.SecretKeyBase, clock)
	s.handler = NewHandler(s.deps)
	w := s.do("POST", "/api/first_run", firstRunBody(), "")
	if w.Code != 201 {
		t.Fatalf("first run: %d %s", w.Code, w.Body)
	}
	return s, sessionCookie(t, w).Value, &now
}

// invite asks for an invite to email and returns its token, from the URL.
func invite(t *testing.T, s *testServer, cookie, email string) string {
	t.Helper()
	w := s.do("POST", "/api/invites", `{"email":"`+email+`"}`, cookie)
	if w.Code != 201 {
		t.Fatalf("invite: %d %s", w.Code, w.Body)
	}
	var body struct{ URL string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	i := strings.LastIndex(body.URL, "/invite/")
	if !strings.HasPrefix(body.URL, "http://meridian.test/invite/") || i < 0 {
		t.Fatalf("url = %q", body.URL)
	}
	return body.URL[i+len("/invite/"):]
}

func accept(s *testServer, token string) int {
	return s.do("POST", "/api/invites/accept", `{"token":"`+token+`","name":"Grace","password":"another long password"}`, "").Code
}

func TestInviteAcceptOnce(t *testing.T) {
	s, cookie, _ := peopleServer(t)
	token := invite(t, s, cookie, "grace@example.com")
	w := s.do("POST", "/api/invites/accept", `{"token":"`+token+`","name":"Grace","password":"another long password"}`, "")
	if w.Code != 201 {
		t.Fatalf("accept: %d %s", w.Code, w.Body)
	}
	// The new person is signed in as themselves.
	me := s.do("GET", "/api/session", "", sessionCookie(t, w).Value)
	if !strings.Contains(me.Body.String(), "grace@example.com") {
		t.Fatalf("session: %s", me.Body)
	}
	if code := accept(s, token); code != 410 {
		t.Fatalf("second accept: %d, want 410", code)
	}
	// And they can sign in with their password.
	if w := s.do("POST", "/api/session", `{"email_address":"grace@example.com","password":"another long password"}`, ""); w.Code != 204 {
		t.Fatalf("sign in: %d %s", w.Code, w.Body)
	}
}

func TestInviteExpires(t *testing.T) {
	s, cookie, now := peopleServer(t)
	token := invite(t, s, cookie, "grace@example.com")
	*now = now.Add(7*24*time.Hour + time.Second)
	if code := accept(s, token); code != 410 {
		t.Fatalf("accept after 7 days: %d, want 410", code)
	}
	if code := accept(s, "not-a-token"); code != 410 {
		t.Fatalf("an unknown token: %d, want 410", code)
	}
}

func TestInviteRefusesAnExistingUser(t *testing.T) {
	s, cookie, _ := peopleServer(t)
	w := s.do("POST", "/api/invites", `{"email":"`+strings.ToUpper(testEmail)+`"}`, cookie)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "already") {
		t.Fatalf("invite an existing user: %d %s", w.Code, w.Body)
	}
	if w := s.do("POST", "/api/invites", `{"email":"nope"}`, cookie); w.Code != 422 {
		t.Fatalf("a bad address: %d %s", w.Code, w.Body)
	}
}

func TestPeopleListsUsersAndOpenInvites(t *testing.T) {
	s, cookie, _ := peopleServer(t)
	token := invite(t, s, cookie, "grace@example.com")
	w := s.do("GET", "/api/people", "", cookie)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	if !strings.Contains(body, testEmail) || !strings.Contains(body, "grace@example.com") || strings.Contains(body, token) {
		t.Fatalf("people: %s", body)
	}
	var people struct {
		Invites []struct{ ID int64 }
	}
	json.Unmarshal(w.Body.Bytes(), &people)
	if len(people.Invites) != 1 {
		t.Fatalf("invites: %s", body)
	}
	if w := s.do("DELETE", "/api/invites/"+strconv.FormatInt(people.Invites[0].ID, 10), "", cookie); w.Code != 204 {
		t.Fatalf("delete invite: %d %s", w.Code, w.Body)
	}
	if code := accept(s, token); code != 410 {
		t.Fatalf("a deleted invite: %d, want 410", code)
	}
}

func TestCannotRemoveSelf(t *testing.T) {
	s, cookie, _ := peopleServer(t)
	if w := s.do("DELETE", "/api/users/1", "", cookie); w.Code != 422 {
		t.Fatalf("remove self: %d %s", w.Code, w.Body)
	}
	token := invite(t, s, cookie, "grace@example.com")
	w := s.do("POST", "/api/invites/accept", `{"token":"`+token+`","name":"Grace","password":"another long password"}`, "")
	grace := sessionCookie(t, w).Value
	if w := s.do("DELETE", "/api/users/2", "", cookie); w.Code != 204 {
		t.Fatalf("remove grace: %d %s", w.Code, w.Body)
	}
	// Removing someone signs them out everywhere.
	if w := s.do("GET", "/api/session", "", grace); w.Code != 401 {
		t.Fatalf("grace's session after removal: %d", w.Code)
	}
	if w := s.do("DELETE", "/api/users/2", "", cookie); w.Code != 404 {
		t.Fatalf("remove again: %d", w.Code)
	}
}
