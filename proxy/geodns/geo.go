// Package geodns answers DNS for the edge address: each visitor gets the edges nearest to them, by
// the country its resolver's client subnet, or else the resolver itself, is in.
package geodns

import (
	"errors"
	"io/fs"
	"net/netip"

	"github.com/oschwald/maxminddb-golang/v2"
)

// Locator places an address on the map; ok is false when it can't.
type Locator interface {
	Locate(addr netip.Addr) (lat float64, lon float64, ok bool)
	// Country is the address's ISO 3166 country code; ok is false when it can't say.
	Country(addr netip.Addr) (code string, ok bool)
}

// countries places an address at its country's centre, by a country database.
type countries struct {
	db *maxminddb.Reader
}

// nowhere places nothing: without a database every visitor is unplaced.
type nowhere struct{}

func (nowhere) Locate(netip.Addr) (float64, float64, bool) {
	return 0, 0, false
}

func (nowhere) Country(netip.Addr) (string, bool) {
	return "", false
}

// OpenLocator reads a country database (MaxMind DB format, such as DB-IP's Country Lite). Without
// the file, every address is unplaced.
func OpenLocator(path string) (Locator, error) {
	db, err := maxminddb.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nowhere{}, nil
	}
	if err != nil {
		return nil, err
	}
	return countries{db: db}, nil
}

func (c countries) Country(addr netip.Addr) (string, bool) {
	var code string
	if err := c.db.Lookup(addr.Unmap()).DecodePath(&code, "country", "iso_code"); err != nil || code == "" {
		return "", false
	}
	return code, true
}

func (c countries) Locate(addr netip.Addr) (float64, float64, bool) {
	code, ok := c.Country(addr)
	if !ok {
		return 0, 0, false
	}
	centre, ok := countryCentres[code]
	if !ok {
		return 0, 0, false
	}
	return centre[0], centre[1], true
}
