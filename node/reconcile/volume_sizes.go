package reconcile

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/bigint/meridian/proto"
)

const volumeSizesMeasureEvery = 5 * time.Minute

// volumeSizesLimit is as long as any other call to Docker may take. A disk too slow for it shows no
// sizes, but doesn't hold up every deploy after it. A variable, so tests needn't wait it out.
var volumeSizesLimit = 2 * time.Minute

// MeasureVolumes measures every few minutes, and at once when a unit with a volume changed, so a
// new one shows soon.
func (n *node) MeasureVolumes(desired *proto.Desired) {
	type measured struct {
		key, fingerprint, volume string
	}
	var units []measured
	for _, unit := range desired.Units {
		if _, ok := n.State.Units[unit.Key]; !ok || unit.VolumeID == nil {
			continue
		}
		units = append(units, measured{unit.Key, unit.Fingerprint, proto.VolumeName(*unit.VolumeID)})
	}
	seen := [][2]string{}
	for _, unit := range units {
		seen = append(seen, [2]string{unit.key, unit.fingerprint})
	}
	before := n.VolumesMeasured
	due := before == nil ||
		time.Since(before.At) >= volumeSizesMeasureEvery ||
		!slices.Equal(before.Units, seen)
	if !due {
		return
	}
	n.VolumesMeasured = &volumesMeasured{At: time.Now(), Units: seen}
	if len(units) == 0 {
		return
	}
	measuring, cancel := context.WithTimeout(context.Background(), volumeSizesLimit)
	defer cancel()
	sizes, err := n.Engine.VolumeSizes(measuring)
	if err != nil {
		slog.Warn("measure volumes: " + err.Error())
		return
	}
	n.VolumeSizes = nil
	for _, unit := range units {
		if bytes, ok := sizes[unit.volume]; ok {
			n.VolumeSizes = append(n.VolumeSizes, proto.VolumeSize{Key: unit.key, Bytes: bytes})
		}
	}
}
