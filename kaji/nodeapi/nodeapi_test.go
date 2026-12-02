package nodeapi

import "testing"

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
