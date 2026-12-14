package desired

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/vault"
)

// handleCertificate gives an edge one issued certificate and its key: 404 to a server that takes
// no visitors, or for a name with none.
func (s *Handler) handleCertificate(w http.ResponseWriter, r *http.Request) error {
	server := s.node(w, r, "certificate")
	if server == nil {
		return nil
	}
	if !server.IsEdge() || server.PublicIPv4 == nil {
		w.WriteHeader(http.StatusNotFound)
		return nil
	}
	name := r.PathValue("name")
	var out proto.Certificate
	var sealed []byte
	err := s.Store.Read().QueryRow(r.Context(),
		`SELECT name, serial, chain_pem, key FROM certificates
		 WHERE name = $1 AND chain_pem IS NOT NULL AND not_after > now()`, name).
		Scan(&out.Name, &out.Serial, &out.ChainPEM, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		w.WriteHeader(http.StatusNotFound)
		return nil
	}
	if err != nil {
		failed(w, "certificate: read", err)
		return nil
	}
	key, err := s.Vault.OpenString(vault.BindingCertificateKey(out.Name), sealed)
	if err != nil {
		failed(w, "certificate: open the key", err)
		return nil
	}
	out.KeyPEM = key
	w.Header().Set("Cache-Control", "no-store")
	return httpapi.WriteJSON(w, http.StatusOK, out)
}
