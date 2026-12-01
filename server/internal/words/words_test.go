package words

import "testing"

func TestWords(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{AppName("web", ""), "web"},
		{AppName("web", "production"), "web · production"},
		{Sentence(nil), ""},
		{Sentence([]string{"a"}), "a"},
		{Sentence([]string{"a", "b"}), "a and b"},
		{Sentence([]string{"a", "b", "c"}), "a, b, and c"},
		{Parameterize("Prod Infra!"), "prod-infra"},
		{Parameterize("KAMAL_TUNNEL_TOKEN"), "kamal_tunnel_token"},
		{Humanize("in_progress"), "In progress"},
		{Humanize(""), ""},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}
