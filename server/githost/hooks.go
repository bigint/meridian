package githost

import (
	"context"
	"encoding/json/jsontext"
	"net/http"
	"strconv"
	"time"
)

// AppInfo is the App as GitHub describes it.
type AppInfo struct {
	Slug    string   `json:"slug"`
	Name    string   `json:"name"`
	HTMLURL string   `json:"html_url"`
	Owner   AppOwner `json:"owner"`
}

// AppOwner is the account that owns the App.
type AppOwner struct {
	Login string `json:"login"`
}

// Delivery is one attempt to send a webhook.
type Delivery struct {
	ID int64 `json:"id"`
	// The same for every attempt at one event.
	GUID        string    `json:"guid"`
	DeliveredAt time.Time `json:"delivered_at"`
	StatusCode  int       `json:"status_code"`
	Event       string    `json:"event"`
}

// Delivered says whether Meridian answered it with a 2xx.
func (d Delivery) Delivered() bool {
	return d.StatusCode >= 200 && d.StatusCode < 300
}

// AppInfo asks GitHub about the App the key belongs to.
func (g *GitHub) AppInfo(ctx context.Context, key AppKey) (AppInfo, error) {
	jwt, err := key.JWT()
	if err != nil {
		return AppInfo{}, err
	}
	info, err := changeJSON[AppInfo](ctx, g, http.MethodGet, endpoint("app"), jwt, nil)
	if err != nil {
		return AppInfo{}, err
	}
	if info == nil {
		return AppInfo{}, newError("GitHub answered with nothing.")
	}
	return *info, nil
}

// SetWebhook points the App's webhook at url, signed with secret.
func (g *GitHub) SetWebhook(ctx context.Context, key AppKey, url string, secret string) error {
	jwt, err := key.JWT()
	if err != nil {
		return err
	}
	// The fields are in this order so the body is written as it always has been.
	body := struct {
		ContentType string `json:"content_type"`
		InsecureSSL string `json:"insecure_ssl"`
		Secret      string `json:"secret"`
		URL         string `json:"url"`
	}{
		ContentType: "json",
		InsecureSSL: "0",
		Secret:      secret,
		URL:         url,
	}
	_, err = changeJSON[jsontext.Value](ctx, g, http.MethodPatch, endpoint("app", "hook", "config"), jwt, body)
	return err
}

// Deliveries lists the webhook's deliveries since then, newest first. The pages stop at the first
// with none that new.
func (g *GitHub) Deliveries(ctx context.Context, since time.Time) ([]Delivery, error) {
	u := endpoint("app", "hook", "deliveries")
	return getPages(ctx, g, u, asApp(), func(page []Delivery) []Delivery {
		var newer []Delivery
		for _, d := range page {
			if !d.DeliveredAt.Before(since) {
				newer = append(newer, d)
			}
		}
		return newer
	})
}

// Redeliver asks GitHub to send a delivery again.
func (g *GitHub) Redeliver(ctx context.Context, deliveryID int64) error {
	u := endpoint("app", "hook", "deliveries", strconv.FormatInt(deliveryID, 10), "attempts")
	key, err := g.appKey()
	if err != nil {
		return err
	}
	jwt, err := key.JWT()
	if err != nil {
		return err
	}
	_, err = changeJSON[jsontext.Value](ctx, g, http.MethodPost, u, jwt, nil)
	return err
}
