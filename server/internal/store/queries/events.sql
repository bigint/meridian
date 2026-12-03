-- name: CreateEvent :exec
INSERT INTO events (actor_id, action, subject_type, subject_id, details, created_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: DeployedByMeridian :one
-- Whether Meridian itself deployed the commit to the app, as DeployBuilt
-- records it: no actor, by Meridian.
SELECT EXISTS (
  SELECT 1 FROM events
  WHERE subject_type = 'App' AND subject_id = CAST(sqlc.arg(app_id) AS INTEGER) AND action = 'app.deploy' AND actor_id IS NULL
    AND json_extract(details, '$.by') = 'Meridian' AND json_extract(details, '$.commit') = CAST(sqlc.arg(commit_sha) AS TEXT)
) AS by_meridian;
