package history

import (
	"context"
	"strconv"
	"strings"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// Labeler names services, servers and replicas as they are now, reading the
// names once. Use one per request; it is not safe for concurrent use.
type Labeler struct {
	st                *store.Store
	services, servers map[int64]string
}

// NewLabeler returns a Labeler that reads names from st when first asked.
func NewLabeler(st *store.Store) *Labeler { return &Labeler{st: st} }

func (n *Labeler) load(ctx context.Context) error {
	if n.services != nil {
		return nil
	}
	q := db.New(n.st.ReadDB())
	svcs, err := q.ListServiceNames(ctx)
	if err != nil {
		return err
	}
	srvs, err := q.ListServerNames(ctx)
	if err != nil {
		return err
	}
	n.services, n.servers = map[int64]string{}, map[int64]string{}
	for _, s := range svcs {
		n.services[s.ID] = s.Name
	}
	for _, s := range srvs {
		n.servers[s.ID] = s.Name
	}
	return nil
}

// Service is a service's name, or "deleted service <id>" when it is gone.
func (n *Labeler) Service(ctx context.Context, id int64) (string, error) {
	if err := n.load(ctx); err != nil {
		return "", err
	}
	if name, ok := n.services[id]; ok {
		return name, nil
	}
	return "deleted service " + strconv.FormatInt(id, 10), nil
}

// Server is a server's name, deleted ones included, or "server <id>" when
// it is unknown.
func (n *Labeler) Server(ctx context.Context, id int64) (string, error) {
	if err := n.load(ctx); err != nil {
		return "", err
	}
	if name, ok := n.servers[id]; ok {
		return name, nil
	}
	return "server " + strconv.FormatInt(id, 10), nil
}

// Replica is a container as "<server> · <first 12 characters of its id>".
func (n *Labeler) Replica(ctx context.Context, serverID int64, replica string) (string, error) {
	name, err := n.Server(ctx, serverID)
	if len(replica) > 12 {
		replica = replica[:12]
	}
	return name + " · " + replica, err
}

// Label is how a series group of by reads: a service's or server's name, a
// replica (group "<server id>/<replica>") as Replica says, "Other" for the
// groups past the top 10, an empty country as "Unknown", an empty path as
// "/", and the others as they are.
func (n *Labeler) Label(ctx context.Context, by, group string) (string, error) {
	if group == other {
		return "Other", nil
	}
	switch by {
	case "service":
		id, _ := strconv.ParseInt(group, 10, 64)
		return n.Service(ctx, id)
	case "server":
		id, _ := strconv.ParseInt(group, 10, 64)
		return n.Server(ctx, id)
	case "replica":
		srv, replica, _ := strings.Cut(group, "/")
		id, _ := strconv.ParseInt(srv, 10, 64)
		return n.Replica(ctx, id, replica)
	case "country":
		if group == "" {
			return "Unknown", nil
		}
	case "path":
		if group == "" {
			return "/", nil
		}
	}
	return group, nil
}
