package proto

import "strings"

// ImageRef is an image reference split at the last `:` after the last `/`, with any `@digest`.
type ImageRef struct {
	Repo   string
	Tag    string
	Digest *string
}

// ParseImageRef splits reference into its parts.
func ParseImageRef(reference string) ImageRef {
	rest, digest, pinned := strings.Cut(reference, "@")
	slash := strings.LastIndex(rest, "/") + 1
	image := ImageRef{Repo: rest, Tag: "latest"}
	if colon := strings.LastIndex(rest[slash:], ":"); colon >= 0 {
		image.Repo = rest[:slash+colon]
		image.Tag = rest[slash+colon+1:]
	}
	if pinned {
		image.Digest = &digest
	}
	return image
}

// Pinned is by digest when there is one: anyone who can push can move a tag.
func (r ImageRef) Pinned() string {
	if r.Digest != nil {
		return r.Repo + "@" + *r.Digest
	}
	return r.Repo + ":" + r.Tag
}
