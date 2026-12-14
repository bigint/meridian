package join

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/agents"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

const TokenTTL = time.Hour

// maxNodes is the `/22`s of 10.0.0.0/8 past the first.
const maxNodes int64 = 16383

const tokenPrefix = "meridian_join_"

const removedBuilder = "The builder was removed."

// The join errors callers match with errors.Is. Those that carry a message (ErrInvalid,
// ErrAlone) come wrapped in a refusal whose text is "join: <message>".
var (
	errGone      = errors.New("join: this join line has been used or has expired; make a new one")
	ErrInvalid   = errors.New("join: invalid")
	ErrTaken     = errors.New("join: a server with this machine-id, or this server key, already joined as another machine; remove it first")
	errReporting = errors.New("join: the server with this machine-id is still reporting; stop its agent for ten minutes, or remove it first")
	ErrFull      = errors.New("join: Meridian has no room for another server of this kind")
	ErrNotFound  = errors.New("join: no such server")
	ErrAlone     = errors.New("join: alone")
)

// refusal is ErrInvalid or ErrAlone with what is wrong.
type refusal struct {
	kind    error
	message string
}

func (e *refusal) Error() string {
	return "join: " + e.message
}

func (e *refusal) Unwrap() error {
	return e.kind
}

func invalid(message string) error {
	return &refusal{kind: ErrInvalid, message: message}
}

func alone(message string) error {
	return &refusal{kind: ErrAlone, message: message}
}

// Subnet: node 1 gets `10.0.4.0/22`, node 64 `10.1.0.0/22`.
func Subnet(k int64) string {
	return fmt.Sprintf("10.%d.%d.0/22", k>>6, (k&63)<<2)
}

// ValidRoles parses the words as roles: at least one, and none twice; it stops at the first
// error.
func ValidRoles(words []string) ([]servers.Role, error) {
	var distinct []servers.Role
	for _, word := range words {
		role, ok := servers.ParseRole(word)
		if !ok {
			return nil, fmt.Errorf("%q isn't a role: use control, builder or node", word)
		}
		if slices.Contains(distinct, role) {
			return nil, fmt.Errorf("%s is listed twice", role.String())
		}
		distinct = append(distinct, role)
	}
	if len(distinct) == 0 {
		return nil, errors.New("pick at least one role")
	}
	return distinct, nil
}

// DistinctRoles: at least one role, and none twice.
func DistinctRoles(roles []servers.Role) ([]servers.Role, error) {
	var distinct []servers.Role
	for _, role := range roles {
		if slices.Contains(distinct, role) {
			return nil, fmt.Errorf("%s is listed twice", role.String())
		}
		distinct = append(distinct, role)
	}
	if len(distinct) == 0 {
		return nil, errors.New("pick at least one role")
	}
	return distinct, nil
}

func CreateToken(ctx context.Context, db store.DB, roles []servers.Role, now time.Time) (string, error) {
	// Each new token clears expired ones, so the table holds at most an hour's worth.
	if _, err := db.Exec(ctx, "DELETE FROM join_tokens WHERE expires_at <= $1", now); err != nil {
		return "", fmt.Errorf("join: %w", err)
	}
	token := agents.Generate(tokenPrefix)
	digest := agents.Digest(token)
	if roles == nil {
		roles = []servers.Role{}
	}
	expires := now.Add(TokenTTL)
	_, err := db.Exec(ctx,
		"INSERT INTO join_tokens (digest, roles, expires_at, created_at) VALUES ($1, $2, $3, $4)",
		digest, roles, expires, now)
	if err != nil {
		return "", fmt.Errorf("join: %w", err)
	}
	return token, nil
}

// Delete removes a server. The caller hangs up the returned tokens' open lines once it commits.
func Delete(ctx context.Context, db store.DB, id uuid.UUID, now time.Time) ([]uuid.UUID, error) {
	removed, err := db.Exec(ctx,
		`UPDATE servers SET deleted_at = $1, node_index = NULL, private_address = NULL,
           private_name = NULL,
           former_node_index = node_index, updated_at = $1
         WHERE id = $2 AND deleted_at IS NULL`,
		now, id)
	if err != nil {
		return nil, fmt.Errorf("join: %w", err)
	}
	if removed.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	if _, err := db.Exec(ctx, "DELETE FROM service_nodes WHERE server_id = $1", id); err != nil {
		return nil, fmt.Errorf("join: %w", err)
	}
	lastLine := removedBuilder + "\n"
	failed, err := deploy.IDs(db.Query(ctx,
		`UPDATE deployments SET status = 'failed', error = $1, finished_at = $2
         WHERE status = 'building' AND builder_id = $3
         RETURNING id`,
		removedBuilder, now, id))
	if err != nil {
		return nil, fmt.Errorf("join: %w", err)
	}
	if err := deploy.Append(ctx, db, failed, lastLine); err != nil {
		return nil, fmt.Errorf("join: %w", err)
	}
	revoked, err := deploy.IDs(db.Query(ctx,
		`UPDATE agent_tokens SET revoked_at = $1, updated_at = $2
         WHERE server_id = $3 AND revoked_at IS NULL
         RETURNING id`,
		now, now, id))
	if err != nil {
		return nil, fmt.Errorf("join: %w", err)
	}
	return revoked, nil
}

// Handler lets a new server join with a join token.
type Handler struct {
	Store *store.Store
	Live  *hub.Hub
}

// Routes is where a new server joins.
func (s *Handler) Routes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "POST /agent/join", Handler: s.handleJoin},
	}
}
