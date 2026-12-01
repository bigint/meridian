package githost

import (
	"strings"
	"testing"
	"time"
)

func TestURLs(t *testing.T) {
	for _, c := range []struct{ api, web, graphql string }{
		{"", "https://github.com", "https://api.github.com/graphql"},
		{"https://api.github.com/", "https://github.com", "https://api.github.com/graphql"},
		{"https://github.example.com/api/v3/", "https://github.example.com", "https://github.example.com/api/graphql"},
		{"https://github.example.com:8443/api/v3", "https://github.example.com:8443", "https://github.example.com:8443/api/graphql"},
		{"https://api.acme.ghe.com/", "https://acme.ghe.com", "https://api.acme.ghe.com/graphql"},
	} {
		cfg := Config{APIURL: c.api}
		if got := cfg.WebURL(); got != c.web {
			t.Errorf("WebURL for %q = %q, want %q", c.api, got, c.web)
		}
		if got := cfg.GraphQLURL(); got != c.graphql {
			t.Errorf("GraphQLURL for %q = %q, want %q", c.api, got, c.graphql)
		}
	}

	gh := NewGitHub(Config{}, time.Now)
	sha, ref := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, c := range [][2]string{
		{gh.RepoURL("example/infra"), "https://github.com/example/infra"},
		{gh.CommitURL("acme/shop", sha), "https://github.com/acme/shop/commit/" + sha},
		{gh.FileURL("example/infra", "main", "deploy/web.yml", 0), "https://github.com/example/infra/blob/main/deploy/web.yml"},
		{gh.FileURL("example/infra", ref, "deploy/web.yml", 3), "https://github.com/example/infra/blob/" + ref + "/deploy/web.yml#L3"},
		// Each segment escaped, the slashes between them kept.
		{gh.FileURL("example/infra", "feature/x", "deploy/we#b?.yml", 2), "https://github.com/example/infra/blob/feature/x/deploy/we%23b%3F.yml#L2"},
		{gh.FileURL("example/infra", "main", "deploy/my app %.yml", 0), "https://github.com/example/infra/blob/main/deploy/my%20app%20%25.yml"},
	} {
		if c[0] != c[1] {
			t.Errorf("got %q, want %q", c[0], c[1])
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
