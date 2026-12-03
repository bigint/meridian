package api

import (
	"context"
	"errors"
	"strings"

	"github.com/bigint/meridian/server/internal/join"
)

// CreateJoinToken makes a one-time join token and the line that installs and
// joins a server with it, as a builder, a node or both. The line names this
// release's install.sh, and pins Meridian's certificate when MERIDIAN_PIN is
// set.
func (s *server) CreateJoinToken(ctx context.Context, req CreateJoinTokenRequestObject) (CreateJoinTokenResponseObject, error) {
	var roles []string
	if req.Body != nil {
		for _, r := range req.Body.Roles {
			roles = append(roles, string(r))
		}
	}
	if err := join.ValidAddedRoles(roles); err != nil {
		return CreateJoinToken422JSONResponse{Errors: map[string][]string{"roles": {err.Error()}}}, nil
	}
	now := s.clock()
	token, err := join.CreateToken(ctx, s.Store, roles, now)
	if err != nil {
		return nil, err
	}
	return CreateJoinToken201JSONResponse{Command: s.joinLine(roles, token), ExpiresAt: now.Add(join.TokenTTL).UTC()}, nil
}

// joinLine is the copy-paste command that joins a server.
func (s *server) joinLine(roles []string, token string) string {
	tag := s.Config.Version
	if tag == "" || tag == "dev" {
		tag = "main"
	}
	meridianURL := ""
	if s.Config.URL != nil {
		meridianURL = strings.TrimSuffix(s.Config.URL.String(), "/")
	}
	line := "curl -fsSL https://raw.githubusercontent.com/bigint/meridian/" + tag + "/install.sh | sh -s --" +
		" --role " + strings.Join(roles, ",") + " --join " + meridianURL + " --token " + token
	if tag != "main" {
		line += " --version " + tag
	}
	if s.Config.Pin != "" {
		line += " --pin " + s.Config.Pin
	}
	return line
}

// DeleteServer takes a server out of Meridian: its tokens stop working and
// it leaves the mesh. Its history stays.
func (s *server) DeleteServer(ctx context.Context, req DeleteServerRequestObject) (DeleteServerResponseObject, error) {
	err := join.Delete(ctx, s.Store, req.Id, s.clock())
	switch {
	case errors.Is(err, join.ErrNotFound):
		return DeleteServer404JSONResponse{Error: "No such server."}, nil
	case err != nil:
		return nil, err
	}
	s.changed()
	return DeleteServer204Response{}, nil
}
