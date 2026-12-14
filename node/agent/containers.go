package agent

import (
	"strings"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

type class struct {
	Kind    proto.ContainerKind
	Service *string
	// A container renamed out of a new one's way still carries it.
	Version *string
}

func classify(labels map[string]string) (class, bool) {
	service := labels[proto.AppLabel]
	if _, ok := proto.ServiceOfApp(service); ok {
		class := class{Kind: proto.ContainerKindApp, Service: &service}
		if version := labels[proto.VersionLabel]; version != "" {
			class.Version = &version
		}
		return class, true
	}
	if _, ok := labels[proto.ProxyLabel]; ok {
		return class{Kind: proto.ContainerKindProxy}, true
	}
	return class{}, false
}

func labelIDs(labels map[string]string) proto.IDs {
	service, _ := labelID(labels, proto.ServiceIDLabel)
	deployment, _ := labelID(labels, proto.DeploymentIDLabel)
	return proto.IDs{Service: service, Deployment: deployment}
}

func labelID(labels map[string]string, key string) (uuid.UUID, bool) {
	value, ok := labels[key]
	if !ok {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(strings.TrimSpace(value))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}

func IsContainerID(id string) bool {
	return len(id) == 64 && isHex(id)
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f') {
			return false
		}
	}
	return true
}
