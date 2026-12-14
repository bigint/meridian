package history

// SQL is built only from constants here; every value goes as a query parameter.

import (
	"fmt"
	"strings"

	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/model"
)

const other = "other"

// ParamError is a request history can't answer as asked; Message says why.
type ParamError struct {
	Message string
}

func (e ParamError) Error() string {
	return e.Message
}

func paramFailed(message string) error {
	return ParamError{Message: message}
}

func clickHouseFailed(err error) error {
	return fmt.Errorf("history: %w", err)
}

func storeFailed(err error) error {
	return fmt.Errorf("history: read the store: %w", err)
}

// Shorten moves from (in Unix seconds) up to the oldest data the tables keep, warning for each
// table that cut the range.
func Shorten(tables []string, from int64, now int64, step int64, retention clickhouse.Retention) (int64, []model.HistoryWarning) {
	warnings := []model.HistoryWarning{}
	seen := map[string]bool{}
	for _, table := range tables {
		if seen[table] {
			continue
		}
		seen[table] = true
		days := clickhouse.KeptDays(table, retention)
		oldest := now - days*86_400
		if from >= oldest {
			continue
		}
		// Up to the next whole step, so the first point has all its data.
		start := truncate(oldest, step)
		if start < oldest {
			start += step
		}
		from = max(from, start)
		warnings = append(warnings, model.WarningRangeShortened(table, days))
	}
	return from, warnings
}

// truncate rounds secs down to a whole step, also below zero.
func truncate(secs int64, step int64) int64 {
	rem := secs % step
	if rem < 0 {
		rem += step
	}
	return secs - rem
}

// fillIn puts values in for `$name`s in one pass, so a value is never read as a template. No
// name is the start of another, so the order the pairs come in doesn't matter.
func fillIn(template string, values map[string]string) string {
	pairs := make([]string, 0, 2*len(values))
	for name, value := range values {
		pairs = append(pairs, "$"+name, value)
	}
	return strings.NewReplacer(pairs...).Replace(template)
}
