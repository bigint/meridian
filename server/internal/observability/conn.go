// Package observability keeps the ClickHouse connection Meridian was given:
// its URL, user and database in the observability row, and its password as a
// sealed global secret.
package observability

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/bigint/meridian/server/internal/clickhouse"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// secretPassword is the global secret the login's password is sealed as.
const secretPassword = "clickhouse_password"

// errNoVault is Save's answer without a vault to seal the password with.
var errNoVault = errors.New("observability: keeping the ClickHouse password needs MERIDIAN_SECRETS_KEY")

// Load is the saved connection; ok is false while none is saved.
func Load(ctx context.Context, st *store.Store, v *vault.Vault) (conn clickhouse.Conn, ok bool, err error) {
	q := db.New(st.ReadDB())
	row, err := q.GetObservability(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return clickhouse.Conn{}, false, nil
	} else if err != nil {
		return clickhouse.Conn{}, false, err
	}
	if !row.ClickhouseUrl.Valid || row.ClickhouseUrl.String == "" {
		return clickhouse.Conn{}, false, nil
	}
	if v == nil {
		return clickhouse.Conn{}, false, errNoVault
	}
	conn = clickhouse.Conn{URL: row.ClickhouseUrl.String, User: row.ClickhouseUser.String, Database: row.ClickhouseDatabase.String}
	sec, err := q.GetGlobalSecret(ctx, secretPassword)
	if errors.Is(err, sql.ErrNoRows) {
		return conn, true, nil // a login with no password
	} else if err != nil {
		return clickhouse.Conn{}, false, err
	}
	if conn.Password, err = v.OpenGlobal(secretPassword, sec.Nonce, sec.Ciphertext); err != nil {
		return clickhouse.Conn{}, false, err
	}
	return conn, true, nil
}

// Save keeps conn, replacing any saved. It fails without a vault.
func Save(ctx context.Context, st *store.Store, v *vault.Vault, conn clickhouse.Conn) error {
	if v == nil {
		return errNoVault
	}
	nonce, ct, err := v.SealGlobal(secretPassword, conn.Password)
	if err != nil {
		return err
	}
	now := store.Time{Time: time.Now()}
	return st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if err := q.PutGlobalSecret(ctx, db.PutGlobalSecretParams{Name: secretPassword, Nonce: nonce, Ciphertext: ct, UpdatedAt: now}); err != nil {
			return err
		}
		return q.SetClickHouseConn(ctx, db.SetClickHouseConnParams{
			ClickhouseUrl:      sql.NullString{String: conn.URL, Valid: true},
			ClickhouseUser:     sql.NullString{String: conn.User, Valid: true},
			ClickhouseDatabase: sql.NullString{String: conn.Database, Valid: true},
			ConnectedAt:        store.NullTime{Time: now, Valid: true},
			UpdatedAt:          store.NullTime{Time: now, Valid: true},
		})
	})
}

// Clear forgets the saved connection and its password. Retention stays.
func Clear(ctx context.Context, st *store.Store) error {
	return st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if err := q.DeleteGlobalSecret(ctx, secretPassword); err != nil {
			return err
		}
		return q.ClearClickHouseConn(ctx, store.NullTime{Time: store.Time{Time: time.Now()}, Valid: true})
	})
}
