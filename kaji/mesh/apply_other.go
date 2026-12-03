//go:build !linux

package mesh

import (
	"context"
	"errors"

	"github.com/bigint/meridian/kaji/nodeapi"
)

// Apply needs Linux: the mesh is WireGuard on a Linux server.
func Apply(context.Context, nodeapi.Mesh, string) error {
	return errors.New("mesh: Meridian's mesh needs Linux")
}
