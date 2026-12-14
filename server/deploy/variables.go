package deploy

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
)

// Variables is the service's variables, opened.
func Variables(ctx context.Context, db store.DB, v *vault.Vault, serviceID uuid.UUID) (map[string]string, error) {
	rows, err := db.Query(ctx,
		"SELECT name, value FROM variables WHERE service_id = $1 ORDER BY name", serviceID)
	if err != nil {
		return nil, wrap(err)
	}
	type sealedRow struct {
		name   string
		sealed []byte
	}
	var sealed []sealedRow
	for rows.Next() {
		var row sealedRow
		if err := rows.Scan(&row.name, &row.sealed); err != nil {
			rows.Close()
			return nil, wrap(err)
		}
		sealed = append(sealed, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, wrap(err)
	}
	vars := map[string]string{}
	for _, row := range sealed {
		value, err := service.OpenVariable(v, serviceID, row.name, row.sealed)
		if err != nil {
			return nil, wrap(err)
		}
		vars[row.name] = value
	}
	return vars, nil
}

// SetVariables replaces the service's variables with vars, sealed.
func SetVariables(ctx context.Context, db store.DB, v *vault.Vault, serviceID uuid.UUID, vars map[string]string, now time.Time) error {
	if _, err := db.Exec(ctx, "DELETE FROM variables WHERE service_id = $1", serviceID); err != nil {
		return wrap(err)
	}
	if len(vars) == 0 {
		return nil
	}
	names := slices.Sorted(maps.Keys(vars))
	values := make([][]byte, 0, len(names))
	for _, name := range names {
		sealed, err := service.SealVariable(v, serviceID, name, vars[name])
		if err != nil {
			return wrap(err)
		}
		values = append(values, sealed)
	}
	_, err := db.Exec(ctx,
		`INSERT INTO variables (service_id, name, value, updated_at)
         SELECT $1, name, value, $4 FROM UNNEST($2::text[], $3::bytea[]) AS v(name, value)`,
		serviceID, names, values, now)
	if err != nil {
		return wrap(err)
	}
	return nil
}

// snapshot is the service's variables now, sealed for a deployment.
func snapshot(ctx context.Context, db store.DB, v *vault.Vault, serviceID uuid.UUID) ([]byte, error) {
	vars, err := Variables(ctx, db, v, serviceID)
	if err != nil {
		return nil, err
	}
	sealed, err := service.SealDeploymentVariables(v, serviceID, vars)
	if err != nil {
		return nil, wrap(err)
	}
	return sealed, nil
}

// PendingVariables is true when the service's variables changed since its newest deployment.
// Times are whole seconds, so same-second edits compare with what the deployment sealed.
func PendingVariables(ctx context.Context, db store.DB, v *vault.Vault, svc *service.Service) (bool, error) {
	if svc.VariablesChangedAt == nil {
		return false, nil
	}
	changed := *svc.VariablesChangedAt
	newest, err := newestSnapshot(ctx, db, svc.ID)
	if err != nil {
		return false, wrap(err)
	}
	if newest == nil {
		return true, nil
	}
	if !changed.Equal(newest.Made) {
		return changed.After(newest.Made), nil
	}
	same, err := sealedAsNow(ctx, db, v, svc.ID, newest.Sealed)
	if err != nil {
		return false, err
	}
	return !same, nil
}

// sealedAsNow is true when sealed holds the service's variables as they are now.
func sealedAsNow(ctx context.Context, db store.DB, v *vault.Vault, serviceID uuid.UUID, sealed []byte) (bool, error) {
	deployed, err := service.OpenDeploymentVariables(v, serviceID, sealed)
	if err != nil {
		return false, wrap(err)
	}
	now, err := Variables(ctx, db, v, serviceID)
	if err != nil {
		return false, err
	}
	return maps.Equal(now, deployed), nil
}
