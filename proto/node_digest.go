package proto

import (
	"bytes"
	"encoding/json/v2"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// ComputeFingerprint leaves VolumeFrom out; map keys are sorted so env order can't change it.
func (u Unit) ComputeFingerprint() string {
	u.Fingerprint = ""
	u.VolumeFrom = nil
	return SHA256Hex(digestJSON(u))
}

// ComputeRevision is as the fingerprint, with the lists whose order means nothing sorted.
func (d Desired) ComputeRevision() string {
	d.Revision = ""
	d.Units = slices.Clone(d.Units)
	slices.SortStableFunc(d.Units, func(a, b Unit) int {
		return strings.Compare(a.Key, b.Key)
	})
	d.Remove = slices.Clone(d.Remove)
	slices.Sort(d.Remove)
	d.DropVolumes = slices.Clone(d.DropVolumes)
	slices.SortFunc(d.DropVolumes, compareUUID)
	d.Exports = slices.Clone(d.Exports)
	slices.SortStableFunc(d.Exports, func(a, b Export) int {
		return compareUUID(a.Service, b.Service)
	})
	return SHA256Hex(digestJSON(d))
}

// digestJSON is the JSON of value with map keys sorted. It only holds strings, ints, and lists or
// maps of them, which always encode.
func digestJSON(value any) []byte {
	encoded, _ := json.Marshal(value, json.Deterministic(true))
	return encoded
}

// sameJSON reports whether a and b encode the same, which for these types means they are equal.
func sameJSON(a, b any) bool {
	return bytes.Equal(digestJSON(a), digestJSON(b))
}

func compareUUID(a, b uuid.UUID) int {
	return bytes.Compare(a[:], b[:])
}

// SameJSON reports whether a and b encode the same.
func SameJSON(a, b any) bool {
	return sameJSON(a, b)
}
