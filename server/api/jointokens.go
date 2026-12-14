package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/join"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

func (s *AppState) jointokensRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "POST /api/join-tokens", Handler: s.handleJoinTokenCreate},
		{Pattern: "DELETE /api/servers/{id}", Handler: s.handleServerDelete},
	}
}

// handleJoinTokenCreate is a one-time token and the line that joins a server with it.
func (s *AppState) handleJoinTokenCreate(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	body, err := httpapi.ReadJSON[model.JoinTokenInput](r)
	if err != nil {
		return err
	}
	// The control server runs Meridian itself, so it is never added from the pages.
	asked := make([]servers.Role, 0, len(body.Roles))
	for _, role := range body.Roles {
		switch role {
		case model.JoinRoleBuilder:
			asked = append(asked, servers.RoleBuilder)
		case model.JoinRoleNode:
			asked = append(asked, servers.RoleNode)
		}
	}
	roles, err := join.DistinctRoles(asked)
	if err != nil {
		return form.Invalid("roles", err.Error())
	}
	ctx := r.Context()
	now := store.Now()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	token, err := join.CreateToken(ctx, tx, roles, now)
	if err != nil {
		return httpapi.ErrInternal(err)
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "join_token.create", audit.Target{},
		map[string]any{"roles": roles})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return httpapi.WriteJSON(w, http.StatusCreated, model.JoinTokenCreated{
		Command:   joinLine(s.Config, token),
		ExpiresAt: now.Add(join.TokenTTL),
	})
}

// releaseVersion is false in development, where installs take the latest release's
// `install.sh`.
func releaseVersion() (string, bool) {
	version := proto.Version()
	return version, version != "dev"
}

// joinLine: the token goes in the environment, which only root can read, not in
// `sh`'s world-readable arguments. The roles go with the token: Meridian gives them to the server
// as it joins.
func joinLine(cfg *config.Config, token string) string {
	release, released := releaseVersion()
	url := siteURL(cfg)
	script := "https://github.com/bigint/meridian/releases/latest/download/install.sh"
	if released {
		script = "https://github.com/bigint/meridian/releases/download/" + release + "/install.sh"
	}
	line := "curl -fsSL " + script + " | MERIDIAN_JOIN_TOKEN=" + token + " sh -s -- join " + url
	if released {
		line += " --version " + release
	}
	return line
}

// handleServerDelete removes a server; its tokens stop working and it gives up its node index.
func (s *AppState) handleServerDelete(w http.ResponseWriter, r *http.Request) error {
	me, err := admin(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	now := store.Now()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	var name *string
	var found string
	err = tx.QueryRow(ctx, "SELECT name FROM servers WHERE id = $1", id).Scan(&found)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	default:
		name = &found
	}
	revoked, err := join.Delete(ctx, tx, id, now)
	if errors.Is(err, join.ErrNotFound) {
		return httpapi.ErrNotFound("server")
	}
	if err != nil {
		return httpapi.ErrInternal(err)
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "server.delete",
		audit.NewTarget("server", id), map[string]any{"name": name})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	// Agent lines on the revoked tokens hang up now, not at their next recheck.
	for _, token := range revoked {
		s.Live.DisconnectToken(token)
	}
	s.Live.Changed(s.World.ServerTopics(id))
	w.WriteHeader(http.StatusNoContent)
	return nil
}
