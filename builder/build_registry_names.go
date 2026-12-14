package main

import (
	"fmt"
	"strings"
)

type ImageRef struct {
	Repository string
	Tag        string
}

// parseImageRef reads `registry/repository:tag`.
func parseImageRef(image string) (ImageRef, error) {
	_, rest, ok := strings.Cut(image, "/")
	at := strings.LastIndex(rest, ":")
	if !ok || at < 0 {
		return ImageRef{}, fmt.Errorf("%q isn't an image reference this builder pushes", image)
	}
	return ImageRef{Repository: rest[:at], Tag: rest[at+1:]}, nil
}
