package service

// Registry credentials apply at once and sign in only to their own registry; the API never shows the password.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/registry"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
)

// credentialsError is a service's registry password that would not seal or open.
type credentialsError struct {
	Service uuid.UUID
	Err     error
}

func (e *credentialsError) Error() string {
	return fmt.Sprintf("service %s: registry credentials: %s", e.Service, e.Err)
}

func (e *credentialsError) Unwrap() error {
	return e.Err
}

func credentialsStoreError(err error) error {
	return fmt.Errorf("registry credentials: %w", err)
}

// Credentials is the service's sign-in for the image's registry, nil when it has none there.
func Credentials(ctx context.Context, db store.DB, v *vault.Vault, service uuid.UUID, image string) (*proto.RegistryAuth, error) {
	all, err := SealedCredentials(ctx, db, []uuid.UUID{service})
	if err != nil {
		return nil, credentialsStoreError(err)
	}
	sealed, ok := all[service]
	if !ok {
		return nil, nil
	}
	return sealed.Open(v, image)
}

// Sealed is a service's credentials as stored, the password still sealed.
type Sealed struct {
	ServiceID uuid.UUID
	Registry  string
	Username  string
	Password  []byte
}

// Open is the sign-in for the image, nil for an image on another registry.
func (s Sealed) Open(v *vault.Vault, image string) (*proto.RegistryAuth, error) {
	if s.Registry != registry.Host(image) {
		return nil, nil
	}
	password, err := v.OpenString(vault.BindingRegistry(s.ServiceID), s.Password)
	if err != nil {
		return nil, &credentialsError{Service: s.ServiceID, Err: err}
	}
	return &proto.RegistryAuth{Username: s.Username, Password: password}, nil
}

// SealedCredentials is these services' credentials, by service.
func SealedCredentials(ctx context.Context, db store.DB, services []uuid.UUID) (map[uuid.UUID]Sealed, error) {
	rows, err := db.Query(ctx,
		`SELECT service_id, registry, username, password FROM registry_credentials
           WHERE service_id = ANY($1)`, services)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]Sealed{}
	for rows.Next() {
		var s Sealed
		if err := rows.Scan(&s.ServiceID, &s.Registry, &s.Username, &s.Password); err != nil {
			return nil, err
		}
		out[s.ServiceID] = s
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Account is the registry and user name a service signs in with.
type Account struct {
	Registry string
	Username string
}

// RegistryAccount is the account a service signs in with, nil when it has none.
func RegistryAccount(ctx context.Context, db store.DB, service uuid.UUID) (*Account, error) {
	var a Account
	err := db.QueryRow(ctx,
		"SELECT registry, username FROM registry_credentials WHERE service_id = $1", service).
		Scan(&a.Registry, &a.Username)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func SetCredentials(ctx context.Context, db store.DB, v *vault.Vault, service uuid.UUID, image string, auth proto.RegistryAuth, now time.Time) error {
	sealed, err := v.SealString(vault.BindingRegistry(service), auth.Password)
	if err != nil {
		return &credentialsError{Service: service, Err: err}
	}
	_, err = db.Exec(ctx,
		`INSERT INTO registry_credentials (service_id, registry, username, password, updated_at)
           VALUES ($1, $2, $3, $4, $5)
         ON CONFLICT (service_id) DO UPDATE SET registry = excluded.registry,
           username = excluded.username, password = excluded.password,
           updated_at = excluded.updated_at`,
		service, registry.Host(image), auth.Username, sealed, now)
	if err != nil {
		return credentialsStoreError(err)
	}
	return nil
}

// ClearCredentials is false when the service had none.
func ClearCredentials(ctx context.Context, db store.DB, service uuid.UUID) (bool, error) {
	done, err := db.Exec(ctx, "DELETE FROM registry_credentials WHERE service_id = $1", service)
	if err != nil {
		return false, err
	}
	return done.RowsAffected() > 0, nil
}
