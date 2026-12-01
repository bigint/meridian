package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bigint/meridian/server/internal/githost"
)

func accountCount(t *testing.T, s *testServer) int {
	t.Helper()
	var n int
	if err := s.deps.Store.ReadDB().QueryRow(`SELECT count(*) FROM accounts`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func eventCount(t *testing.T, s *testServer) int {
	t.Helper()
	var n int
	if err := s.deps.Store.ReadDB().QueryRow(`SELECT count(*) FROM events`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

type newestEvent struct{ action, subjectType, summary string }

func lastEvent(t *testing.T, s *testServer) newestEvent {
	t.Helper()
	var e newestEvent
	err := s.deps.Store.ReadDB().QueryRow(
		`SELECT action, coalesce(subject_type, ''), json_extract(details, '$.summary') FROM events ORDER BY id DESC LIMIT 1`,
	).Scan(&e.action, &e.subjectType, &e.summary)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

type settingsBody struct {
	Account struct {
		LocationName *string  `json:"location_name"`
		Latitude     *float64 `json:"latitude"`
		Longitude    *float64 `json:"longitude"`
	} `json:"account"`
	User        User `json:"user"`
	Connections struct {
		GitHub struct {
			Mode  string  `json:"mode"`
			AppID *string `json:"app_id"`
		} `json:"github"`
		Kamal struct {
			Version string `json:"version"`
		} `json:"kamal"`
	} `json:"connections"`
}

func getSettings(t *testing.T, s *testServer, cookie string) (settingsBody, string) {
	t.Helper()
	w := s.do("GET", "/api/settings", "", cookie)
	if w.Code != 200 {
		t.Fatalf("GET settings: %d %s", w.Code, w.Body)
	}
	var b settingsBody
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	return b, w.Body.String()
}

func TestThereIsAlwaysOneAccount(t *testing.T) {
	s := signedUp(t)
	cookie := cookieFor(t, s)
	if n := accountCount(t, s); n != 0 {
		t.Fatalf("%d accounts before the first read", n)
	}
	for range 2 {
		b, raw := getSettings(t, s, cookie)
		if b.Account.LocationName != nil || b.Account.Latitude != nil || b.Account.Longitude != nil {
			t.Fatalf("account = %+v", b.Account)
		}
		if !strings.Contains(raw, `"account":{"latitude":null,"location_name":null,"longitude":null}`) {
			t.Fatalf("body = %s", raw)
		}
	}
	if n := accountCount(t, s); n != 1 {
		t.Fatalf("%d accounts, want 1", n)
	}
}

func TestTheInstallsPlaceIsSavedAndRecorded(t *testing.T) {
	s := signedUp(t)
	cookie := cookieFor(t, s)
	w := s.do("PUT", "/api/settings/account", `{"location_name":"Singapore","latitude":1.35,"longitude":103.82}`, cookie)
	if w.Code != 204 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	b, _ := getSettings(t, s, cookie)
	if b.Account.LocationName == nil || *b.Account.LocationName != "Singapore" ||
		b.Account.Latitude == nil || *b.Account.Latitude != 1.35 ||
		b.Account.Longitude == nil || *b.Account.Longitude != 103.82 {
		t.Fatalf("account = %+v", b.Account)
	}
	if e := lastEvent(t, s); e != (newestEvent{"settings.updated", "Account", "Updated settings"}) {
		t.Fatalf("event = %+v", e)
	}
	if n := accountCount(t, s); n != 1 {
		t.Fatalf("%d accounts, want 1", n)
	}

	// Clearing the place stores nothing.
	if w := s.do("PUT", "/api/settings/account", `{"location_name":"","latitude":null,"longitude":null}`, cookie); w.Code != 204 {
		t.Fatalf("PUT clear: %d %s", w.Code, w.Body)
	}
	b, _ = getSettings(t, s, cookie)
	if b.Account.LocationName != nil || b.Account.Latitude != nil || b.Account.Longitude != nil {
		t.Fatalf("account = %+v", b.Account)
	}
}

func TestAPlaceOffTheGlobeIsRefused(t *testing.T) {
	s := signedUp(t)
	cookie := cookieFor(t, s)
	w := s.do("PUT", "/api/settings/account", `{"location_name":null,"latitude":120,"longitude":null}`, cookie)
	if w.Code != 422 || strings.TrimSpace(w.Body.String()) != `{"errors":{"latitude":["must be in -90..90"]}}` {
		t.Fatalf("latitude: %d %s", w.Code, w.Body)
	}
	w = s.do("PUT", "/api/settings/account", `{"location_name":null,"latitude":null,"longitude":-181}`, cookie)
	if w.Code != 422 || strings.TrimSpace(w.Body.String()) != `{"errors":{"longitude":["must be in -180..180"]}}` {
		t.Fatalf("longitude: %d %s", w.Code, w.Body)
	}
	b, _ := getSettings(t, s, cookie)
	if b.Account.Latitude != nil || b.Account.Longitude != nil {
		t.Fatalf("account = %+v", b.Account)
	}
	var events int
	if err := s.deps.Store.ReadDB().QueryRow(`SELECT count(*) FROM events WHERE action = 'settings.updated'`).Scan(&events); err != nil || events != 0 {
		t.Fatalf("%d settings events, %v", events, err)
	}
}

func TestANewNameKeepsThePersonSignedIn(t *testing.T) {
	s := signedUp(t)
	cookie, other := cookieFor(t, s), cookieFor(t, s)
	w := s.do("PUT", "/api/settings/user", `{"name":"Ada King","email_address":"`+testEmail+`","password":""}`, cookie)
	if w.Code != 204 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	w = s.do("GET", "/api/session", "", cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"display_name":"Ada King"`) {
		t.Fatalf("GET session: %d %s", w.Code, w.Body)
	}
	if w := s.do("GET", "/api/session", "", other); w.Code != 200 {
		t.Fatalf("the other session: %d", w.Code)
	}
	b, _ := getSettings(t, s, cookie)
	if b.User.Name != "Ada King" || b.User.EmailAddress != testEmail {
		t.Fatalf("user = %+v", b.User)
	}
	if w := s.do("POST", "/api/session", credentials(testPassword), ""); w.Code != 204 {
		t.Fatalf("the old password: %d", w.Code)
	}
}

func TestANewPasswordSignsOutEverywhereElse(t *testing.T) {
	s := signedUp(t)
	cookie, other := cookieFor(t, s), cookieFor(t, s)
	w := s.do("PUT", "/api/settings/user", `{"name":"Ada","email_address":"`+testEmail+`","password":"a brand new password"}`, cookie)
	if w.Code != 204 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	if w := s.do("GET", "/api/session", "", other); w.Code != 401 {
		t.Fatalf("the other session: %d", w.Code)
	}
	if w := s.do("GET", "/api/settings", "", cookie); w.Code != 200 {
		t.Fatalf("this session: %d", w.Code)
	}
	if w := s.do("POST", "/api/session", credentials("a brand new password"), ""); w.Code != 204 {
		t.Fatalf("the new password: %d", w.Code)
	}
	if w := s.do("POST", "/api/session", credentials(testPassword), ""); w.Code != 401 {
		t.Fatalf("the old password: %d", w.Code)
	}
	if e := lastEvent(t, s); e != (newestEvent{"user.updated", "User", "Updated your account"}) {
		t.Fatalf("event = %+v", e)
	}
}

func TestUserValidates(t *testing.T) {
	cases := []struct{ name, body, field, want string }{
		{"blank email", `{"name":"X","email_address":"","password":""}`, "email_address", "can't be blank"},
		{"bad email", `{"name":"X","email_address":"nope","password":""}`, "email_address", "is invalid"},
		{"short password", `{"name":"X","email_address":"` + testEmail + `","password":"` + strings.Repeat("a", 11) + `"}`, "password", "is too short (minimum is 12 characters)"},
		{"long password", `{"name":"X","email_address":"` + testEmail + `","password":"` + strings.Repeat("a", 73) + `"}`, "password", "is too long (maximum is 72 characters)"},
	}
	s := signedUp(t)
	cookie, other := cookieFor(t, s), cookieFor(t, s)
	for _, c := range cases {
		w := s.do("PUT", "/api/settings/user", c.body, cookie)
		want := `{"errors":{"` + c.field + `":["` + c.want + `"]}}`
		if w.Code != 422 || strings.TrimSpace(w.Body.String()) != want {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
	b, _ := getSettings(t, s, cookie)
	if b.User.Name != "Ada" || b.User.EmailAddress != testEmail {
		t.Fatalf("user = %+v", b.User)
	}
	if w := s.do("GET", "/api/session", "", other); w.Code != 200 {
		t.Fatalf("the other session: %d", w.Code)
	}
	if w := s.do("POST", "/api/session", credentials(testPassword), ""); w.Code != 204 {
		t.Fatalf("the password: %d", w.Code)
	}
}

func TestPasswordIsNeverLoggedOrRecorded(t *testing.T) {
	const secret = "sup3r-s3cret-passw0rd"
	s := signedUp(t)
	cookie := cookieFor(t, s)
	w := s.do("PUT", "/api/settings/user", `{"name":"Ada","email_address":"`+testEmail+`","password":"`+secret+`"}`, cookie)
	if w.Code != 204 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	if strings.Contains(s.logs.String(), secret) || strings.Contains(w.Body.String(), secret) {
		t.Fatal("the password is in the log or the response")
	}
	rows, err := s.deps.Store.ReadDB().Query(`SELECT details FROM events`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(d, secret) {
			t.Fatalf("an event holds the password: %s", d)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestConnections(t *testing.T) {
	const token, key = "ghp_testtoken123", "-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----"
	appID := "123"
	cases := []struct {
		name  string
		cfg   githost.Config
		mode  string
		appID *string
	}{
		{"token", githost.Config{Token: token}, "token", nil},
		{"app", githost.Config{AppID: "123", PrivateKey: key}, "app", &appID},
		{"none", githost.Config{}, "none", nil},
	}
	for _, c := range cases {
		s := signedUp(t)
		s.deps.GitHub = c.cfg
		s.deps.KamalVersion = "2.12.0"
		s.handler = NewHandler(s.deps)
		b, raw := getSettings(t, s, cookieFor(t, s))
		g := b.Connections.GitHub
		if g.Mode != c.mode || (g.AppID == nil) != (c.appID == nil) || (c.appID != nil && *g.AppID != *c.appID) {
			t.Errorf("%s: github = %+v", c.name, g)
		}
		if b.Connections.Kamal.Version != "2.12.0" {
			t.Errorf("%s: kamal = %+v", c.name, b.Connections.Kamal)
		}
		if strings.Contains(raw, token) || strings.Contains(raw, "PRIVATE KEY") {
			t.Errorf("%s: the body holds a secret: %s", c.name, raw)
		}
	}
}

// bodyWithout is a full JSON body with the named key left out.
func bodyWithout(t *testing.T, full map[string]any, key string) string {
	t.Helper()
	body := map[string]any{}
	for k, v := range full {
		if k != key {
			body[k] = v
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAccountSettingsNeedEveryKey(t *testing.T) {
	s := signedUp(t)
	cookie := cookieFor(t, s)
	full := map[string]any{"location_name": "Singapore", "latitude": 1.35, "longitude": 103.82}
	if w := s.do("PUT", "/api/settings/account", bodyWithout(t, full, ""), cookie); w.Code != 204 {
		t.Fatalf("full body: %d %s", w.Code, w.Body)
	}
	events := eventCount(t, s)
	for key := range full {
		w := s.do("PUT", "/api/settings/account", bodyWithout(t, full, key), cookie)
		want := `{"errors":{"` + key + `":["is required"]}}`
		if w.Code != 422 || strings.TrimSpace(w.Body.String()) != want {
			t.Errorf("without %s: %d %s", key, w.Code, w.Body)
		}
		b, _ := getSettings(t, s, cookie)
		if b.Account.LocationName == nil || *b.Account.LocationName != "Singapore" || b.Account.Latitude == nil || *b.Account.Latitude != 1.35 ||
			b.Account.Longitude == nil || *b.Account.Longitude != 103.82 {
			t.Errorf("without %s: account = %+v", key, b.Account)
		}
	}
	if n := eventCount(t, s); n != events {
		t.Errorf("%d events, want %d", n, events)
	}
}

func TestNullCoordinatesClearThem(t *testing.T) {
	s := signedUp(t)
	cookie := cookieFor(t, s)
	if w := s.do("PUT", "/api/settings/account", `{"location_name":"Singapore","latitude":1.35,"longitude":103.82}`, cookie); w.Code != 204 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := s.do("PUT", "/api/settings/account", `{"location_name":"Singapore","latitude":null,"longitude":103.82}`, cookie); w.Code != 204 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	b, _ := getSettings(t, s, cookie)
	if b.Account.Latitude != nil || b.Account.Longitude == nil || *b.Account.Longitude != 103.82 || b.Account.LocationName == nil {
		t.Fatalf("account = %+v", b.Account)
	}
	if w := s.do("PUT", "/api/settings/account", `{"location_name":null,"latitude":null,"longitude":null}`, cookie); w.Code != 204 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	b, _ = getSettings(t, s, cookie)
	if b.Account.LocationName != nil || b.Account.Latitude != nil || b.Account.Longitude != nil {
		t.Fatalf("account = %+v", b.Account)
	}
}

func TestUserSettingsNeedEveryKey(t *testing.T) {
	s := signedUp(t)
	cookie := cookieFor(t, s)
	full := map[string]any{"name": "Ada King", "email_address": testEmail, "password": ""}
	if w := s.do("PUT", "/api/settings/user", bodyWithout(t, full, ""), cookie); w.Code != 204 {
		t.Fatalf("full body with a blank password: %d %s", w.Code, w.Body)
	}
	for key := range full {
		w := s.do("PUT", "/api/settings/user", bodyWithout(t, full, key), cookie)
		want := `{"errors":{"` + key + `":["is required"]}}`
		if w.Code != 422 || strings.TrimSpace(w.Body.String()) != want {
			t.Errorf("without %s: %d %s", key, w.Code, w.Body)
		}
	}
	b, _ := getSettings(t, s, cookie)
	if b.User.Name != "Ada King" || b.User.EmailAddress != testEmail {
		t.Fatalf("user = %+v", b.User)
	}
	// The blank password kept the current one.
	if w := s.do("POST", "/api/session", credentials(testPassword), ""); w.Code != 204 {
		t.Fatalf("the password: %d", w.Code)
	}
}
