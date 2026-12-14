package deploy

import (
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func IDs(rows pgx.Rows, err error) ([]uuid.UUID, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}
