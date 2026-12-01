package auth

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

type clock struct{ now time.Time }

func (c *clock) Now() time.Time          { return c.now }
func (c *clock) Advance(d time.Duration) { c.now = c.now.Add(d) }

func newClock() *clock { return &clock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)} }

func newService(t *testing.T) (*Service, *clock, *store.Store) {
	t.Helper()
	s := storetest.NewMigrated(t)
	c := newClock()
	return NewService(s, "test-secret", c.Now), c, s
}

func validFirst() FirstUser {
	return FirstUser{SetupCode: SetupCode("test-secret"), Name: "Ada", EmailAddress: "ada@example.com", Password: "correct horse battery"}
}

func countUsers(t *testing.T, s *store.Store) int64 {
	t.Helper()
	n, err := db.New(s.ReadDB()).CountUsers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCreateFirstUserThenCloses(t *testing.T) {
	t.Parallel()
	a, _, _ := newService(t)
	ctx := context.Background()
	u, err := a.CreateFirstUser(ctx, validFirst())
	if err != nil {
		t.Fatal(err)
	}
	if u.ID == 0 || u.EmailAddress != "ada@example.com" || u.DisplayName() != "Ada" {
		t.Fatalf("got %+v", u)
	}
	if _, err := a.CreateFirstUser(ctx, validFirst()); !errors.Is(err, ErrFirstRunClosed) {
		t.Fatalf("second call: %v", err)
	}
	if has, err := a.HasUser(ctx); err != nil || !has {
		t.Fatalf("HasUser = %v, %v", has, err)
	}
}

func TestCreateFirstUserNeedsSetupCode(t *testing.T) {
	t.Parallel()
	a, _, s := newService(t)
	ctx := context.Background()
	in := validFirst()
	in.SetupCode = "0000000000000000000"
	_, err := a.CreateFirstUser(ctx, in)
	var ve ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("got %v", err)
	}
	if want := []string{"doesn't match the one in Meridian's log"}; !reflect.DeepEqual(ve.Fields["setup_code"], want) {
		t.Fatalf("got %v", ve.Fields)
	}
	if n := countUsers(t, s); n != 0 {
		t.Fatalf("%d users", n)
	}

	in.SetupCode = "  " + strings.ToUpper(SetupCode("test-secret")) + " "
	if _, err := a.CreateFirstUser(ctx, in); err != nil {
		t.Fatalf("upper case with spaces: %v", err)
	}
}

func TestCreateFirstUserValidates(t *testing.T) {
	t.Parallel()
	a, _, s := newService(t)
	ctx := context.Background()
	cases := []struct {
		name  string
		edit  func(*FirstUser)
		field string
		want  string
	}{
		{"short password", func(in *FirstUser) { in.Password = strings.Repeat("a", 11) }, "password", "is too short (minimum is 12 characters)"},
		{"long password", func(in *FirstUser) { in.Password = strings.Repeat("a", 73) }, "password", "is too long (maximum is 72 characters)"},
		{"blank password", func(in *FirstUser) { in.Password = "" }, "password", "can't be blank"},
		{"bad email", func(in *FirstUser) { in.EmailAddress = "not-an-email" }, "email_address", "is invalid"},
		{"blank email", func(in *FirstUser) { in.EmailAddress = "" }, "email_address", "can't be blank"},
	}
	for _, c := range cases {
		in := validFirst()
		c.edit(&in)
		_, err := a.CreateFirstUser(ctx, in)
		var ve ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("%s: got %v", c.name, err)
		}
		if got := ve.Fields[c.field]; !reflect.DeepEqual(got, []string{c.want}) {
			t.Errorf("%s: %s = %v", c.name, c.field, got)
		}
	}
	if n := countUsers(t, s); n != 0 {
		t.Fatalf("%d users", n)
	}
}

func TestCreateFirstUserStoresTrimmedLowerCaseEmailAndBlankName(t *testing.T) {
	t.Parallel()
	a, _, _ := newService(t)
	in := validFirst()
	in.Name = "   "
	in.EmailAddress = "  Ada@Example.COM "
	u, err := a.CreateFirstUser(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if u.EmailAddress != "ada@example.com" || u.Name != "" || u.DisplayName() != "ada@example.com" {
		t.Fatalf("got %+v", u)
	}
}

func TestCreateFirstUserRace(t *testing.T) {
	t.Parallel()
	a, _, s := newService(t)
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.CreateFirstUser(context.Background(), validFirst())
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	ok := 0
	for err := range results {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrFirstRunClosed):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d calls succeeded", ok)
	}
	if n := countUsers(t, s); n != 1 {
		t.Fatalf("%d users", n)
	}
}

func TestAuthenticateNormalizesEmail(t *testing.T) {
	t.Parallel()
	a, _, _ := newService(t)
	ctx := context.Background()
	if _, err := a.CreateFirstUser(ctx, validFirst()); err != nil {
		t.Fatal(err)
	}
	u, err := a.Authenticate(ctx, "  Ada@Example.COM ", "correct horse battery")
	if err != nil || u.EmailAddress != "ada@example.com" {
		t.Fatalf("got %+v, %v", u, err)
	}
}

func TestAuthenticateFailures(t *testing.T) {
	t.Parallel()
	a, _, _ := newService(t)
	ctx := context.Background()
	if _, err := a.CreateFirstUser(ctx, validFirst()); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, email, password string }{
		{"wrong password", "ada@example.com", "wrong horse battery"},
		{"unknown address", "bob@example.com", "correct horse battery"},
		{"empty fields", "", ""},
		{"empty password", "ada@example.com", ""},
		{"73 bytes", "ada@example.com", strings.Repeat("a", 73)},
	}
	for _, c := range cases {
		if _, err := a.Authenticate(ctx, c.email, c.password); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%s: got %v", c.name, err)
		}
	}
}

func TestAuthenticateReadsRailsDigest(t *testing.T) {
	t.Parallel()
	s := storetest.NewFromRails(t)
	a := NewService(s, "test-secret", newClock().Now)
	u, err := a.Authenticate(context.Background(), "ada@example.com", "correct horse battery")
	if err != nil || u.Name != "Ada" {
		t.Fatalf("got %+v, %v", u, err)
	}
}

func startSession(t *testing.T, a *Service) (Session, User) {
	t.Helper()
	ctx := context.Background()
	u, err := a.CreateFirstUser(ctx, validFirst())
	if err != nil {
		t.Fatal(err)
	}
	sess, err := a.StartSession(ctx, u.ID, "192.0.2.1", "test agent")
	if err != nil {
		t.Fatal(err)
	}
	return sess, u
}

func TestSessionResumes(t *testing.T) {
	t.Parallel()
	a, _, _ := newService(t)
	sess, u := startSession(t, a)
	got, gotUser, err := a.ResumeSession(context.Background(), sess.ID)
	if err != nil || got.ID != sess.ID || gotUser.ID != u.ID {
		t.Fatalf("got %+v %+v, %v", got, gotUser, err)
	}
	if want := sess.CreatedAt.Add(IdleTimeout); !got.ExpiresAt().Equal(want) {
		t.Fatalf("ExpiresAt = %v, want %v", got.ExpiresAt(), want)
	}
}

func TestSessionIdleTimeout(t *testing.T) {
	t.Parallel()
	a, c, _ := newService(t)
	sess, _ := startSession(t, a)
	c.Advance(IdleTimeout + time.Second)
	if _, _, err := a.ResumeSession(context.Background(), sess.ID); !errors.Is(err, ErrNoSession) {
		t.Fatalf("got %v", err)
	}
}

func TestSessionMaxAge(t *testing.T) {
	t.Parallel()
	a, c, _ := newService(t)
	ctx := context.Background()
	sess, _ := startSession(t, a)
	start := c.now
	for c.now.Sub(start)+13*24*time.Hour <= MaxAge {
		c.Advance(13 * 24 * time.Hour)
		if _, _, err := a.ResumeSession(ctx, sess.ID); err != nil {
			t.Fatalf("after %v: %v", c.now.Sub(start), err)
		}
	}
	c.now = start.Add(MaxAge + time.Second)
	if _, _, err := a.ResumeSession(ctx, sess.ID); !errors.Is(err, ErrNoSession) {
		t.Fatalf("got %v", err)
	}
}

func TestSessionTouchesAtMostHourly(t *testing.T) {
	t.Parallel()
	a, c, s := newService(t)
	ctx := context.Background()
	sess, _ := startSession(t, a)
	created := c.now

	c.Advance(59 * time.Minute)
	got, _, err := a.ResumeSession(ctx, sess.ID)
	if err != nil || !got.UpdatedAt.Equal(created) {
		t.Fatalf("at 59 minutes: %+v, %v", got, err)
	}
	row, err := db.New(s.ReadDB()).GetSession(ctx, sess.ID)
	if err != nil || !row.UpdatedAt.Time.Equal(created) {
		t.Fatalf("stored after 59 minutes: %+v, %v", row, err)
	}

	c.Advance(2 * time.Minute)
	got, _, err = a.ResumeSession(ctx, sess.ID)
	if err != nil || !got.UpdatedAt.Equal(c.now) {
		t.Fatalf("at 61 minutes: %+v, %v", got, err)
	}
	row, err = db.New(s.ReadDB()).GetSession(ctx, sess.ID)
	if err != nil || !row.UpdatedAt.Time.Equal(c.now) {
		t.Fatalf("stored after 61 minutes: %+v, %v", row, err)
	}
}

func TestSessionTimesAreRailsText(t *testing.T) {
	t.Parallel()
	a, _, s := newService(t)
	startSession(t, a)
	var typ string
	var n int
	err := s.ReadDB().QueryRow("SELECT typeof(created_at), length(created_at) FROM sessions").Scan(&typ, &n)
	if err != nil || typ != "text" || n != 26 {
		t.Fatalf("got %q %d, %v", typ, n, err)
	}
}

func TestEndSession(t *testing.T) {
	t.Parallel()
	a, _, _ := newService(t)
	ctx := context.Background()
	sess, _ := startSession(t, a)
	if err := a.EndSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.ResumeSession(ctx, sess.ID); !errors.Is(err, ErrNoSession) {
		t.Fatalf("got %v", err)
	}
	if err := a.EndSession(ctx, sess.ID); err != nil {
		t.Fatalf("ending twice: %v", err)
	}
}

func TestResumeSessionUnknownID(t *testing.T) {
	t.Parallel()
	a, _, _ := newService(t)
	if _, _, err := a.ResumeSession(context.Background(), 999); !errors.Is(err, ErrNoSession) {
		t.Fatalf("got %v", err)
	}
}

func TestDisplayName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, want string }{
		{"Ada", "Ada"},
		{"", "ada@example.com"},
		{" \t\n", "ada@example.com"},
	} {
		u := User{Name: tc.name, EmailAddress: "ada@example.com"}
		if got := u.DisplayName(); got != tc.want {
			t.Errorf("DisplayName for name %q = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestDeleteExpiredSessions(t *testing.T) {
	t.Parallel()
	a, c, s := newService(t)
	ctx := context.Background()
	u, err := a.CreateFirstUser(ctx, validFirst())
	if err != nil {
		t.Fatal(err)
	}
	day := 24 * time.Hour
	for _, row := range []struct{ created, used time.Time }{
		{c.now.Add(-20 * day), c.now.Add(-15 * day)}, // unused for 15 days
		{c.now.Add(-91 * day), c.now.Add(-day)},      // made 91 days ago, used yesterday
		{c.now, c.now},                               // made today
		{c.now.Add(-89 * day), c.now.Add(-13 * day)}, // near both limits, inside
	} {
		err := s.WriteTx(ctx, func(tx *sql.Tx) error {
			_, err := db.New(tx).CreateSession(ctx, db.CreateSessionParams{
				UserID: u.ID, CreatedAt: store.Time{Time: row.created}, UpdatedAt: store.Time{Time: row.used},
			})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	n, err := a.DeleteExpiredSessions(ctx)
	if err != nil || n != 2 {
		t.Fatalf("DeleteExpiredSessions = %d, %v; want 2", n, err)
	}
	var left int
	if err := s.ReadDB().QueryRowContext(ctx, "SELECT count(*) FROM sessions").Scan(&left); err != nil || left != 2 {
		t.Fatalf("%d sessions left, %v; want 2", left, err)
	}
}

func sessionCount(t *testing.T, s *store.Store, userID int64) int {
	t.Helper()
	var n int
	if err := s.ReadDB().QueryRow(`SELECT count(*) FROM sessions WHERE user_id = ?`, userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func digestOf(t *testing.T, s *store.Store, userID int64) string {
	t.Helper()
	var d string
	if err := s.ReadDB().QueryRow(`SELECT password_digest FROM users WHERE id = ?`, userID).Scan(&d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestUpdateUserKeepsOnlyTheCurrentSession(t *testing.T) {
	t.Parallel()
	a, _, s := newService(t)
	ctx := context.Background()
	_, u := startSession(t, a)
	second, err := a.StartSession(ctx, u.ID, "192.0.2.2", "other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.StartSession(ctx, u.ID, "192.0.2.3", "third"); err != nil {
		t.Fatal(err)
	}
	before := digestOf(t, s, u.ID)

	got, err := a.UpdateUser(ctx, u.ID, second.ID, UserUpdate{Name: " Ada King ", EmailAddress: " Ada@Example.com ", Password: ""})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Ada King" || got.EmailAddress != "ada@example.com" {
		t.Fatalf("got %+v", got)
	}
	if n := sessionCount(t, s, u.ID); n != 3 {
		t.Fatalf("an empty password left %d sessions, want 3", n)
	}
	if digestOf(t, s, u.ID) != before {
		t.Fatal("an empty password changed the digest")
	}

	// Rails' blank? is true of whitespace too.
	if _, err := a.UpdateUser(ctx, u.ID, second.ID, UserUpdate{Name: "Ada King", EmailAddress: "ada@example.com", Password: " \t\n　"}); err != nil {
		t.Fatalf("a password of only whitespace: %v", err)
	}
	if n := sessionCount(t, s, u.ID); n != 3 || digestOf(t, s, u.ID) != before {
		t.Fatalf("a password of only whitespace left %d sessions, changed the digest %v; want it kept", n, digestOf(t, s, u.ID) != before)
	}

	if _, err := a.UpdateUser(ctx, u.ID, second.ID, UserUpdate{Name: "Ada King", EmailAddress: "ada@example.com", Password: "a brand new password"}); err != nil {
		t.Fatal(err)
	}
	if n := sessionCount(t, s, u.ID); n != 1 {
		t.Fatalf("a new password left %d sessions, want 1", n)
	}
	if _, _, err := a.ResumeSession(ctx, second.ID); err != nil {
		t.Fatalf("the kept session: %v", err)
	}
	if digestOf(t, s, u.ID) == before {
		t.Fatal("the digest did not change")
	}
	if _, err := a.Authenticate(ctx, "ada@example.com", "a brand new password"); err != nil {
		t.Fatalf("new password: %v", err)
	}
	if _, err := a.Authenticate(ctx, "ada@example.com", "correct horse battery"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password: %v", err)
	}
}

func TestUpdateUserValidates(t *testing.T) {
	t.Parallel()
	a, _, s := newService(t)
	ctx := context.Background()
	sess, u := startSession(t, a)
	before := digestOf(t, s, u.ID)
	cases := []struct {
		name  string
		in    UserUpdate
		field string
		want  string
	}{
		{"blank email", UserUpdate{EmailAddress: ""}, "email_address", "can't be blank"},
		{"bad email", UserUpdate{EmailAddress: "nope"}, "email_address", "is invalid"},
		{"short password", UserUpdate{EmailAddress: "ada@example.com", Password: strings.Repeat("a", 11)}, "password", "is too short (minimum is 12 characters)"},
		{"long password", UserUpdate{EmailAddress: "ada@example.com", Password: strings.Repeat("a", 73)}, "password", "is too long (maximum is 72 characters)"},
	}
	for _, c := range cases {
		c.in.Name = "Changed"
		_, err := a.UpdateUser(ctx, u.ID, sess.ID, c.in)
		var ve ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("%s: got %v", c.name, err)
		}
		if got := ve.Fields[c.field]; !reflect.DeepEqual(got, []string{c.want}) {
			t.Errorf("%s: %s = %v", c.name, c.field, got)
		}
	}
	if _, _, err := a.ResumeSession(ctx, sess.ID); err != nil {
		t.Fatalf("session: %v", err)
	}
	if digestOf(t, s, u.ID) != before {
		t.Fatal("the digest changed")
	}
	if _, err := a.Authenticate(ctx, "ada@example.com", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateUserRefusesAnAddressAnotherUserHas(t *testing.T) {
	t.Parallel()
	a, c, s := newService(t)
	ctx := context.Background()
	sess, u := startSession(t, a)
	now := store.Time{Time: c.Now()}
	err := s.WriteTx(ctx, func(tx *sql.Tx) error {
		_, err := db.New(tx).CreateUser(ctx, db.CreateUserParams{
			EmailAddress: "grace@example.com", PasswordDigest: "x", CreatedAt: now, UpdatedAt: now,
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.UpdateUser(ctx, u.ID, sess.ID, UserUpdate{EmailAddress: "grace@example.com"})
	var ve ValidationError
	if !errors.As(err, &ve) || !reflect.DeepEqual(ve.Fields["email_address"], []string{"has already been taken"}) {
		t.Fatalf("got %v", err)
	}
}

func TestCreateFirstUserStillRefusesABlankPassword(t *testing.T) {
	t.Parallel()
	a, _, _ := newService(t)
	in := validFirst()
	in.Password = ""
	_, err := a.CreateFirstUser(context.Background(), in)
	var ve ValidationError
	if !errors.As(err, &ve) || !reflect.DeepEqual(ve.Fields["password"], []string{"can't be blank"}) {
		t.Fatalf("got %v", err)
	}
}
