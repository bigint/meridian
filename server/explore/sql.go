package explore

import (
	"maps"
	"strconv"

	"github.com/bigint/meridian/server/clickhouse"
	"github.com/google/uuid"
)

// binds collects a query's parameters, each named p0, p1, … in the order they are made.
type binds struct {
	params clickhouse.Params
}

func newBinds() binds {
	return binds{params: clickhouse.Params{}}
}

// Clone is a copy that can take more parameters without changing this one.
func (b binds) Clone() binds {
	return binds{params: maps.Clone(b.params)}
}

// add puts value in and returns its placeholder, such as `{p0:String}`.
func (b *binds) add(ty string, value any) string {
	name := "p" + strconv.Itoa(len(b.params))
	b.params[name] = value
	return "{" + name + ":" + ty + "}"
}

func (b *binds) Str(s string) string {
	return b.add("String", s)
}

func (b *binds) Int64(n int64) string {
	return b.add("Int64", n)
}

func (b *binds) Uint64(n uint64) string {
	return b.add("UInt64", n)
}

func (b *binds) UUID(id uuid.UUID) string {
	return b.add("UUID", id.String())
}

func (b *binds) Uint32(n uint32) string {
	return b.add("UInt32", n)
}

func (b *binds) Uint16(n uint16) string {
	return b.add("UInt16", n)
}

func (b *binds) Strings(items []string) string {
	return b.add("Array(String)", items)
}
