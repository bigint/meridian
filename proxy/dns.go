// DNS for the edge address, on a nameserver edge: UDP and TCP on port 53.

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/proxy/geodns"
)

const (
	// Queries a second from one address before the rest are dropped.
	dnsPerSecond = 50
	dnsReaders   = 4
	// A query, EDNS included, fits; anything larger is no query of ours.
	dnsMaxMessage = 4096
	tcpIdle       = 10 * time.Second
	tcpQueries    = 64
)

// Zone is what this server answers DNS for; nil when it isn't a nameserver.
type Zone struct {
	ns atomic.Pointer[proto.Nameserver]
}

func newZone(peering proto.Peering) *Zone {
	zone := &Zone{}
	zone.Set(peering)
	return zone
}

func (z *Zone) Set(peering proto.Peering) {
	if !peering.Public {
		z.ns.Store(nil)
		return
	}
	z.ns.Store(peering.Nameserver)
}

func (z *Zone) Get() *proto.Nameserver {
	return z.ns.Load()
}

// DNSServer answers on both its sockets until closed.
type DNSServer struct {
	udp     net.PacketConn
	tcp     net.Listener
	limiter *geodns.Limiter
	closing sync.Once
	done    chan struct{}
}

func listenDNS(addr netip.AddrPort) (*DNSServer, error) {
	config := net.ListenConfig{Control: reusePort}
	udp, err := config.ListenPacket(context.Background(), "udp4", addr.String())
	if err != nil {
		return nil, err
	}
	tcp, err := listen(addr)
	if err != nil {
		udp.Close()
		return nil, err
	}
	return &DNSServer{udp: udp, tcp: tcp, limiter: geodns.NewLimiter(dnsPerSecond), done: make(chan struct{})}, nil
}

func (s *DNSServer) Serve(zone *Zone, locator geodns.Locator) {
	for range dnsReaders {
		go s.serveUDP(zone, locator)
	}
	go s.serveTCP(zone, locator)
}

func (s *DNSServer) Close() {
	s.closing.Do(func() {
		close(s.done)
		s.udp.Close()
		s.tcp.Close()
	})
}

func (s *DNSServer) closed() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *DNSServer) serveUDP(zone *Zone, locator geodns.Locator) {
	conn := s.udp.(*net.UDPConn)
	buffer := make([]byte, dnsMaxMessage)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buffer)
		if err != nil {
			if s.closed() || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		client := from.Addr().Unmap()
		if !s.limiter.Allow(client, time.Now()) {
			continue
		}
		answer := geodns.Answer(buffer[:n], client, zone.Get(), locator, true)
		if answer != nil {
			_, _ = conn.WriteToUDPAddrPort(answer, from)
		}
	}
}

func (s *DNSServer) serveTCP(zone *Zone, locator geodns.Locator) {
	for {
		conn, err := s.tcp.Accept()
		if err != nil {
			if s.closed() || errors.Is(err, net.ErrClosed) {
				return
			}
			if outOfFDs(err) {
				slog.Warn("DNS accept failed", "error", err)
				time.Sleep(acceptBackoff)
			}
			continue
		}
		go s.answerTCP(conn, zone, locator)
	}
}

// answerTCP answers queries on one connection, each with its two-byte length, until it idles.
func (s *DNSServer) answerTCP(conn net.Conn, zone *Zone, locator geodns.Locator) {
	defer conn.Close()
	client := peerAddr(conn.RemoteAddr().String())
	var length [2]byte
	for range tcpQueries {
		_ = conn.SetDeadline(time.Now().Add(tcpIdle))
		if _, err := io.ReadFull(conn, length[:]); err != nil {
			return
		}
		size := binary.BigEndian.Uint16(length[:])
		if size == 0 || int(size) > dnsMaxMessage {
			return
		}
		message := make([]byte, size)
		if _, err := io.ReadFull(conn, message); err != nil {
			return
		}
		if !s.limiter.Allow(client, time.Now()) {
			return
		}
		answer := geodns.Answer(message, client, zone.Get(), locator, false)
		if answer == nil {
			return
		}
		out := make([]byte, 2+len(answer))
		binary.BigEndian.PutUint16(out, uint16(len(answer)))
		copy(out[2:], answer)
		if _, err := conn.Write(out); err != nil {
			return
		}
	}
}
