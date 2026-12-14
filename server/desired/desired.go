package desired

// A node's silence and a deployment's wait count from no earlier than when this process started
// (presence.HeardSince).

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/join"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
	"github.com/bigint/meridian/server/world"
)

// settingsError: the deployment's settings don't fit a unit.
func settingsError(deployment uuid.UUID) error {
	return fmt.Errorf("deployment %s: its settings don't fit a unit", deployment)
}

// wrap marks an error as desired state's.
func wrap(err error) error {
	return fmt.Errorf("desired state: %w", err)
}

// errUnreadable is a body that can't be read as what the route takes.
var errUnreadable = errors.New("unreadable")

// Handler serves the nodes' routes: their desired state, reports and volumes.
type Handler struct {
	Store   *store.Store
	Live    *hub.Hub
	Vault   *vault.Vault
	HTTP    *http.Client
	World   *world.Worlds
	Started *presence.Started
}

// Routes is the nodes' routes.
func (s *Handler) Routes() httpapi.Routes {
	routes := httpapi.Routes{
		{Pattern: "GET " + proto.ControlPath, Handler: s.handleControl},
		{Pattern: "GET " + proto.NodePath, Handler: s.handleNode},
		{Pattern: "PUT " + proto.NodePath, Handler: s.handleEnter},
		{Pattern: "POST " + proto.ReportsPath, Handler: s.handleReports},
	}
	return append(routes, s.volumeRoutes()...)
}

func (s *Handler) handleNode(w http.ResponseWriter, r *http.Request) error {
	server, err := servers.ServerFor(r.Context(), r.Header, s.Store)
	if err != nil {
		failed(w, "node: token check failed", err)
		return nil
	}
	if server == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	return httpapi.WriteJSON(w, http.StatusOK, proto.Placed{
		Server: server.ID,
		Subnet: subnetOf(server.NodeIndex),
	})
}

func subnetOf(nodeIndex *int64) *string {
	if nodeIndex == nil {
		return nil
	}
	subnet := join.Subnet(*nodeIndex)
	return &subnet
}

// handleEnter: the installer sends the server's key and private address, and gets its subnet.
func (s *Handler) handleEnter(w http.ResponseWriter, r *http.Request) error {
	server, err := servers.ServerFor(r.Context(), r.Header, s.Store)
	if err != nil {
		failed(w, "node: token check failed", err)
		return nil
	}
	if server == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	identity, err := readIdentity(r)
	if err != nil {
		refuse(w, http.StatusBadRequest, "The server's identity couldn't be read.")
		return nil
	}
	placed, err := join.Enter(r.Context(), s.Store, *server, identity, store.Now())
	if err != nil {
		switch {
		case errors.Is(err, join.ErrInvalid):
			refuse(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, join.ErrTaken), errors.Is(err, join.ErrFull), errors.Is(err, join.ErrAlone):
			refuse(w, http.StatusConflict, err.Error())
		default:
			failed(w, "node: enter", err)
		}
		return nil
	}
	s.Live.Publish(s.World.ServerTopics(server.ID))
	return httpapi.WriteJSON(w, http.StatusOK, placed)
}

func (s *Handler) handleReports(w http.ResponseWriter, r *http.Request) error {
	server, err := servers.ServerFor(r.Context(), r.Header, s.Store)
	if err != nil {
		failed(w, "reports: token check failed", err)
		return nil
	}
	if server == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	report, err := readReport(r)
	if err != nil {
		refuse(w, http.StatusBadRequest, "The report couldn't be read.")
		return nil
	}
	moved, err := record(r.Context(), s.Store, *server, report, store.Now(), *s.Started)
	if err != nil {
		failed(w, "reports: record", err)
		return nil
	}
	// Units are in the feed; this is the server's own row and its connectors.
	if moved {
		s.Live.Publish([]hub.Topic{hub.TopicServer(server.ID), hub.TopicFleet, hub.TopicSettings})
		// A connector that came or went may move where domains point.
		s.Live.KickCloudflare()
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// readIdentity reads an identity; a private address is IPv4.
func readIdentity(r *http.Request) (proto.Identity, error) {
	var identity proto.Identity
	body, err := httpapi.ReadBody(r, proto.MaxReportBytes)
	if err != nil {
		return identity, err
	}
	if err := json.Unmarshal(body, &identity); err != nil {
		return identity, err
	}
	if identity.PrivateAddress != nil && !identity.PrivateAddress.Is4() {
		return identity, errUnreadable
	}
	return identity, nil
}

// readReport reads a report: each unit has a status, and volume sizes are never negative.
func readReport(r *http.Request) (proto.Report, error) {
	var report proto.Report
	body, err := httpapi.ReadBody(r, proto.MaxReportBytes)
	if err != nil {
		return report, err
	}
	if err := json.Unmarshal(body, &report); err != nil {
		return report, err
	}
	for _, unit := range report.Units {
		if unit.Status == "" {
			return report, errUnreadable
		}
	}
	for _, v := range report.Volumes {
		if v.Bytes < 0 {
			return report, errUnreadable
		}
	}
	return report, nil
}

func refuse(w http.ResponseWriter, status int, message string) {
	_ = httpapi.WriteJSON(w, status, httpapi.Problems{Errors: []string{message}})
}

func failed(w http.ResponseWriter, what string, err error) {
	slog.Error(what, "error", err.Error())
	refuse(w, http.StatusInternalServerError, httpapi.MsgSomethingWrong)
}

// contains says whether an IPv4 address is in a subnet such as "10.0.4.0/22".
func contains(subnet string, ip netip.Addr) bool {
	prefix, err := netip.ParsePrefix(subnet)
	return err == nil && ip.Is4() && prefix.Contains(ip)
}
