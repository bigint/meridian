package main

import (
	"reflect"
	"testing"

	"github.com/bigint/meridian/torii/internal/control"
)

func TestDeployCommandArgs(t *testing.T) {
	name, req, err := parseDeploy([]string{"shop-web", "--target", "abc:3000", "--host", "a.test", "--host", "b.test", "--tls",
		"--health-path", "/up", "--health-timeout", "30s", "--drain-timeout", "10s", "--log-request-header", "CF-Connecting-IP"})
	if err != nil {
		t.Fatal(err)
	}
	want := control.DeployRequest{Target: "abc:3000", Hosts: []string{"a.test", "b.test"}, TLS: true,
		HealthPath: "/up", HealthTimeout: "30s", DrainTimeout: "10s", LogRequestHeaders: []string{"CF-Connecting-IP"}}
	if name != "shop-web" || !reflect.DeepEqual(req, want) {
		t.Fatalf("got %q %+v", name, req)
	}
}

func TestDeployFlagsBeforeName(t *testing.T) {
	name, req, err := parseDeploy([]string{"--target", "x:1", "--host", "a.test", "svc"})
	if err != nil || name != "svc" || req.Target != "x:1" {
		t.Fatalf("%q %+v %v", name, req, err)
	}
}

func TestDeployArgErrors(t *testing.T) {
	for _, a := range [][]string{{}, {"a", "b", "--target", "x"}, {"a", "--bogus"}} {
		if _, _, err := parseDeploy(a); err == nil {
			t.Errorf("%v: want error", a)
		}
	}
}

func TestDeployRequestJSONTags(t *testing.T) {
	// Field names the server reports in errors must match the wire names.
	f, _ := reflect.TypeOf(control.DeployRequest{}).FieldByName("HealthPath")
	if f.Tag.Get("json") != "health_path" {
		t.Fatalf("tag = %q", f.Tag)
	}
}
