package service

import (
	"strings"

	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

// Key is a service's unit key: replica 0, the only one.
func Key(serviceID uuid.UUID) string {
	return proto.AppName(serviceID) + "-0"
}

func ServiceOf(key string) (uuid.UUID, bool) {
	at := strings.LastIndexByte(key, '-')
	if at < 0 {
		return uuid.UUID{}, false
	}
	return proto.ServiceOfApp(key[:at])
}
