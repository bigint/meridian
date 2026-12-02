package sync

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/desired"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/words"
)

// secretNameFormat is a name GitHub can store a secret under. Names starting
// GITHUB_ are GitHub's own, and are left out too.
var secretNameFormat = regexp.MustCompile(`\A[A-Z_][A-Z0-9_]{0,127}\z`)

// recordSecretNames records the secret names the project's configs read, each
// with the apps that read it (SecretName.record). A name a config uses that
// GitHub can't store is left out, so it never stops a sync. A name nothing
// references any more goes when nobody set it, and stays, referenced by
// nothing, when somebody did.
func recordSecretNames(ctx context.Context, q *db.Queries, projectID int64, now time.Time) error {
	apps, err := q.ListAppsByProject(ctx, projectID)
	if err != nil {
		return fmt.Errorf("list apps: %w", err)
	}
	slices.SortFunc(apps, func(a, b db.App) int { return cmp.Compare(a.ID, b.ID) })

	references := map[string][]string{}
	var names []string
	for _, app := range apps {
		for _, raw := range app.SecretNames {
			name := desired.StoredSecretName(raw)
			if strings.HasPrefix(name, "GITHUB_") || !secretNameFormat.MatchString(name) {
				continue
			}
			if _, seen := references[name]; !seen {
				names = append(names, name)
			}
			references[name] = append(references[name], words.AppName(app.Service, app.Destination))
		}
	}

	recorded, err := q.ListSecretNamesByProject(ctx, projectID)
	if err != nil {
		return fmt.Errorf("list secret names: %w", err)
	}
	byName := make(map[string]db.SecretName, len(recorded))
	for _, r := range recorded {
		byName[r.Name] = r
	}

	at := store.Time{Time: now}
	for _, name := range names {
		users := slices.Compact(slices.Sorted(slices.Values(references[name])))
		r, ok := byName[name]
		switch {
		case !ok:
			err = q.CreateSecretName(ctx, db.CreateSecretNameParams{ProjectID: projectID, Name: name, Apps: users, CreatedAt: at, UpdatedAt: at})
		case !slices.Equal(r.Apps, users):
			err = q.UpdateSecretNameApps(ctx, db.UpdateSecretNameAppsParams{Apps: users, UpdatedAt: at, ID: r.ID})
		}
		if err != nil {
			return fmt.Errorf("record secret name %s: %w", name, err)
		}
	}

	for _, r := range recorded {
		if _, referenced := references[r.Name]; referenced || len(r.Apps) == 0 {
			continue
		}
		if r.LastSetAt.Valid {
			err = q.UpdateSecretNameApps(ctx, db.UpdateSecretNameAppsParams{Apps: store.Strings{}, UpdatedAt: at, ID: r.ID})
		} else if err = q.DeleteSecretName(ctx, r.ID); err == nil {
			// A sealed value goes with its name, in the same transaction.
			err = q.DeleteSecretValue(ctx, db.DeleteSecretValueParams{ProjectID: projectID, Name: r.Name})
		}
		if err != nil {
			return fmt.Errorf("drop secret name %s: %w", r.Name, err)
		}
	}
	return nil
}
