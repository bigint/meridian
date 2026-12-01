package store

import (
	"testing"
	"time"
)

func TestTimeScansStoredText(t *testing.T) {
	var got Time
	if err := got.Scan("2026-11-25 17:31:44.142479"); err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 11, 25, 17, 31, 44, 142479000, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("got %v", got)
	}
}

func TestTimeScansBytesAndTime(t *testing.T) {
	want := time.Date(2026, 11, 25, 17, 31, 44, 142479000, time.UTC)
	var b Time
	if err := b.Scan([]byte("2026-11-25 17:31:44.142479")); err != nil || !b.Equal(want) {
		t.Fatalf("bytes: %v, %v", b, err)
	}
	var tm Time
	in := want.In(time.FixedZone("IST", 5*3600+1800))
	if err := tm.Scan(in); err != nil || !tm.Equal(want) || tm.Location() != time.UTC {
		t.Fatalf("time: %v, %v", tm, err)
	}
}

func TestTimeScansWithoutFraction(t *testing.T) {
	var got Time
	if err := got.Scan("2026-11-25 17:31:44"); err != nil {
		t.Fatal(err)
	}
	if !got.Equal(time.Date(2026, 11, 25, 17, 31, 44, 0, time.UTC)) {
		t.Fatalf("got %v", got)
	}
}

func TestTimeWritesStoredText(t *testing.T) {
	loc := time.FixedZone("IST", 5*3600+1800)
	v, _ := Time{time.Date(2026, 11, 25, 23, 1, 44, 142479000, loc)}.Value()
	if v != "2026-11-25 17:31:44.142479" {
		t.Fatalf("got %v", v)
	}
}

func TestTimeRejectsGarbage(t *testing.T) {
	var got Time
	if err := got.Scan("not a time"); err == nil {
		t.Fatal("expected error")
	}
	if err := got.Scan(42); err == nil {
		t.Fatal("expected error for int")
	}
}

func TestNullTimeScansNull(t *testing.T) {
	var n NullTime
	if err := n.Scan(nil); err != nil {
		t.Fatal(err)
	}
	if n.Valid {
		t.Fatal("nil must not be valid")
	}
	if v, _ := n.Value(); v != nil {
		t.Fatalf("got %v", v)
	}
	if err := n.Scan("2026-11-25 17:31:44.142479"); err != nil || !n.Valid {
		t.Fatalf("got %v, %v", n, err)
	}
}
