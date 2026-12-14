// Package builds hands build jobs to builders: claims, the source tarball, the log, the
// result, and the images to prune. A builder runs up to its `build_concurrency` builds at
// once, and says which with each claim.
package builds

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/githost"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
	"github.com/bigint/meridian/server/world"
)

// Handler serves the builders' routes.
type Handler struct {
	Store *store.Store
	Live  *hub.Hub
	Vault *vault.Vault
	Git   *githost.GitHub
	World *world.Worlds
}

// Routes is the builders' routes.
func (s *Handler) Routes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "POST " + proto.ClaimPath, Handler: s.asBuilder(s.handleClaim)},
		{Pattern: "GET " + proto.BuildsPath + "/{id}/source", Handler: s.asBuilder(s.handleSource)},
		{Pattern: "POST " + proto.BuildsPath + "/{id}/log", Handler: s.asBuilder(s.handleLog)},
		{Pattern: "POST " + proto.BuildsPath + "/{id}/finish", Handler: s.asBuilder(s.handleFinish)},
		{Pattern: "POST " + proto.PrunePath, Handler: s.asBuilder(s.handlePrune)},
		{Pattern: "POST " + proto.PrunedPath, Handler: s.asBuilder(s.handlePruned)},
	}
}

func imageRef(builder netip.Addr, project, service, deployment uuid.UUID) string {
	return fmt.Sprintf("%s:%d/%s:%s", builder, proto.RegistryPort,
		repository(project, service), tag(deployment))
}

// PullFrom is a built image at its builder's current address; any other image as it is.
func PullFrom(image string, builder netip.Addr) string {
	host, rest, ok := strings.Cut(image, "/")
	if !ok {
		return image
	}
	ours := false
	if at := strings.LastIndex(host, ":"); at >= 0 {
		ip, err := netip.ParseAddr(host[:at])
		ours = err == nil && ip.Is4() && host[at+1:] == strconv.Itoa(proto.RegistryPort)
	}
	if !ours {
		return image
	}
	return fmt.Sprintf("%s:%d/%s", builder, proto.RegistryPort, rest)
}

func repository(project, service uuid.UUID) string {
	return fmt.Sprintf("%s-%s", project, service)
}

func tag(deployment uuid.UUID) string {
	return "d" + deployment.String()
}

// withoutNul: Postgres text can't hold NUL, so each becomes U+FFFD.
func withoutNul(text string) string {
	return strings.ReplaceAll(text, "\x00", "�")
}

var errUnreadable = httpapi.ErrMessage(http.StatusBadRequest, "The request couldn't be read.")

// readJSON reads a body of at most max bytes as T, or answers 400.
func readJSON[T any](r *http.Request, max int) (T, error) {
	var value T
	body, err := httpapi.ReadBody(r, max)
	if err != nil {
		return value, errUnreadable
	}
	if err := json.Unmarshal(body, &value); err != nil {
		return value, errUnreadable
	}
	return value, nil
}

// builder is the server asking, and the address its registry is reached at.
type builder struct {
	Server  servers.Server
	Address netip.Addr
}

// asBuilder runs handle for a builder: 401 without the agent token, 403 for any other server.
func (s *Handler) asBuilder(handle func(http.ResponseWriter, *http.Request, builder) error) httpapi.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		server, err := servers.ServerFor(r.Context(), r.Header, s.Store)
		if err != nil {
			return httpapi.ErrInternal(err)
		}
		if server == nil {
			w.WriteHeader(http.StatusUnauthorized)
			return nil
		}
		if !server.HasRole(servers.RoleBuilder) {
			return httpapi.ErrMessage(http.StatusForbidden, "This server isn't a builder.")
		}
		address := netip.AddrFrom4([4]byte{127, 0, 0, 1})
		if server.PrivateAddress != nil {
			ip, err := netip.ParseAddr(*server.PrivateAddress)
			if err == nil && ip.Is4() {
				address = ip
			}
		}
		return handle(w, r, builder{Server: *server, Address: address})
	}
}

var errNoBuild = httpapi.ErrNotFound("build")

// claimed is the build in the path, 404 unless this builder claimed it.
func (s *Handler) claimed(r *http.Request, b builder) (deploy.Deployment, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return deploy.Deployment{}, errNoBuild
	}
	d, err := deploy.Get(r.Context(), s.Store.Read(), id)
	if err != nil {
		return deploy.Deployment{}, httpapi.ErrInternal(err)
	}
	if d == nil || d.BuilderID == nil || *d.BuilderID != b.Server.ID {
		return deploy.Deployment{}, errNoBuild
	}
	return *d, nil
}
