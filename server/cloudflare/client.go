package cloudflare

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const apiBase = "https://api.cloudflare.com/client/v4"
const zonesPage = 50

// Cloudflare's own limit.
const recordsPage = 5_000_000
const recordComment = "Made by Meridian"

// client calls Cloudflare's API with one token.
type client struct {
	token string
	http  *http.Client
}

func newClient(token string, h *http.Client) *client {
	return &client{token: token, http: h}
}

// apiTunnel is a tunnel as Cloudflare's API shows it.
type apiTunnel struct {
	ID          string       `json:"id"`
	Status      string       `json:"status"`
	Connections []connection `json:"connections"`
	// Set, to anything but null, once the tunnel is deleted.
	DeletedAt jsontext.Value `json:"deleted_at"`
}

type connection struct {
	// One per cloudflared run, new each time it starts.
	ClientID           string `json:"client_id"`
	IsPendingReconnect bool   `json:"is_pending_reconnect"`
}

// connectors is each connector the tunnel has, by client id, and whether any of its connections
// serves.
func (t *apiTunnel) connectors() map[string]bool {
	connectors := map[string]bool{}
	for _, c := range t.Connections {
		if c.ClientID == "" {
			continue
		}
		connectors[c.ClientID] = connectors[c.ClientID] || !c.IsPendingReconnect
	}
	return connectors
}

func (t *apiTunnel) deleted() bool {
	return len(t.DeletedAt) > 0 && string(t.DeletedAt) != "null"
}

type record struct {
	ID      string `json:"id"`
	Kind    string `json:"type"`
	Content string `json:"content"`
	Comment string `json:"comment"`
	Proxied bool   `json:"proxied"`
}

type envelope struct {
	Success bool            `json:"success"`
	Errors  []envelopeError `json:"errors"`
	Result  jsontext.Value  `json:"result"`
}

type envelopeError struct {
	Message string `json:"message"`
}

// apiURL is the API's address with these path segments under it, each escaped.
func apiURL(segments []string, query [][2]string) string {
	var out strings.Builder
	out.WriteString(apiBase)
	for _, segment := range segments {
		out.WriteString("/")
		out.WriteString(url.PathEscape(segment))
	}
	for i, pair := range query {
		if i == 0 {
			out.WriteString("?")
		} else {
			out.WriteString("&")
		}
		out.WriteString(url.QueryEscape(pair[0]))
		out.WriteString("=")
		out.WriteString(url.QueryEscape(pair[1]))
	}
	return out.String()
}

func tunnelsURL(account string, rest []string, query [][2]string) string {
	return apiURL(append([]string{"accounts", account, "cfd_tunnel"}, rest...), query)
}

func recordsURL(zone string, rest []string, query [][2]string) string {
	return apiURL(append([]string{"zones", zone, "dns_records"}, rest...), query)
}

// call sends one request and returns the envelope's result, or an *Error when Cloudflare refuses.
func (c *client) call(ctx context.Context, method string, address string, body any) (jsontext.Value, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body, json.Deterministic(true))
		if err != nil {
			return nil, httpError(err)
		}
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, address, reader)
	if err != nil {
		return nil, httpError(err)
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	// The URL holds no secret; the token is only in a header.
	response, err := c.http.Do(request)
	if err != nil {
		return nil, httpError(err)
	}
	defer response.Body.Close()
	status := response.StatusCode
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, readError(err)
	}
	var answer envelope
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, &Error{Status: status, Messages: []string{}}
	}
	if status >= 300 || !answer.Success {
		refusal := &Error{Status: status, Messages: []string{}}
		for _, e := range answer.Errors {
			refusal.Messages = append(refusal.Messages, e.Message)
		}
		return nil, refusal
	}
	return answer.Result, nil
}

// fetch reads the answer's result as a T; a missing or null result doesn't read.
func fetch[T any](ctx context.Context, c *client, method string, address string, body any) (T, error) {
	var out T
	result, err := c.call(ctx, method, address, body)
	if err != nil {
		return out, err
	}
	if len(result) == 0 || string(result) == "null" {
		return out, resultError(errors.New("the result is null"))
	}
	if err := json.Unmarshal(result, &out); err != nil {
		return out, resultError(err)
	}
	return out, nil
}

func (c *client) listZones(ctx context.Context) ([]zone, error) {
	all := []zone{}
	for page := 1; ; page++ {
		address := apiURL([]string{"zones"}, [][2]string{
			{"page", strconv.Itoa(page)},
			{"per_page", strconv.Itoa(zonesPage)},
		})
		zones, err := fetch[[]zone](ctx, c, http.MethodGet, address, nil)
		if err != nil {
			return nil, err
		}
		all = append(all, zones...)
		if len(zones) < zonesPage {
			return all, nil
		}
	}
}

// createTunnel: Cloudflare keeps its configuration, so the connector needs only the token.
func (c *client) createTunnel(ctx context.Context, account string, name string) (*apiTunnel, error) {
	body := map[string]any{"name": name, "config_src": "cloudflare"}
	t, err := fetch[apiTunnel](ctx, c, http.MethodPost, tunnelsURL(account, nil, nil), body)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// findTunnel is the account's undeleted tunnel by that name; nil when there is none.
func (c *client) findTunnel(ctx context.Context, account string, name string) (*apiTunnel, error) {
	address := tunnelsURL(account, nil, [][2]string{{"is_deleted", "false"}, {"name", name}})
	tunnels, err := fetch[[]apiTunnel](ctx, c, http.MethodGet, address, nil)
	if err != nil || len(tunnels) == 0 {
		return nil, err
	}
	return &tunnels[0], nil
}

func (c *client) getTunnel(ctx context.Context, account string, id string) (*apiTunnel, error) {
	t, err := fetch[apiTunnel](ctx, c, http.MethodGet, tunnelsURL(account, []string{id}, nil), nil)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// setTunnelSecret: old-token connectors can't connect again but keep the connections they hold.
func (c *client) setTunnelSecret(ctx context.Context, account string, id string, secret string) error {
	body := map[string]any{"tunnel_secret": secret}
	_, err := c.call(ctx, http.MethodPatch, tunnelsURL(account, []string{id}, nil), body)
	return err
}

// dropConnector: it reconnects only if its token still works.
func (c *client) dropConnector(ctx context.Context, account string, id string, clientID string) error {
	address := tunnelsURL(account, []string{id, "connections"}, [][2]string{{"client_id", clientID}})
	_, err := c.call(ctx, http.MethodDelete, address, nil)
	if err != nil && !notFound(err) {
		return err
	}
	return nil
}

func (c *client) tunnelToken(ctx context.Context, account string, id string) (string, error) {
	return fetch[string](ctx, c, http.MethodGet, tunnelsURL(account, []string{id, "token"}, nil), nil)
}

func (c *client) configureTunnel(ctx context.Context, account string, id string, origin string) error {
	body := map[string]any{
		"config": map[string]any{
			"ingress": []any{map[string]any{"service": origin}},
		},
	}
	address := tunnelsURL(account, []string{id, "configurations"}, nil)
	_, err := c.call(ctx, http.MethodPut, address, body)
	return err
}

func (c *client) deleteTunnel(ctx context.Context, account string, id string) error {
	for _, address := range []string{
		tunnelsURL(account, []string{id, "connections"}, nil),
		tunnelsURL(account, []string{id}, nil),
	} {
		_, err := c.call(ctx, http.MethodDelete, address, nil)
		if err != nil && !notFound(err) {
			return err
		}
	}
	return nil
}

func (c *client) listRecords(ctx context.Context, zone string) ([]record, error) {
	address := recordsURL(zone, nil, [][2]string{
		{"comment.exact", recordComment},
		{"per_page", strconv.Itoa(recordsPage)},
	})
	return fetch[[]record](ctx, c, http.MethodGet, address, nil)
}

// findRecord is the name's record that can't sit beside a CNAME; nil when there is none.
func (c *client) findRecord(ctx context.Context, zone string, name string) (*record, error) {
	address := recordsURL(zone, nil, [][2]string{{"name", name}})
	records, err := fetch[[]record](ctx, c, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	// Only these can't sit beside a CNAME; MX and TXT records stay.
	i := slices.IndexFunc(records, func(r record) bool {
		return r.Kind == "CNAME" || r.Kind == "A" || r.Kind == "AAAA"
	})
	if i < 0 {
		return nil, nil
	}
	return &records[i], nil
}

// putCname makes the record, or changes the one with this id when id isn't "".
func (c *client) putCname(ctx context.Context, zone string, id string, name string, content string) (*record, error) {
	body := map[string]any{
		"type":    "CNAME",
		"name":    name,
		"content": content,
		"proxied": true,
		"ttl":     1,
		"comment": recordComment,
	}
	method, address := http.MethodPost, recordsURL(zone, nil, nil)
	if id != "" {
		method, address = http.MethodPatch, recordsURL(zone, []string{id}, nil)
	}
	r, err := fetch[record](ctx, c, method, address, body)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (c *client) deleteRecord(ctx context.Context, zone string, id string) error {
	_, err := c.call(ctx, http.MethodDelete, recordsURL(zone, []string{id}, nil), nil)
	if err != nil && !notFound(err) {
		return err
	}
	return nil
}
