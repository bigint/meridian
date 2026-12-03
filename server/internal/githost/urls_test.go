package githost

import "testing"

func TestWebURL(t *testing.T) {
	for _, c := range []struct{ api, web string }{
		{"", "https://github.com"},
		{"https://api.github.com/", "https://github.com"},
		{"https://github.example.com/api/v3/", "https://github.example.com"},
		{"https://github.example.com:8443/api/v3", "https://github.example.com:8443"},
		{"https://api.acme.ghe.com/", "https://acme.ghe.com"},
	} {
		cfg := Config{APIURL: c.api}
		if got := cfg.WebURL(); got != c.web {
			t.Errorf("WebURL for %q = %q, want %q", c.api, got, c.web)
		}
	}
}

func TestModes(t *testing.T) {
	for _, c := range []struct {
		cfg  Config
		want Mode
	}{
		{Config{Token: "ghp_test"}, ModeToken},
		{Config{AppID: "1", PrivateKey: "key", Token: "ghp_test"}, ModeApp},
		{Config{AppID: "1"}, ModeNone},
	} {
		if got := c.cfg.Mode(); got != c.want {
			t.Errorf("%+v: Mode() = %q, want %q", c.cfg, got, c.want)
		}
	}
}
