// Package cloudflare serves Meridian's services through Cloudflare: one
// tunnel, whose connector runs beside Torii on every node, and a DNS record
// for each service's domains pointing at it. Torii sends a request that
// reached a node its service doesn't run on to the node it runs on, over the
// mesh. Cloudflare terminates TLS at its edge.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// apiURL is Cloudflare's API.
const apiURL = "https://api.cloudflare.com/client/v4"

// maxBody is the largest answer read.
const maxBody = 4 << 20

// Client calls Cloudflare's API with one API token.
type Client struct {
	Token string
	HTTP  *http.Client // nil: a client with a 30s timeout
}

// Error is an answer Cloudflare refused. Its message is Cloudflare's own,
// and never carries the token.
type Error struct {
	Status   int
	Code     int // Cloudflare's first error code, if any
	Messages []string
}

func (e *Error) Error() string {
	if len(e.Messages) == 0 {
		return fmt.Sprintf("Cloudflare answered %d", e.Status)
	}
	return "Cloudflare: " + strings.Join(e.Messages, "; ")
}

// IsNotFound says whether err is Cloudflare saying the thing isn't there.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

type envelope struct {
	Success bool `json:"success"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Result json.RawMessage `json:"result"`
}

func (c *Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// do calls method path with body as JSON, and decodes the answer's result
// into out, unless out is nil.
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, apiURL+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.client().Do(req)
	if err != nil {
		// The URL holds no secret; the token is only in a header.
		return fmt.Errorf("cloudflare: can't be reached: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return fmt.Errorf("cloudflare: the answer couldn't be read: %w", err)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return &Error{Status: res.StatusCode}
	}
	if res.StatusCode >= 300 || !env.Success {
		e := &Error{Status: res.StatusCode}
		for _, x := range env.Errors {
			if e.Code == 0 {
				e.Code = x.Code
			}
			e.Messages = append(e.Messages, x.Message)
		}
		return e
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(env.Result, out)
}

// Zone is a DNS zone the token can see.
type Zone struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Account struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"account"`
}

// zonesPage is how many zones one ListZones call asks for.
const zonesPage = 50

// ListZones is every zone the token can see, at most 1,000.
func (c *Client) ListZones(ctx context.Context) ([]Zone, error) {
	var all []Zone
	for page := 1; page <= 20; page++ {
		var zones []Zone
		q := url.Values{"per_page": {fmt.Sprint(zonesPage)}, "page": {fmt.Sprint(page)}}
		if err := c.do(ctx, http.MethodGet, "/zones?"+q.Encode(), nil, &zones); err != nil {
			return nil, err
		}
		all = append(all, zones...)
		if len(zones) < zonesPage {
			break
		}
	}
	return all, nil
}

// FindZone is the zone named name, such as example.com.
func (c *Client) FindZone(ctx context.Context, name string) (Zone, error) {
	var zones []Zone
	if err := c.do(ctx, http.MethodGet, "/zones?name="+url.QueryEscape(name), nil, &zones); err != nil {
		return Zone{}, err
	}
	for _, z := range zones {
		if strings.EqualFold(z.Name, name) {
			return z, nil
		}
	}
	return Zone{}, &Error{Status: http.StatusNotFound, Messages: []string{
		fmt.Sprintf("%s isn't a zone the token can see; give the token Zone · Zone · Read on it", name)}}
}

// Tunnel is a Cloudflare Tunnel, as its status reads.
type Tunnel struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Status      string       `json:"status"` // inactive, healthy, degraded or down
	Connections []connection `json:"connections"`
	DeletedAt   *time.Time   `json:"deleted_at"`
}

type connection struct {
	ColoName string `json:"colo_name"`
}

func tunnelsPath(account string) string {
	return "/accounts/" + url.PathEscape(account) + "/cfd_tunnel"
}

// CreateTunnel makes a tunnel whose configuration Cloudflare keeps, so its
// connector needs only the token.
func (c *Client) CreateTunnel(ctx context.Context, account, name string) (Tunnel, error) {
	var t Tunnel
	err := c.do(ctx, http.MethodPost, tunnelsPath(account), map[string]any{"name": name, "config_src": "cloudflare"}, &t)
	return t, err
}

// FindTunnel is the account's tunnel named name that isn't deleted; ok is
// false when there is none.
func (c *Client) FindTunnel(ctx context.Context, account, name string) (Tunnel, bool, error) {
	var ts []Tunnel
	q := url.Values{"name": {name}, "is_deleted": {"false"}}
	if err := c.do(ctx, http.MethodGet, tunnelsPath(account)+"?"+q.Encode(), nil, &ts); err != nil {
		return Tunnel{}, false, err
	}
	for _, t := range ts {
		if t.Name == name && t.DeletedAt == nil {
			return t, true, nil
		}
	}
	return Tunnel{}, false, nil
}

// GetTunnel reads a tunnel's status and connections.
func (c *Client) GetTunnel(ctx context.Context, account, id string) (Tunnel, error) {
	var t Tunnel
	err := c.do(ctx, http.MethodGet, tunnelsPath(account)+"/"+url.PathEscape(id), nil, &t)
	return t, err
}

// TunnelToken is the token a connector runs the tunnel with.
func (c *Client) TunnelToken(ctx context.Context, account, id string) (string, error) {
	var token string
	err := c.do(ctx, http.MethodGet, tunnelsPath(account)+"/"+url.PathEscape(id)+"/token", nil, &token)
	return token, err
}

// ConfigureTunnel sends every request the tunnel takes to origin, which
// routes it by its Host.
func (c *Client) ConfigureTunnel(ctx context.Context, account, id, origin string) error {
	body := map[string]any{"config": map[string]any{
		"ingress": []map[string]any{{"service": origin}},
	}}
	return c.do(ctx, http.MethodPut, tunnelsPath(account)+"/"+url.PathEscape(id)+"/configurations", body, nil)
}

// DeleteTunnel cuts the tunnel's connections, then deletes it. A tunnel
// already gone is no error.
func (c *Client) DeleteTunnel(ctx context.Context, account, id string) error {
	base := tunnelsPath(account) + "/" + url.PathEscape(id)
	if err := c.do(ctx, http.MethodDelete, base+"/connections", nil, nil); err != nil && !IsNotFound(err) {
		return err
	}
	if err := c.do(ctx, http.MethodDelete, base, nil, nil); err != nil && !IsNotFound(err) {
		return err
	}
	return nil
}

// TunnelTarget is the name a CNAME points at to send its traffic to tunnel id.
func TunnelTarget(id string) string { return id + ".cfargotunnel.com" }

// Record is a DNS record.
type Record struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Comment string `json:"comment"`
}

func recordsPath(zone string) string { return "/zones/" + url.PathEscape(zone) + "/dns_records" }

// recordComment marks the records Meridian made.
const recordComment = "Made by Meridian"

// FindRecord is the zone's record named name, of any type; ok is false when
// there is none.
func (c *Client) FindRecord(ctx context.Context, zone, name string) (Record, bool, error) {
	var rs []Record
	if err := c.do(ctx, http.MethodGet, recordsPath(zone)+"?name="+url.QueryEscape(name), nil, &rs); err != nil {
		return Record{}, false, err
	}
	for _, r := range rs {
		if strings.EqualFold(r.Name, name) {
			return r, true, nil
		}
	}
	return Record{}, false, nil
}

// PutCNAME makes or, given its id, changes a proxied CNAME from name to
// content.
func (c *Client) PutCNAME(ctx context.Context, zone, id, name, content string) (Record, error) {
	body := map[string]any{"type": "CNAME", "name": name, "content": content, "proxied": true, "ttl": 1, "comment": recordComment}
	var r Record
	if id == "" {
		return r, c.do(ctx, http.MethodPost, recordsPath(zone), body, &r)
	}
	return r, c.do(ctx, http.MethodPatch, recordsPath(zone)+"/"+url.PathEscape(id), body, &r)
}

// DeleteRecord deletes a record; one already gone is no error.
func (c *Client) DeleteRecord(ctx context.Context, zone, id string) error {
	if err := c.do(ctx, http.MethodDelete, recordsPath(zone)+"/"+url.PathEscape(id), nil, nil); err != nil && !IsNotFound(err) {
		return err
	}
	return nil
}
