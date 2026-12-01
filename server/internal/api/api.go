// Package api is Meridian's HTTP surface: the JSON API under /api, the health
// check at /up, and the hand-off of everything else to the web server.
package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/config"
	"github.com/bigint/meridian/server/internal/store"
)

const (
	// SessionCookie is the name of the cookie that carries the signed session id.
	SessionCookie = "session_id"
	// InternalHeader carries the internal token on calls from the web server.
	InternalHeader = "X-Meridian-Internal"

	signInRetryAfter = 3 * time.Minute
)

// Deps is everything the handlers need.
type Deps struct {
	Config   config.Config
	Store    *store.Store
	Auth     *auth.Service
	Signer   auth.Signer
	SignIns  *auth.Limiter // 10 per 3 minutes, keyed by client IP
	Web      http.Handler  // everything that isn't /api or /up
	WebReady func() bool
	Log      *slog.Logger
}

// NewHandler returns the whole HTTP surface. Middleware runs in this order:
// logging, nosniff, host check, HTTPS, origin or internal token, then the
// routes.
func NewHandler(d Deps) http.Handler {
	if d.Log == nil {
		d.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	s := &server{Deps: d}

	strict := NewStrictHandlerWithOptions(s, nil, StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			writeError(w, http.StatusBadRequest, "That request couldn't be read.")
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			d.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
			writeError(w, http.StatusInternalServerError, "Something went wrong.")
		},
	})

	mux := http.NewServeMux()
	HandlerFromMux(strict, mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "Not found.")
	})
	if d.Web != nil {
		mux.Handle("/", d.Web)
	}

	return chain(mux, d.logRequests, noSniff, d.checkHost, d.requireHTTPS, d.requireOrigin, d.withRequest)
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

// sessionFor returns the user the request's cookie signs in, or false.
func (s *server) sessionFor(ctx context.Context, r *http.Request) (auth.User, bool, error) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return auth.User{}, false, nil
	}
	id, ok := s.Signer.Verify(c.Value)
	if !ok {
		return auth.User{}, false, nil
	}
	_, user, err := s.Auth.ResumeSession(ctx, id)
	if errors.Is(err, auth.ErrNoSession) {
		return auth.User{}, false, nil
	}
	return user, err == nil, err
}

func (s *server) GetSession(ctx context.Context, _ GetSessionRequestObject) (GetSessionResponseObject, error) {
	user, ok, err := s.sessionFor(ctx, requestFrom(ctx))
	if err != nil {
		return nil, err
	}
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
	sess, err := s.Auth.StartSession(ctx, user.ID, clientIP(r), r.UserAgent())
	if err != nil {
		return nil, err
	}
	return SignIn204Response{Headers: SignIn204ResponseHeaders{SetCookie: s.sessionCookie(sess)}}, nil
}

func (s *server) SignOut(ctx context.Context, _ SignOutRequestObject) (SignOutResponseObject, error) {
	if c, err := requestFrom(ctx).Cookie(SessionCookie); err == nil {
		if id, ok := s.Signer.Verify(c.Value); ok {
			if err := s.Auth.EndSession(ctx, id); err != nil {
				return nil, err
			}
		}
	}
	return SignOut204Response{Headers: SignOut204ResponseHeaders{SetCookie: s.clearedCookie()}}, nil
}

func (s *server) GetFirstRun(ctx context.Context, _ GetFirstRunRequestObject) (GetFirstRunResponseObject, error) {
	has, err := s.Auth.HasUser(ctx)
	if err != nil {
		return nil, err
	}
	return GetFirstRun200JSONResponse{Open: !has}, nil
}

func (s *server) CreateFirstUser(ctx context.Context, req CreateFirstUserRequestObject) (CreateFirstUserResponseObject, error) {
	r := requestFrom(ctx)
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
	sess, err := s.Auth.StartSession(ctx, user.ID, clientIP(r), r.UserAgent())
	if err != nil {
		return nil, err
	}
	return CreateFirstUser201Response{Headers: CreateFirstUser201ResponseHeaders{SetCookie: s.sessionCookie(sess)}}, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
