package history

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/store"
)

// Labeler names services and servers for history's answers, reading the names once.
type Labeler struct {
	store *store.Store
	read  *names
}

type names struct {
	services map[uuid.UUID]string
	servers  map[uuid.UUID]string
}

func NewLabeler(st *store.Store) *Labeler {
	return &Labeler{store: st}
}

func (l *Labeler) names(ctx context.Context) (*names, error) {
	if l.read != nil {
		return l.read, nil
	}
	services, err := namesOf(ctx, l.store, "SELECT id, name FROM services")
	if err != nil {
		return nil, err
	}
	// Deleted servers too: history outlives them.
	servers, err := namesOf(ctx, l.store, "SELECT id, name FROM servers")
	if err != nil {
		return nil, err
	}
	l.read = &names{services: services, servers: servers}
	return l.read, nil
}

func namesOf(ctx context.Context, st *store.Store, sql string) (map[uuid.UUID]string, error) {
	rows, err := st.Read().Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = name
	}
	return names, rows.Err()
}

// Service is the service's name; a deleted one still gets a label.
func (l *Labeler) Service(ctx context.Context, id uuid.UUID) (string, error) {
	names, err := l.names(ctx)
	if err != nil {
		return "", err
	}
	if name, ok := names.services[id]; ok {
		return name, nil
	}
	return "deleted service " + id.String(), nil
}

// Server is the server's name, deleted or not.
func (l *Labeler) Server(ctx context.Context, id uuid.UUID) (string, error) {
	names, err := l.names(ctx)
	if err != nil {
		return "", err
	}
	if name, ok := names.servers[id]; ok {
		return name, nil
	}
	return "server " + id.String(), nil
}

// Replica names a container by its server and replica.
func (l *Labeler) Replica(ctx context.Context, serverID uuid.UUID, replica string) (string, error) {
	server, err := l.Server(ctx, serverID)
	if err != nil {
		return "", err
	}
	return server + " · " + replica, nil
}

// Label names a group of a line split by by.
func (l *Labeler) Label(ctx context.Context, by string, group string) (string, error) {
	if group == other {
		return "Other", nil
	}
	id := func(text string) uuid.UUID {
		parsed, err := uuid.Parse(text)
		if err != nil {
			return uuid.Nil
		}
		return parsed
	}
	switch by {
	case "service":
		return l.Service(ctx, id(group))
	case "server":
		return l.Server(ctx, id(group))
	case "replica":
		server, replica, _ := strings.Cut(group, "/")
		return l.Replica(ctx, id(server), replica)
	default:
		return group, nil
	}
}
