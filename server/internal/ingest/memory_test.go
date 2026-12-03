package ingest_test

import (
	"testing"

	"github.com/bigint/meridian/server/internal/ingest"
)

func TestSnapshotMemoryFree(t *testing.T) {
	for body, want := range map[string]int64{
		`{"host":{"memory_used":100,"memory_total":1000}}`:  900,
		`{"host":{"memory_used":2000,"memory_total":1000}}`: -1,
		`{"host":"nope"}`: -1,
		`{}`:              -1,
	} {
		s, err := ingest.Parse([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		got := int64(-1)
		if s.MemoryFree != nil {
			got = *s.MemoryFree
		}
		if got != want {
			t.Errorf("%s: free = %d, want %d", body, got, want)
		}
	}
}
