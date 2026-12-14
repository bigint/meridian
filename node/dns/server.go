package dns

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	poll           = 250 * time.Millisecond
	upstreamsEvery = 5 * time.Second
	// The resolver runs on the host's network, so these are the host's own.
	resolvConf = "/etc/resolv.conf"
	// As the C library does.
	maxUpstreams = 3
)

// listening is where the resolver listens now; stop ends it.
type listening struct {
	gateway netip.Addr
	clients netip.Prefix
	cancel  context.CancelFunc
	udp     *net.UDPConn
	tcp     *net.TCPListener
}

func (l *listening) stop() {
	l.cancel()
	l.udp.Close()
	l.tcp.Close()
}

// fileID tells versions of table.json apart: meridian-node writes a new file and renames it over.
type fileID struct {
	dev, ino    uint64
	mtime, nsec int64
}

// Run is the resolver, `meridian-node dns`: it answers private names from table.json until ctx
// ends.
func Run(ctx context.Context) {
	var ready string
	if instance := os.Getenv(instanceEnv); instance != "" {
		ready = readyPath(instance)
	}
	tables := &atomic.Pointer[table]{}
	tables.Store(&table{})
	var listens *listening
	var want wanted
	var seen *fileID
	var upstreams []netip.AddrPort
	var upstreamsAt time.Time
	var failing *string
	marked := false
	defer func() {
		if listens != nil {
			listens.stop()
		}
	}()
	for {
		reload(&want, &seen, &failing)
		relisten(ctx, want, &listens, tables, &failing)

		if upstreamsAt.IsZero() || time.Since(upstreamsAt) >= upstreamsEvery {
			upstreams = readUpstreams(want.Gateway)
			upstreamsAt = time.Now()
		}
		tables.Store(&table{
			Names:     want.Names,
			Callers:   want.Callers,
			Upstreams: upstreams,
		})

		if !marked && listens != nil && ready != "" {
			if err := os.WriteFile(ready, nil, 0o644); err != nil {
				warnOnce(&failing, "mark ready: "+cause(err).Error())
			} else {
				marked = true
			}
		}

		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func reload(want *wanted, seen **fileID, failing **string) {
	id, err := tableID()
	if err != nil || (*seen != nil && **seen == id) {
		return
	}
	loaded, err := load()
	if err != nil {
		warnOnce(failing, "read "+tableFile+": "+err.Error())
		return
	}
	*want = loaded
	*seen = &id
}

func relisten(ctx context.Context, want wanted, listens **listening, tables *atomic.Pointer[table], failing **string) {
	var place *listening
	if want.Gateway != nil && want.Subnet != nil {
		if clients, ok := parseSubnet(*want.Subnet); ok {
			place = &listening{gateway: *want.Gateway, clients: clients}
		}
	}
	here := *listens
	same := (place == nil && here == nil) ||
		(place != nil && here != nil && place.gateway == here.gateway && place.clients == here.clients)
	if same {
		return
	}
	// The old address goes first: the new one may be the same.
	if here != nil {
		here.stop()
		*listens = nil
	}
	if place == nil {
		return
	}
	started, err := listen(ctx, place.gateway, place.clients, tables)
	if err != nil {
		warnOnce(failing, err.Error())
		return
	}
	*listens = started
	*failing = nil
	slog.Info(fmt.Sprintf("private DNS on %s:%d", place.gateway, port))
}

func tableID() (fileID, error) {
	var stat unix.Stat_t
	if err := unix.Stat(tablePath(), &stat); err != nil {
		return fileID{}, err
	}
	return fileID{
		dev:   uint64(stat.Dev),
		ino:   uint64(stat.Ino),
		mtime: int64(stat.Mtim.Sec),
		nsec:  int64(stat.Mtim.Nsec),
	}, nil
}

func load() (wanted, error) {
	data, err := os.ReadFile(tablePath())
	if err != nil {
		return wanted{}, cause(err)
	}
	var loaded wanted
	if err := json.Unmarshal(data, &loaded); err != nil {
		return wanted{}, err
	}
	return loaded, nil
}

func listen(ctx context.Context, gateway netip.Addr, clients netip.Prefix, tables *atomic.Pointer[table]) (*listening, error) {
	addr := netip.AddrPortFrom(gateway, port)
	config := net.ListenConfig{Control: reuse}
	packet, err := config.ListenPacket(context.Background(), "udp4", addr.String())
	if err != nil {
		return nil, fmt.Errorf("listen on udp %s: %w", addr, opCause(err))
	}
	stream, err := config.Listen(context.Background(), "tcp4", addr.String())
	if err != nil {
		packet.Close()
		return nil, fmt.Errorf("listen on tcp %s: %w", addr, opCause(err))
	}
	udp := packet.(*net.UDPConn)
	tcp := stream.(*net.TCPListener)
	stop, cancel := context.WithCancel(ctx)
	context.AfterFunc(stop, func() {
		udp.Close()
		tcp.Close()
	})
	go serveUDP(stop, udp, clients, tables)
	go serveTCP(stop, tcp, clients, tables)
	return &listening{gateway: gateway, clients: clients, cancel: cancel, udp: udp, tcp: tcp}, nil
}

// reuse lets a new resolver listen beside the old one, so names answer through an upgrade.
func reuse(network, address string, raw syscall.RawConn) error {
	var set error
	err := raw.Control(func(fd uintptr) {
		set = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1)
		if set == nil {
			set = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
		}
	})
	if err != nil {
		return err
	}
	return set
}

// opCause drops what the listen error already says.
func opCause(err error) error {
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return opErr.Err
	}
	return err
}

func readUpstreams(gateway *netip.Addr) []netip.AddrPort {
	conf, _ := os.ReadFile(resolvConf)
	var upstreams []netip.AddrPort
	for line := range strings.Lines(string(conf)) {
		words := strings.Fields(line)
		if len(words) < 2 || words[0] != "nameserver" {
			continue
		}
		// A scoped IPv6 address, `fe80::1%eth0`, isn't taken.
		address, err := netip.ParseAddr(words[1])
		if err != nil || address.Zone() != "" {
			continue
		}
		if gateway != nil && address == *gateway {
			continue
		}
		upstreams = append(upstreams, netip.AddrPortFrom(address, port))
		if len(upstreams) == maxUpstreams {
			break
		}
	}
	return upstreams
}
