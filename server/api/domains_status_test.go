package api

import (
	"net/netip"
	"testing"

	"github.com/bigint/meridian/server/edge"
	"github.com/bigint/meridian/server/model"
)

var hintNameservers = []edge.NS{
	{Name: "ns1.edge.example.net", IPv4: netip.MustParseAddr("203.0.113.1")},
	{Name: "ns2.edge.example.net", IPv4: netip.MustParseAddr("198.51.100.2")},
}

func TestRecordHintsSubdomain(t *testing.T) {
	records, anchors := recordHints("shop.example.com", "edge.example.net", hintNameservers)
	want := model.DNSRecordHint{Type: "CNAME", Name: "shop.example.com", Value: "edge.example.net"}
	if len(records) != 1 || records[0] != want || len(anchors) != 0 {
		t.Fatalf("got %v %v", records, anchors)
	}
}

func TestRecordHintsApexWithAAnchors(t *testing.T) {
	records, anchors := recordHints("example.com", "edge.example.net", hintNameservers)
	if len(records) != 1 || records[0].Type != "ALIAS" || records[0].Value != "edge.example.net" {
		t.Fatalf("records: %v", records)
	}
	if len(anchors) != 2 || anchors[0] != (model.DNSRecordHint{Type: "A", Name: "example.com", Value: "203.0.113.1"}) {
		t.Fatalf("anchors: %v", anchors)
	}
}

func TestRecordHintsCoUK(t *testing.T) {
	if !isApex("example.co.uk") || isApex("www.example.co.uk") {
		t.Fatal("example.co.uk is the apex, www.example.co.uk isn't")
	}
}

func TestRecordHintsNoneWithoutAddress(t *testing.T) {
	records, anchors := recordHints("shop.example.com", "", hintNameservers)
	if len(records) != 0 || len(anchors) != 0 {
		t.Fatalf("got %v %v", records, anchors)
	}
}

func TestAddRefusesEdgeAddress(t *testing.T) {
	for name, want := range map[string]bool{
		"edge.example.net":     true,
		"ns1.edge.example.net": true,
		"shop.example.net":     false,
		"myedge.example.net":   false,
	} {
		if got := edgeName(name, "edge.example.net"); got != want {
			t.Errorf("%s: got %v", name, got)
		}
	}
	if edgeName("edge.example.net", "") {
		t.Error("refused with no edge address set")
	}
}
