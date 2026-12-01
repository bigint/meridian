package store

import (
	"database/sql"
	"database/sql/driver"
	"testing"
)

type jsonColumn interface {
	sql.Scanner
	driver.Valuer
}

func TestJSONColumnsRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		col  jsonColumn
		text string
	}{
		{"Strings", new(Strings), `["config/deploy*.yml"]`},
		{"StringMap", new(StringMap), `{"deploy/api.yml":"f2a2b7e85b903e7f3ae52e7f31d9afbe33fc425c"}`},
		{"Roles", new(Roles), `[{"name":"web","hosts":["web-1.example.com"],"proxy":true}]`},
		{"Accessories", new(Accessories), `[{"name":"db","service":"api-db","image":"postgres:17","hosts":["db-1.example.com"],"secrets":[]}]`},
		{"ConfigErrors with a location", new(ConfigErrors), `[{"class":"Kamal::ConfigurationError","message":"servers/web/hosts: should be an array","file":"deploy/broken.yml","line":6}]`},
		{"ConfigErrors without one", new(ConfigErrors), `[{"class":"KamalConfig::Error","message":"The parser exited without a result","file":null,"line":null}]`},
		{"Details", new(Details), `{"summary":"Added example/infra"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.col.Scan(tt.text); err != nil {
				t.Fatal(err)
			}
			got, err := tt.col.Value()
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.text {
				t.Errorf("Value() = %v, want %s", got, tt.text)
			}
		})
	}
}

func TestJSONColumnsWriteEmptyNotNull(t *testing.T) {
	tests := []struct {
		name string
		col  driver.Valuer
		want string
	}{
		{"Strings", Strings(nil), "[]"},
		{"Roles", Roles(nil), "[]"},
		{"Accessories", Accessories(nil), "[]"},
		{"ConfigErrors", ConfigErrors(nil), "[]"},
		{"StringMap", StringMap(nil), "{}"},
		{"Details", Details(nil), "{}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.col.Value()
			if err != nil {
				t.Fatal(err)
			}
			s, ok := got.(string)
			if !ok {
				t.Fatalf("Value() is a %T, want string", got)
			}
			if s != tt.want {
				t.Errorf("Value() = %q, want %q", s, tt.want)
			}
		})
	}
}

func TestJSONColumnsScanNullAndBytes(t *testing.T) {
	strs := Strings{"stale"}
	if err := strs.Scan(nil); err != nil {
		t.Fatal(err)
	}
	if len(strs) != 0 {
		t.Errorf("NULL scanned to %v, want empty", strs)
	}
	m := StringMap{"stale": "x"}
	if err := m.Scan(nil); err != nil {
		t.Fatal(err)
	}
	if len(m) != 0 {
		t.Errorf("NULL scanned to %v, want empty", m)
	}

	var fromBytes, fromString Roles
	text := `[{"name":"web","hosts":["web-1.example.com"],"proxy":true}]`
	if err := fromBytes.Scan([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := fromString.Scan(text); err != nil {
		t.Fatal(err)
	}
	if len(fromBytes) != 1 || len(fromString) != 1 || fromBytes[0].Name != fromString[0].Name || fromBytes[0].Hosts[0] != "web-1.example.com" {
		t.Errorf("bytes scanned to %+v, string to %+v", fromBytes, fromString)
	}

	var d Details
	if err := d.Scan("{"); err == nil {
		t.Error("Scan of a truncated document succeeded")
	}
	if err := d.Scan(42); err == nil {
		t.Error("Scan of an integer succeeded")
	}
}

func TestRolesAndAccessoriesWriteEmptyListsNotNull(t *testing.T) {
	got, err := Roles{{Name: "web"}}.Value()
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"name":"web","hosts":[],"proxy":false}]`; got != want {
		t.Errorf("Roles.Value() = %v, want %s", got, want)
	}
	got, err = Accessories{{Name: "db", Service: "api-db", Image: "postgres:17"}}.Value()
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"name":"db","service":"api-db","image":"postgres:17","hosts":[],"secrets":[]}]`; got != want {
		t.Errorf("Accessories.Value() = %v, want %s", got, want)
	}
}
