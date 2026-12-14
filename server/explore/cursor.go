package explore

import (
	"encoding/base64"
	"encoding/binary"
	"strings"

	"github.com/bigint/meridian/server/model"
)

// Bounds how far a crafted cursor can make a page read.
const maxDup = maxLimit

var b64 = base64.RawURLEncoding.Strict()

// cursor is a page's last row. Dup counts rows identical in every column already returned, so
// each comes once.
type cursor struct {
	Ts   int64
	Hash uint64
	Dup  uint16
}

// Encode is the cursor as the web sends it back in before.
func (c cursor) Encode() string {
	var b [18]byte
	binary.BigEndian.PutUint64(b[:8], uint64(c.Ts))
	binary.BigEndian.PutUint64(b[8:16], c.Hash)
	binary.BigEndian.PutUint16(b[16:], c.Dup)
	return b64.EncodeToString(b[:])
}

func decodeCursor(s string) (cursor, error) {
	bad := model.QueryError{Code: model.QueryErrorCodePage, Message: "before isn't a cursor from an earlier page"}
	// Go's decoder skips line breaks; a cursor never has them.
	if strings.ContainsAny(s, "\r\n") {
		return cursor{}, bad
	}
	b, err := b64.DecodeString(s)
	if err != nil || len(b) != 18 {
		return cursor{}, bad
	}
	dup := binary.BigEndian.Uint16(b[16:])
	if dup < 1 || dup > maxDup {
		return cursor{}, bad
	}
	return cursor{
		Ts:   int64(binary.BigEndian.Uint64(b[:8])),
		Hash: binary.BigEndian.Uint64(b[8:16]),
		Dup:  dup,
	}, nil
}
