package proto

import (
	"strings"

	"github.com/google/uuid"
)

const (
	AppLabel          = "service"
	ProjectIDLabel    = "meridian.project"
	ServiceIDLabel    = "meridian.service"
	DeploymentIDLabel = "meridian.deployment"
	VersionLabel      = "meridian.version"
)

const ProxyName = "meridian-proxy"

// ProxyLabel: the agent finds proxies by it, even one taking over under another name during an
// upgrade.
const ProxyLabel = "meridian.proxy"

// ConnectorName: the proxy trusts its tunnel listener only from the IPs Docker's DNS gives for
// this name.
const ConnectorName = "cloudflared"

const appPrefix = "svc-"

func AppName(id uuid.UUID) string {
	return appPrefix + id.String()
}

// ServiceOfApp is the service an app name belongs to; false when it is none's.
func ServiceOfApp(app string) (uuid.UUID, bool) {
	rest, ok := strings.CutPrefix(app, appPrefix)
	if !ok {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(rest)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}

func ContainerName(app, version string) string {
	return app + "-" + version
}
