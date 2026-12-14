package api

import (
	"context"
	"net/http"

	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/httpapi"
)

var errNotAllowed = httpapi.ErrMessage(http.StatusForbidden, auth.NotAllowed)

// caller is the user of the request and their session, put in the request's context by the auth
// gate.
type caller struct {
	User    auth.User
	Session auth.Session
}

type callerKey struct{}

// withCaller is the request carrying who signed in.
func withCaller(r *http.Request, c *caller) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), callerKey{}, c))
}

// callerOf is who signed in, or nil.
func callerOf(r *http.Request) *caller {
	c, _ := r.Context().Value(callerKey{}).(*caller)
	return c
}

// signedIn is who signed in, or httpapi.ErrNotSignedIn.
func signedIn(r *http.Request) (*caller, error) {
	return atLeast(r, auth.RoleViewer)
}

// admin is a signed-in user who is an Admin or Owner.
func admin(r *http.Request) (*caller, error) {
	return atLeast(r, auth.RoleAdmin)
}

func atLeast(r *http.Request, role auth.Role) (*caller, error) {
	c := callerOf(r)
	if c == nil {
		return nil, httpapi.ErrNotSignedIn
	}
	if c.User.Role < role {
		return nil, errNotAllowed
	}
	return c, nil
}
