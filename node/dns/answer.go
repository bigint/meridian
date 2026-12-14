// Anything that isn't a single query is ignored, never answered with a guess.

package dns

import (
	"net/netip"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	mdns "github.com/miekg/dns"

	"github.com/bigint/meridian/proto"
)

// Short: copies come and go with deploys.
const answerTTL = 5

const (
	// EDNS flag-day value: needs no fragments.
	maxUDPPayload = 1232
	minUDPPayload = 512
)

// reply is what to do with a query: answer it with answer, forward it, or ignore it when neither.
func reply(message []byte, table *table, client netip.Addr, udp bool) (answer []byte, forward bool) {
	query := new(mdns.Msg)
	if err := query.Unpack(message); err != nil {
		return nil, false
	}
	if query.Response || query.Opcode != mdns.OpcodeQuery {
		return nil, false
	}
	project, known := projectOf(client, table)
	if len(query.Question) == 1 {
		question := query.Question[0]
		addresses, ok := private(question.Name, table, project, known)
		if !ok {
			return nil, true
		}
		return answerFrom(query, question, addresses, udp), false
	}
	// Several questions: no resolver answers that, and a private name must not leave the node.
	for _, question := range query.Question {
		if _, ok := private(question.Name, table, project, known); ok {
			return nil, false
		}
	}
	return nil, true
}

// servfail fails fast, so the client retries now instead of waiting out its timeout; nil when the
// message isn't a query.
func servfail(message []byte) []byte {
	query := new(mdns.Msg)
	if err := query.Unpack(message); err != nil {
		return nil
	}
	if query.Response || query.Opcode != mdns.OpcodeQuery {
		return nil
	}
	response := responseTo(query)
	response.Rcode = mdns.RcodeServerFailure
	response.Question = append([]mdns.Question(nil), query.Question...)
	packed, err := response.Pack()
	if err != nil {
		return nil
	}
	return packed
}

func projectOf(client netip.Addr, table *table) (uuid.UUID, bool) {
	client = client.Unmap()
	if !client.Is4() {
		return uuid.Nil, false
	}
	project, ok := table.Callers[client]
	return project, ok
}

// private is whether the name is in the private zone, and the addresses the caller's project has
// for it.
func private(name string, table *table, project uuid.UUID, known bool) ([]netip.Addr, bool) {
	labels := labelsOf(name)
	for i, label := range labels {
		labels[i] = lowerASCII(strings.ToValidUTF8(label, string(utf8.RuneError)))
	}
	joined := strings.Join(labels, ".")
	if joined != proto.PrivateZone && !strings.HasSuffix(joined, "."+proto.PrivateZone) {
		return nil, false
	}
	if !known {
		return nil, true
	}
	return table.Names[project][joined], true
}

// labelsOf is a name's labels as their raw bytes, undoing the escapes the presentation form uses.
func labelsOf(name string) []string {
	var labels []string
	var label []byte
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c == '\\' && i+3 < len(name) && isDigit(name[i+1]) && isDigit(name[i+2]) && isDigit(name[i+3]):
			value := int(name[i+1]-'0')*100 + int(name[i+2]-'0')*10 + int(name[i+3]-'0')
			label = append(label, byte(value))
			i += 3
		case c == '\\' && i+1 < len(name):
			label = append(label, name[i+1])
			i++
		case c == '.':
			labels = append(labels, string(label))
			label = nil
		default:
			label = append(label, c)
		}
	}
	if len(label) > 0 {
		labels = append(labels, string(label))
	}
	return labels
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func responseTo(query *mdns.Msg) *mdns.Msg {
	response := new(mdns.Msg)
	response.Id = query.Id
	response.Response = true
	response.Opcode = mdns.OpcodeQuery
	response.RecursionDesired = query.RecursionDesired
	response.RecursionAvailable = true
	response.CheckingDisabled = query.CheckingDisabled
	response.Compress = true
	if query.IsEdns0() != nil {
		response.SetEdns0(maxUDPPayload, false)
	}
	return response
}

// answerFrom answers from the table; nil when the answer won't encode. Too large for UDP: sent
// empty and truncated, so the client asks again over TCP.
func answerFrom(query *mdns.Msg, question mdns.Question, addresses []netip.Addr, udp bool) []byte {
	response := responseTo(query)
	response.Authoritative = true
	response.Question = []mdns.Question{question}
	if len(addresses) == 0 {
		response.Rcode = mdns.RcodeNameError
	} else if question.Qtype == mdns.TypeA && question.Qclass == mdns.ClassINET {
		for _, address := range addresses {
			response.Answer = append(response.Answer, &mdns.A{
				Hdr: mdns.RR_Header{Name: question.Name, Rrtype: mdns.TypeA, Class: mdns.ClassINET, Ttl: answerTTL},
				A:   address.AsSlice(),
			})
		}
	}
	encoded, err := response.Pack()
	if err != nil {
		return nil
	}
	limit := maxMessage
	if udp {
		limit = minUDPPayload
		if opt := query.IsEdns0(); opt != nil {
			limit = max(int(opt.UDPSize()), minUDPPayload)
		}
	}
	if len(encoded) <= limit {
		return encoded
	}
	response.Answer = nil
	response.Truncated = true
	encoded, err = response.Pack()
	if err != nil {
		return nil
	}
	return encoded
}
