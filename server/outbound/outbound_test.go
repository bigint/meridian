package outbound

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"testing"
)

func TestAddresses(t *testing.T) {
	for text, want := range map[string]struct{ public, forbidden bool }{
		"1.1.1.1":                {true, false},
		"2606:4700:4700::1111":   {true, false},
		"64:ff9b::101:101":       {true, false},
		"10.0.0.5":               {false, false},
		"192.168.1.9":            {false, false},
		"100.64.3.4":             {false, false},
		"fd12::1":                {false, false},
		"127.0.0.1":              {false, true},
		"0.0.0.0":                {false, true},
		"::1":                    {false, true},
		"::ffff:127.0.0.1":       {false, true},
		"::ffff:169.254.169.254": {false, true},
		"64:ff9b::7f00:1":        {false, true},
		"169.254.169.254":        {false, true},
		"fe80::1":                {false, true},
		"fd00:ec2::254":          {false, true},
		"100.100.100.200":        {false, true},
	} {
		address := netip.MustParseAddr(text)
		if Public(address) != want.public || forbidden(address) != want.forbidden {
			t.Errorf("%s: public %v, forbidden %v", text, Public(address), forbidden(address))
		}
	}
}

// localhost only resolves to loopback: a name is judged by its address, not its spelling.
func TestDialsRefuseThisHost(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	ctx := Inside(context.Background(), "localhost")
	for name, dial := range map[string]func(context.Context, string, string) (net.Conn, error){
		"Dial": Dial, "DialPrivate": DialPrivate,
	} {
		conn, err := dial(ctx, "tcp", "localhost:"+port)
		if err == nil {
			conn.Close()
			t.Fatalf("%s reached this host", name)
		}
		if !strings.Contains(err.Error(), "isn't an address") {
			t.Fatalf("%s failed for another reason: %v", name, err)
		}
	}
}

func TestInsideIsOneHost(t *testing.T) {
	private := netip.MustParseAddr("192.168.1.9")
	ctx := Inside(context.Background(), "Registry.lan")
	if err := Allowed(ctx, "registry.LAN", private); err != nil {
		t.Error(err)
	}
	if Allowed(ctx, "other.lan", private) == nil || Allowed(context.Background(), "registry.lan", private) == nil {
		t.Error("another host was reached on the private network")
	}
	if Allowed(ctx, "registry.lan", netip.MustParseAddr("169.254.169.254")) == nil {
		t.Error("metadata was reached")
	}
}
