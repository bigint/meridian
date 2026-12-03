package nodeapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func baseUnit() Unit {
	return Unit{
		Key:        "svc-5-0",
		Service:    5,
		Deployment: 42,
		Image:      "10.210.0.2:5000/1-5:d42",
		Command:    []string{"sh", "-c", "node server.js"},
		Env:        map[string]string{"A": "one", "B": "two"},
		Port:       8080,
		Domains:    []string{"web-shop-1a2b.203-0-113-7.sslip.io"},
		HealthPath: "/up",
		Restart:    Restart{Policy: "on-failure", MaxRetries: 10},
	}
}

func TestFingerprintIgnoresItsOwnField(t *testing.T) {
	a := baseUnit()
	b := baseUnit()
	a.Fingerprint = ""
	b.Fingerprint = "x"
	if Fingerprint(a) != Fingerprint(b) {
		t.Errorf("Fingerprint changed with its own field: %q vs %q", Fingerprint(a), Fingerprint(b))
	}
}

func TestFingerprintSeesEnvDeploymentAndRestart(t *testing.T) {
	base := Fingerprint(baseUnit())

	env := baseUnit()
	env.Env["A"] = "changed"
	if Fingerprint(env) == base {
		t.Error("changing Env[A] did not change the fingerprint")
	}

	dep := baseUnit()
	dep.Deployment++
	if Fingerprint(dep) == base {
		t.Error("changing Deployment did not change the fingerprint")
	}

	restart := baseUnit()
	restart.Restart.MaxRetries = 3
	if Fingerprint(restart) == base {
		t.Error("changing Restart did not change the fingerprint")
	}
}

func TestFingerprintMapOrderStable(t *testing.T) {
	a := baseUnit()
	a.Env = map[string]string{}
	a.Env["P"] = "p"
	a.Env["Q"] = "q"
	a.Env["R"] = "r"

	b := baseUnit()
	b.Env = map[string]string{}
	b.Env["R"] = "r"
	b.Env["Q"] = "q"
	b.Env["P"] = "p"

	if Fingerprint(a) != Fingerprint(b) {
		t.Errorf("map insertion order changed the fingerprint: %q vs %q", Fingerprint(a), Fingerprint(b))
	}
}

func TestRevisionOrderIndependent(t *testing.T) {
	a := baseUnit()
	b := baseUnit()
	b.Key = "svc-6-0"
	b.Service = 6

	d1 := Desired{Units: []Unit{a, b}, Remove: []string{"x", "y"}}
	d2 := Desired{Units: []Unit{b, a}, Remove: []string{"y", "x"}}

	if Revision(d1) != Revision(d2) {
		t.Errorf("order changed the revision: %q vs %q", Revision(d1), Revision(d2))
	}
}

func TestUnitJSONNames(t *testing.T) {
	b, err := json.Marshal(baseUnit())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{`"key"`, `"service"`, `"deployment"`, `"image"`, `"command"`, `"env"`, `"port"`,
		`"domains"`, `"health_path"`, `"restart":{"policy":"on-failure","max_retries":10}`, `"fingerprint"`} {
		if !strings.Contains(string(b), name) {
			t.Errorf("unit JSON lacks %s: %s", name, b)
		}
	}
	r, err := json.Marshal(UnitReport{Key: "svc-5-0", Deployment: 42})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(r), `"deployment":42`) || strings.Contains(string(r), "version") {
		t.Errorf("report JSON = %s", r)
	}
}
