package main

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"strconv"
)

// listPage is how many names the registry is asked for at a time.
const listPage = 1000

// Page is a page of the catalog or of a repository's tags.
type Page struct {
	Repositories []string `json:"repositories"`
	Tags         []string `json:"tags"`
}

// Repositories is up to limit repository names.
func (r *Registry) Repositories(ctx context.Context, limit int) ([]string, error) {
	return r.Paged(ctx, "_catalog", limit)
}

// Tags is every tag of repository.
func (r *Registry) Tags(ctx context.Context, repository string) ([]string, error) {
	return r.Paged(ctx, repository+"/tags/list", math.MaxInt)
}

// Paged is up to limit names, listPage at a time.
func (r *Registry) Paged(ctx context.Context, path string, limit int) ([]string, error) {
	var all []string
	for {
		target, err := r.URL(path)
		if err != nil {
			return nil, err
		}
		target.RawQuery = "n=" + strconv.Itoa(listPage)
		if len(all) > 0 {
			target.RawQuery += "&last=" + url.QueryEscape(all[len(all)-1])
		}
		var page Page
		found, err := r.GetJSON(ctx, target, &page)
		if err != nil {
			return nil, err
		}
		if !found {
			return all, nil
		}
		// A page holds one or the other.
		names := append(page.Repositories, page.Tags...)
		full := len(names) >= listPage
		before := len(all)
		all = append(all, names...)
		if len(all) > limit {
			all = all[:limit]
		}
		// A page that adds nothing would ask for itself again.
		if !full || len(all) == limit || len(all) == before {
			return all, nil
		}
	}
}

// DeleteTag deletes only the tag, so a manifest another tag holds stays: false when there was no
// such tag.
func (r *Registry) DeleteTag(ctx context.Context, repository, tag string) (bool, error) {
	target, err := r.URL(repository + "/manifests/" + tag)
	if err != nil {
		return false, err
	}
	response, err := r.Send(ctx, http.MethodDelete, target)
	if err != nil {
		return false, err
	}
	switch response.StatusCode {
	case http.StatusAccepted, http.StatusOK:
		response.Body.Close()
		return true, nil
	case http.StatusNotFound:
		response.Body.Close()
		return false, nil
	}
	return false, statusError(http.MethodDelete, target, response)
}
