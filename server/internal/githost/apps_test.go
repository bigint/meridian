package githost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func TestReposAndBranchesWithAToken(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /user/repos", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"full_name":"bigint/shop","default_branch":"main","private":true}]`))
	})
	mux.HandleFunc("GET /repos/bigint/shop/branches", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"name":"main"},{"name":"next"}]`))
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	g := NewGitHub(Config{Token: "t", APIURL: ts.URL + "/"}, time.Now)
	repos, err := g.Repos(context.Background())
	if err != nil || !reflect.DeepEqual(repos, []RepoInfo{{FullName: "bigint/shop", DefaultBranch: "main", Private: true}}) {
		t.Fatalf("repos = %+v, %v", repos, err)
	}
	branches, err := g.Branches(context.Background(), Repo{FullName: "bigint/shop"})
	if err != nil || !reflect.DeepEqual(branches, []string{"main", "next"}) {
		t.Fatalf("branches = %v, %v", branches, err)
	}
}
