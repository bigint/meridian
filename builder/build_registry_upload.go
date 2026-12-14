package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"
)

const uploadTimeout = 30 * time.Minute

// HasBlob says whether the repository already holds the blob.
func (r *Registry) HasBlob(ctx context.Context, repository, digest string) (bool, error) {
	target, err := r.URL(repository + "/blobs/" + digest)
	if err != nil {
		return false, err
	}
	response, err := r.Send(ctx, http.MethodHead, target)
	if err != nil {
		return false, err
	}
	switch response.StatusCode {
	case http.StatusOK:
		response.Body.Close()
		return true, nil
	case http.StatusNotFound:
		response.Body.Close()
		return false, nil
	}
	return false, statusError(http.MethodHead, target, response)
}

// UploadBlob uploads the file at path, of size bytes, in one go.
func (r *Registry) UploadBlob(ctx context.Context, repository, digest, path string, size int64) error {
	start, err := r.URL(repository + "/blobs/uploads/")
	if err != nil {
		return err
	}
	response, err := r.Send(ctx, http.MethodPost, start)
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusAccepted {
		return statusError(http.MethodPost, start, response)
	}
	location := response.Header.Get("Location")
	response.Body.Close()
	target, err := start.Parse(location)
	if err != nil {
		return addressError(location)
	}
	if target.RawQuery != "" {
		target.RawQuery += "&"
	}
	target.RawQuery += "digest=" + url.QueryEscape(digest)

	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("opening %s: %w", path, err)
	}
	defer file.Close()
	response, err = r.Do(ctx, http.MethodPut, target, uploadTimeout, file, "application/octet-stream", size)
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusCreated {
		return statusError(http.MethodPut, target, response)
	}
	response.Body.Close()
	return nil
}

// PutManifest puts a manifest or an index under reference, a tag or a digest.
func (r *Registry) PutManifest(ctx context.Context, repository, reference, mediaType string, body []byte) error {
	target, err := r.URL(repository + "/manifests/" + reference)
	if err != nil {
		return err
	}
	response, err := r.Do(ctx, http.MethodPut, target, registryRequestTimeout, bytes.NewReader(body), mediaType, -1)
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusCreated {
		return statusError(http.MethodPut, target, response)
	}
	response.Body.Close()
	return nil
}
