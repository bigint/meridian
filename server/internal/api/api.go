// Package api is Meridian's HTTP surface: the JSON API under /api, the health
// check at /up, and the hand-off of everything else to the web server.
package api

import (
	"context"
	"errors"
	"github.com/bigint/meridian/server/internal/live"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/clickhouse"
	"github.com/bigint/meridian/server/internal/cloudflare"
	"github.com/bigint/meridian/server/internal/config"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/vault"
)

const (
	// SessionCookie is the name of the cookie that carries the signed session id.
	SessionCookie = "meridian_session"

	signInRetryAfter = 3 * time.Minute
)

// Deps is everything the handlers need.
type Deps struct {
	Config  config.Config
	Store   *store.Store
	Auth    *auth.Service
	Signer  auth.Signer
	SignIns *auth.Limiter // 10 per 3 minutes, keyed by client IP

	// DeployLimit is deploys and rollbacks, 10 a minute, keyed by client IP.
	DeployLimit *auth.Limiter
	Live        *live.Hub
	Web         http.Handler // everything that isn't /api or /up
	WebReady    func() bool
	Log         *slog.Logger

	// History is ClickHouse, where telemetry is kept. It is never nil: its
	// calls return clickhouse.ErrNotConnected while no connection is set and
	// ErrUnavailable while the connection isn't ready.
	History *clickhouse.Client

	// Vault seals services' variables and Meridian's own secrets, such as
	// the GitHub token; nil when MERIDIAN_SECRETS_KEY is unset, and then
	// no service with variables deploys and no GitHub token can be kept.
	Vault *vault.Vault

	Git    githost.Host // the services' source: branch heads, commits, repositories and branches
	GitHub githost.Config
	// UseGitHub points Git at the credentials Meridian has now: its App,
	// the environment's App, a token kept in settings, or the environment's
	// token, in that order. It runs after the token in settings changes.
	UseGitHub func(context.Context) error

	// Tunnels keeps Cloudflare in step with the services; nil without it.
	Tunnels *cloudflare.Reconciler
	Now     func() time.Time // the clock; time.Now when nil

	// Snapshots is POST /agent/snapshots, the endpoint agents report to. It
	// authenticates with an agent token, never a session, and lives outside
	// /api, so the browser API's authentication doesn't apply to it.
	Snapshots http.Handler

	// Telemetry is POST /agent/telemetry, where agents send batches of
	// metrics, logs and requests for history. It authenticates like Snapshots.
	Telemetry http.Handler

	// Desired is GET /agent/desired and Reports is POST /agent/reports, what
	// Kaji nodes read and report to. Like Snapshots they authenticate with
	// an agent token, never a session.
	Desired, Reports http.Handler

	// Join is POST /agent/join, where a new server trades its one-time join
	// token for an agent token and its place on the mesh.
	Join http.Handler

	// Builds is /agent/builds/..., where a builder claims build jobs, reads
	// their source and sends their logs, with its agent token.
	Builds http.Handler
}

// NewHandler returns the whole HTTP surface. Middleware runs in this order:
// logging, nosniff, host check, HTTPS, origin, the request,
// authentication, then the routes.
func NewHandler(d Deps) http.Handler {
	if d.Log == nil {
		d.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	s := &server{Deps: d}

	unreadable := func(w http.ResponseWriter, r *http.Request, err error) {
		writeError(w, http.StatusBadRequest, "That request couldn't be read.")
	}
	strict := NewStrictHandlerWithOptions(s, nil, StrictHTTPServerOptions{
		RequestErrorHandlerFunc: unreadable,
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			d.Log.Error("request failed", "request_id", r.Header.Get(requestIDHeader), "method", r.Method, "path", r.URL.Path, "error", err)
			writeError(w, http.StatusInternalServerError, "Something went wrong.")
		},
	})

	mux := http.NewServeMux()
	HandlerWithOptions(strict, StdHTTPServerOptions{BaseRouter: mux, ErrorHandlerFunc: unreadable})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "Not found.")
	})
	if d.Snapshots != nil {
		mux.Handle("POST /agent/snapshots", d.Snapshots)
	}
	if d.Telemetry != nil {
		mux.Handle("POST /agent/telemetry", d.Telemetry)
	}
	if d.Desired != nil {
		mux.Handle("GET /agent/desired", d.Desired)
	}
	if d.Reports != nil {
		mux.Handle("POST /agent/reports", d.Reports)
	}
	if d.Join != nil {
		mux.Handle("POST /agent/join", d.Join)
	}
	if d.Builds != nil {
		mux.Handle("/agent/builds/", d.Builds)
	}
	if d.Live != nil {
		mux.HandleFunc("GET /agent/live", d.Live.ServeAgent)
		mux.HandleFunc("GET /live", d.serveLive)
	}
	if d.Web != nil {
		mux.Handle("/", d.Web)
	}

	return chain(mux, d.logRequests, noSniff, d.checkHost, d.requireHTTPS, d.requireOrigin, d.withRequest, d.authenticate)
}

type requestKey struct{}

// withRequest makes the request available to the typed handlers, which get
// only a context, and caps the size of what the API reads. Requests for the
// web server pass uncapped: Next.js sets its own limits.
func (d Deps) withRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestKey{}, r)))
	})
}

func requestFrom(ctx context.Context) *http.Request {
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	if r == nil {
		panic("api: handler called without a request in its context")
	}
	return r
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	io.WriteString(w, `{"error":`+strconv.Quote(msg)+`}`)
}

type server struct{ Deps }

var _ StrictServerInterface = (*server)(nil)

func (s *server) GetUp(ctx context.Context, _ GetUpRequestObject) (GetUpResponseObject, error) {
	if s.Store.Ping(ctx) != nil || (s.WebReady != nil && !s.WebReady()) {
		return GetUp503TextResponse("starting"), nil
	}
	return GetUp200TextResponse("ok"), nil
}

func (s *server) GetSession(ctx context.Context, _ GetSessionRequestObject) (GetSessionResponseObject, error) {
	user, ok := UserFrom(ctx)
	if !ok {
		return GetSession401Response{}, nil
	}
	return GetSession200JSONResponse{User: userJSON(user), Version: s.Config.Version}, nil
}

func userJSON(u auth.User) User {
	return User{Id: u.ID, Name: u.Name, EmailAddress: u.EmailAddress, DisplayName: u.DisplayName()}
}

// sessionCookie is the cookie that signs this session in. The server alone
// decides whether a session is still good, so it is never renewed.
func (s *server) sessionCookie(sess auth.Session) string {
	return (&http.Cookie{
		Name:     SessionCookie,
		Value:    s.Signer.Sign(sess.ID),
		Path:     "/",
		Expires:  sess.CreatedAt.Add(auth.MaxAge).UTC(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.Config.HTTPS,
	}).String()
}

func (s *server) clearedCookie() string {
	return (&http.Cookie{
		Name:     SessionCookie,
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.Config.HTTPS,
	}).String()
}

func (s *server) SignIn(ctx context.Context, req SignInRequestObject) (SignInResponseObject, error) {
	r := requestFrom(ctx)
	if !s.SignIns.Allow(clientIP(r)) {
		return SignIn429JSONResponse{
			Body:    Error{Error: "Try again later."},
			Headers: SignIn429ResponseHeaders{RetryAfter: strconv.Itoa(int(signInRetryAfter.Seconds()))},
		}, nil
	}
	var in SignInRequest
	if req.Body != nil {
		in = *req.Body
	}
	user, err := s.Auth.Authenticate(ctx, deref(in.EmailAddress), deref(in.Password))
	if errors.Is(err, auth.ErrInvalidCredentials) {
		return SignIn401JSONResponse{Error: "Try another email address or password."}, nil
	}
	if err != nil {
		return nil, err
	}
	sess, err := s.Auth.StartSession(ctx, user.ID, signInClient(requestFrom(ctx)))
	if err != nil {
		return nil, err
	}
	return SignIn204Response{Headers: SignIn204ResponseHeaders{SetCookie: s.sessionCookie(sess)}}, nil
}

func (s *server) SignOut(ctx context.Context, _ SignOutRequestObject) (SignOutResponseObject, error) {
	if sess, ok := SessionFrom(ctx); ok {
		if err := s.Auth.EndSession(ctx, sess.ID); err != nil {
			return nil, err
		}
		// Its open streams close too, not at their next reconnect.
		if s.Live != nil {
			s.Live.EndSession(sess.ID)
		}
	}
	return SignOut204Response{Headers: SignOut204ResponseHeaders{SetCookie: s.clearedCookie()}}, nil
}

func (s *server) GetFirstRun(ctx context.Context, _ GetFirstRunRequestObject) (GetFirstRunResponseObject, error) {
	has, err := s.Auth.HasUser(ctx)
	if err != nil {
		return nil, err
	}
	return GetFirstRun200JSONResponse{Open: !has, Version: s.Config.Version}, nil
}

func (s *server) CreateFirstUser(ctx context.Context, req CreateFirstUserRequestObject) (CreateFirstUserResponseObject, error) {
	var in FirstRunRequest
	if req.Body != nil {
		in = *req.Body
	}
	user, err := s.Auth.CreateFirstUser(ctx, auth.FirstUser{
		SetupCode:    deref(in.SetupCode),
		Name:         deref(in.Name),
		EmailAddress: deref(in.EmailAddress),
		Password:     deref(in.Password),
	})
	var invalid auth.ValidationError
	switch {
	case errors.As(err, &invalid):
		return CreateFirstUser422JSONResponse{Errors: invalid.Fields}, nil
	case errors.Is(err, auth.ErrFirstRunClosed):
		return CreateFirstUser409Response{}, nil
	case err != nil:
		return nil, err
	}
	sess, err := s.Auth.StartSession(ctx, user.ID, signInClient(requestFrom(ctx)))
	if err != nil {
		return nil, err
	}
	return CreateFirstUser201Response{Headers: CreateFirstUser201ResponseHeaders{SetCookie: s.sessionCookie(sess)}}, nil
}

// signInClient is where a sign-in came from, for the sessions list.
func signInClient(r *http.Request) auth.Client {
	return auth.Client{UserAgent: r.UserAgent(), IP: clientIP(r)}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
