-- name: DeleteDeploysByApp :exec
DELETE FROM deploys WHERE app_id = ?;
