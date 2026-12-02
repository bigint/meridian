package nodeapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

func TestKey(t *testing.T) {
	if got := Key("shop", ""); got != "shop" {
		t.Errorf("Key(shop, \"\") = %q, want %q", got, "shop")
	}
	if got := Key("shop", "production"); got != "shop-production" {
		t.Errorf("Key(shop, production) = %q, want %q", got, "shop-production")
	}
}

func baseUnit() Unit {
	return Unit{
		Key:         "shop-production",
		Project:     7,
		Host:        "node-1.example",
		ConfigPath:  "config/shop.yml",
		Destination: "production",
		Files:       map[string]string{"config/shop.yml": "image: shop\n"},
		Version:     "v1",
		Secrets:     map[string]string{"A": "one", "B": "two"},
		Redeploys:   1,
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

func TestFingerprintSeesSecretsAndRedeploys(t *testing.T) {
	base := Fingerprint(baseUnit())

	secret := baseUnit()
	secret.Secrets["A"] = "changed"
	if Fingerprint(secret) == base {
		t.Error("changing Secrets[A] did not change the fingerprint")
	}

	redeploy := baseUnit()
	redeploy.Redeploys++
	if Fingerprint(redeploy) == base {
		t.Error("changing Redeploys did not change the fingerprint")
	}
}

func TestFingerprintMapOrderStable(t *testing.T) {
	a := baseUnit()
	a.Files = map[string]string{}
	a.Secrets = map[string]string{}
	a.Files["x.yml"] = "1"
	a.Files["y.yml"] = "2"
	a.Files["z.yml"] = "3"
	a.Secrets["P"] = "p"
	a.Secrets["Q"] = "q"

	b := baseUnit()
	b.Files = map[string]string{}
	b.Secrets = map[string]string{}
	b.Files["z.yml"] = "3"
	b.Files["y.yml"] = "2"
	b.Files["x.yml"] = "1"
	b.Secrets["Q"] = "q"
	b.Secrets["P"] = "p"

	if Fingerprint(a) != Fingerprint(b) {
		t.Errorf("map insertion order changed the fingerprint: %q vs %q", Fingerprint(a), Fingerprint(b))
	}
}

func TestRevisionOrderIndependent(t *testing.T) {
	a := baseUnit()
	b := baseUnit()
	b.Key = "blog-production"
	b.Destination = "production"
	b.Files = map[string]string{"blog.yml": "image: blog\n"}

	d1 := Desired{Units: []Unit{a, b}, Remove: []string{"x", "y"}}
	d2 := Desired{Units: []Unit{b, a}, Remove: []string{"y", "x"}}

	if Revision(d1) != Revision(d2) {
		t.Errorf("order changed the revision: %q vs %q", Revision(d1), Revision(d2))
	}
}

func TestConnectorInFingerprint(t *testing.T) {
	plain := baseUnit()
	conn := baseUnit()
	conn.Connector = true
	if Fingerprint(plain) == Fingerprint(conn) {
		t.Error("Connector did not change the fingerprint")
	}
}

func TestNodeInFingerprint(t *testing.T) {
	plain := baseUnit()
	node := baseUnit()
	node.Node = true
	if Fingerprint(plain) == Fingerprint(node) {
		t.Error("Node did not change the fingerprint")
	}
}

// A unit that is no node's and no connector hashes as it did before either
// field existed, so existing units are not applied again.
func TestNodeAndConnectorOmittedKeepFingerprint(t *testing.T) {
	u := baseUnit()
	// The JSON of the unit as it was before Connector and Node.
	old := struct {
		Key         string            `json:"key"`
		Project     int64             `json:"project"`
		Host        string            `json:"host"`
		ConfigPath  string            `json:"config_path"`
		Destination string            `json:"destination"`
		Files       map[string]string `json:"files"`
		Version     string            `json:"version"`
		Secrets     map[string]string `json:"secrets"`
		Redeploys   int64             `json:"redeploys"`
		Fingerprint string            `json:"fingerprint"`
	}{u.Key, u.Project, u.Host, u.ConfigPath, u.Destination, u.Files, u.Version, u.Secrets, u.Redeploys, ""}
	b, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	if got, want := Fingerprint(u), hex.EncodeToString(sum[:]); got != want {
		t.Errorf("fingerprint = %s, want %s", got, want)
	}
}
