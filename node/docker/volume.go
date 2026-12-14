package docker

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"

	"github.com/moby/moby/client"
)

// ErrVolumeInUse is a volume Docker won't remove while a container uses it.
var ErrVolumeInUse = errors.New("in use by a container")

func (e *Engine) EnsureVolume(ctx context.Context, name string, labels map[string]string) error {
	_, err := e.docker.VolumeCreate(ctx, client.VolumeCreateOptions{
		Name:   name,
		Driver: "local",
		Labels: labels,
	})
	if err != nil {
		return api("create volume "+name, err)
	}
	return nil
}

func (e *Engine) VolumeExists(ctx context.Context, name string) (bool, error) {
	_, err := e.docker.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if err == nil {
		return true, nil
	}
	if notFound(err) {
		return false, nil
	}
	return false, api("inspect volume "+name, err)
}

func (e *Engine) RemoveVolume(ctx context.Context, name string) error {
	_, err := e.docker.VolumeRemove(ctx, name, client.VolumeRemoveOptions{})
	if err == nil || notFound(err) {
		return nil
	}
	if conflict(err) {
		return fmt.Errorf("volume %s is %w", name, ErrVolumeInUse)
	}
	return api("remove volume "+name, err)
}

// VolumeSizes is the bytes each volume holds, by name; one Docker can't measure is left out. The
// df `type` list keeps Docker from sizing every image and container too. This one request goes to
// the socket itself.
func (e *Engine) VolumeSizes(ctx context.Context) (map[string]int64, error) {
	const action = "measure volumes"
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", Socket)
	if err != nil {
		return nil, api(action, err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	// HTTP/1.0: Docker answers whole and closes, so the body is all that follows the headers.
	_, err = conn.Write([]byte("GET /system/df?type=volume&verbose=1 HTTP/1.0\r\nHost: docker\r\n\r\n"))
	if err != nil {
		return nil, api(action, err)
	}
	answer, err := io.ReadAll(conn)
	if err != nil {
		return nil, api(action, err)
	}
	bad := fmt.Errorf("%s: Docker answered %s", action, strings.ToValidUTF8(string(answer[:min(len(answer), 200)]), "\uFFFD"))
	split := bytes.Index(answer, []byte("\r\n\r\n"))
	if split < 0 {
		return nil, bad
	}
	head, body := answer[:split+4], answer[split+4:]
	if !bytes.HasPrefix(head, []byte("HTTP/1.0 200")) && !bytes.HasPrefix(head, []byte("HTTP/1.1 200")) {
		return nil, bad
	}
	var usage struct {
		VolumeUsage struct {
			Items []jsontext.Value
		}
	}
	if err := json.Unmarshal(body, &usage); err != nil {
		return nil, bad
	}
	// An item without a name or a size, or with a size that isn't a whole number of bytes (Docker
	// writes -1 for unknown), is left out.
	sizes := map[string]int64{}
	for _, raw := range usage.VolumeUsage.Items {
		var item struct {
			Name      *string
			UsageData struct {
				Size *int64
			}
		}
		if json.Unmarshal(raw, &item) != nil || item.Name == nil || item.UsageData.Size == nil || *item.UsageData.Size < 0 {
			continue
		}
		sizes[*item.Name] = *item.UsageData.Size
	}
	return sizes, nil
}
