// Only an answer from the resolver asked, to the query sent, is taken.

package dns

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"time"
)

const (
	upstreamTimeout = 2 * time.Second
	maxMessage      = 1<<16 - 1
	headerSize      = 12
)

// forwardUDP is the first upstream's answer; nil when none answered.
func forwardUDP(query []byte, upstreams []netip.AddrPort) []byte {
	for _, upstream := range upstreams {
		if answer, err := askUDP(query, upstream); err == nil {
			return answer
		}
	}
	return nil
}

// forwardTCP is the first upstream's answer; nil when none answered.
func forwardTCP(query []byte, upstreams []netip.AddrPort) []byte {
	for _, upstream := range upstreams {
		if answer, err := askTCP(query, upstream); err == nil {
			return answer
		}
	}
	return nil
}

func askUDP(query []byte, upstream netip.AddrPort) ([]byte, error) {
	deadline := time.Now().Add(upstreamTimeout)
	conn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(upstream))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	if _, err := conn.Write(query); err != nil {
		return nil, err
	}
	buf := make([]byte, maxMessage)
	for {
		length, err := conn.Read(buf)
		if err != nil {
			return nil, err
		}
		answer := buf[:length]
		if answers(query, answer) {
			return bytes.Clone(answer), nil
		}
	}
}

func askTCP(query []byte, upstream netip.AddrPort) ([]byte, error) {
	deadline := time.Now().Add(upstreamTimeout)
	dialer := net.Dialer{Deadline: deadline}
	conn, err := dialer.Dial("tcp", upstream.String())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	if err := writeMessage(conn, query); err != nil {
		return nil, err
	}
	answer, err := readMessage(conn)
	if err != nil {
		return nil, err
	}
	if !answers(query, answer) {
		return nil, errors.New("not the answer to the query")
	}
	return answer, nil
}

func answers(query []byte, answer []byte) bool {
	return len(answer) >= headerSize &&
		len(query) >= 2 &&
		query[0] == answer[0] && query[1] == answer[1] &&
		answer[2]&0x80 != 0
}

func readMessage(conn net.Conn) ([]byte, error) {
	var prefix [2]byte
	if _, err := io.ReadFull(conn, prefix[:]); err != nil {
		return nil, err
	}
	length := int(binary.BigEndian.Uint16(prefix[:]))
	if length < headerSize {
		return nil, errors.New("shorter than a DNS header")
	}
	message := make([]byte, length)
	if _, err := io.ReadFull(conn, message); err != nil {
		return nil, err
	}
	return message, nil
}

func writeMessage(conn net.Conn, message []byte) error {
	if len(message) > maxMessage {
		return errors.New("longer than a DNS message")
	}
	framed := make([]byte, 0, len(message)+2)
	framed = binary.BigEndian.AppendUint16(framed, uint16(len(message)))
	framed = append(framed, message...)
	_, err := conn.Write(framed)
	return err
}
