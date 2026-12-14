// Package registry pins an image's tag to its digest.
//
// Pinning a tag to its digest makes every node, and a rollback, run the same image.
package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bigint/meridian/proto"
)

// Index first, as `docker pull` asks, so the digest is the same on every platform.
const manifests = "application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json"

const contentDigest = "Docker-Content-Digest"
const dockerHub = "docker.io"
const dockerHubAPI = "registry-1.docker.io"
const maxManifest = 4 << 20
const maxToken = 64 << 10
const readTimeout = 15 * time.Second

// ErrNotFound and ErrDenied say why the registry didn't pin an image: it has no such image, or it
// refused the credentials or their lack. Check them with errors.Is.
var (
	ErrNotFound = errors.New("registry: no such image")
	ErrDenied   = errors.New("registry: access denied")
)

// Error is why an image couldn't be pinned. Its message never carries a credential: the service's
// pages show it as it is.
type Error struct {
	Message string
	// ErrNotFound, ErrDenied, or nil for any other failure.
	reason error
}

func (e *Error) Error() string {
	return e.Message
}

func (e *Error) Unwrap() error {
	return e.reason
}

type reference struct {
	host       string
	repository string
	tag        string
	digest     *string
}

// As Docker does: the first part is a registry when it has a dot or a port, or is `localhost`.
func parseReference(image string) reference {
	parsed := proto.ParseImageRef(image)
	name := parsed.Repo
	host := dockerHub
	path := name
	if first, rest, found := strings.Cut(name, "/"); found {
		if strings.ContainsAny(first, ".:") || first == "localhost" {
			host = first
			path = rest
		}
	}
	repository := path
	if isHub(host) && !strings.Contains(path, "/") {
		repository = "library/" + path
	}
	return reference{
		host:       host,
		repository: repository,
		tag:        parsed.Tag,
		digest:     parsed.Digest,
	}
}

func isHub(host string) bool {
	return host == dockerHub || host == "index.docker.io"
}

func (r reference) manifestURL(image string) (*url.URL, error) {
	api := r.host
	if isHub(r.host) {
		api = dockerHubAPI
	}
	parsed, err := url.Parse(fmt.Sprintf("https://%s/v2/%s/manifests/%s", api, r.repository, r.tag))
	if err != nil || parsed.Host == "" {
		return nil, &Error{Message: fmt.Sprintf("%s isn't an image reference Meridian can read", image)}
	}
	return parsed, nil
}

// Host is the registry an image is pulled from. Credentials sign in only to their own registry, as
// Docker binds a sign-in to its server.
func Host(image string) string {
	host := strings.ToLower(parseReference(image).host)
	if host == "index.docker.io" {
		return dockerHub
	}
	return host
}

// Pins says whether pinned is image pinned to a digest.
func Pins(image string, pinned string) bool {
	if strings.Contains(image, "@") {
		return pinned == image
	}
	named, digest, found := strings.Cut(pinned, "@")
	return found && named == image && strings.HasPrefix(digest, "sha256:")
}

// Pin asks image's registry for its digest and returns image@digest; an image already pinned is
// returned as it is. auth is nil to ask without credentials.
func Pin(ctx context.Context, client *http.Client, image string, auth *proto.RegistryAuth) (string, error) {
	ref := parseReference(image)
	if ref.digest != nil {
		return image, nil
	}
	manifest, err := ref.manifestURL(image)
	if err != nil {
		return "", err
	}
	readCtx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	r := read{client: client, image: image, ref: ref, url: manifest}
	digest, err := r.digest(readCtx, auth)
	if err != nil {
		if errors.Is(readCtx.Err(), context.DeadlineExceeded) {
			return "", r.other(fmt.Sprintf("it didn't answer within %d seconds", int(readTimeout.Seconds())))
		}
		return "", err
	}
	return image + "@" + digest, nil
}

type read struct {
	client *http.Client
	image  string
	ref    reference
	url    *url.URL
}

// How a request signs in: not at all, with the credentials, or with a registry token.
type signIn struct {
	basic  *proto.RegistryAuth
	bearer string
}

func (s signIn) apply(request *http.Request) {
	if s.basic != nil {
		request.SetBasicAuth(s.basic.Username, s.basic.Password)
		return
	}
	if s.bearer != "" {
		request.Header.Set("Authorization", "Bearer "+s.bearer)
	}
}

// Without a `Docker-Content-Digest`, the digest is the manifest's SHA-256.
func (r read) digest(ctx context.Context, auth *proto.RegistryAuth) (string, error) {
	var sign signIn
	head, err := r.send(ctx, http.MethodHead, sign)
	if err != nil {
		return "", err
	}
	head.Body.Close()
	if head.StatusCode == http.StatusUnauthorized {
		sign, err = r.signIn(ctx, head.Header, auth)
		if err != nil {
			return "", err
		}
		head, err = r.send(ctx, http.MethodHead, sign)
		if err != nil {
			return "", err
		}
		head.Body.Close()
	}
	if err := r.check(head.StatusCode, auth); err != nil {
		return "", err
	}
	if digest, ok := namedDigest(head.Header); ok {
		return digest, nil
	}
	got, err := r.send(ctx, http.MethodGet, sign)
	if err != nil {
		return "", err
	}
	defer got.Body.Close()
	if err := r.check(got.StatusCode, auth); err != nil {
		return "", err
	}
	if digest, ok := namedDigest(got.Header); ok {
		return digest, nil
	}
	// Hashed as it arrives: nothing of the manifest is ever held.
	sum := sha256.New()
	if err := r.bounded(got, maxManifest, "its manifest is too large", sum); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(sum.Sum(nil)), nil
}

// A hostile registry can't make Meridian read more than limit.
func (r read) bounded(answer *http.Response, limit int64, tooLarge string, into io.Writer) error {
	if answer.ContentLength > limit {
		return r.other(tooLarge)
	}
	copied, err := io.Copy(into, io.LimitReader(answer.Body, limit+1))
	if err != nil {
		return r.unanswered(err)
	}
	if copied > limit {
		return r.other(tooLarge)
	}
	return nil
}

func (r read) send(ctx context.Context, method string, sign signIn) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, r.url.String(), nil)
	if err != nil {
		return nil, r.unanswered(err)
	}
	request.Header.Set("Accept", manifests)
	sign.apply(request)
	answer, err := r.client.Do(request)
	if err != nil {
		return nil, r.unanswered(err)
	}
	return answer, nil
}

func (r read) signIn(ctx context.Context, headers http.Header, auth *proto.RegistryAuth) (signIn, error) {
	challenge := headers.Get("WWW-Authenticate")
	scheme, params, found := strings.Cut(challenge, " ")
	if !found {
		scheme = challenge
		params = ""
	}
	if strings.EqualFold(scheme, "basic") {
		if auth == nil {
			return signIn{}, r.denied(nil)
		}
		return signIn{basic: auth}, nil
	}
	if !strings.EqualFold(scheme, "bearer") {
		return signIn{}, r.other("it asks for a sign-in Meridian doesn't know")
	}
	values := challengeParams(params)
	realm, ok := realmURL(values["realm"])
	if !ok {
		return signIn{}, r.other("its sign-in names no realm")
	}
	query := realm.RawQuery
	if service, ok := values["service"]; ok {
		query = appendPair(query, "service", service)
	}
	scope, ok := values["scope"]
	if !ok {
		scope = fmt.Sprintf("repository:%s:pull", r.ref.repository)
	}
	realm.RawQuery = appendPair(query, "scope", scope)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return signIn{}, r.unanswered(err)
	}
	if auth != nil {
		request.SetBasicAuth(auth.Username, auth.Password)
	}
	answer, err := r.client.Do(request)
	if err != nil {
		return signIn{}, r.unanswered(err)
	}
	defer answer.Body.Close()
	if answer.StatusCode == http.StatusUnauthorized || answer.StatusCode == http.StatusForbidden {
		return signIn{}, r.denied(auth)
	}
	if answer.StatusCode < 200 || answer.StatusCode > 299 {
		return signIn{}, r.other(fmt.Sprintf("its sign-in answered %d", answer.StatusCode))
	}
	var body strings.Builder
	if err := r.bounded(answer, maxToken, "its sign-in's answer is too large", &body); err != nil {
		return signIn{}, err
	}
	var token struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal([]byte(body.String()), &token); err != nil {
		return signIn{}, r.other("its sign-in gave no token")
	}
	bearer := token.Token
	if bearer == "" {
		bearer = token.AccessToken
	}
	if bearer == "" {
		return signIn{}, r.other("its sign-in gave no token")
	}
	return signIn{bearer: bearer}, nil
}

func realmURL(raw string) (*url.URL, bool) {
	if raw == "" {
		return nil, false
	}
	realm, err := url.Parse(raw)
	if err != nil || (realm.Scheme != "https" && realm.Scheme != "http") || realm.Host == "" {
		return nil, false
	}
	return realm, true
}

// Adds name=value to a query, after what it already has.
func appendPair(query string, name string, value string) string {
	pair := url.QueryEscape(name) + "=" + url.QueryEscape(value)
	if query == "" {
		return pair
	}
	return query + "&" + pair
}

func (r read) check(status int, auth *proto.RegistryAuth) error {
	switch {
	case status >= 200 && status <= 299:
		return nil
	case status == http.StatusNotFound:
		return &Error{
			Message: fmt.Sprintf("%s has no %s: check the image's name and tag", r.ref.host, r.image),
			reason:  ErrNotFound,
		}
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return r.denied(auth)
	}
	return r.other(fmt.Sprintf("it answered %d", status))
}

func (r read) denied(auth *proto.RegistryAuth) error {
	host := r.ref.host
	message := fmt.Sprintf(
		"%s refused %s without credentials: if the image is private, give Meridian the registry's credentials",
		host, r.image)
	if auth != nil {
		message = fmt.Sprintf("%s refused %s to %q: check the registry credentials", host, r.image, auth.Username)
	}
	return &Error{Message: message, reason: ErrDenied}
}

func (r read) other(why string) error {
	return &Error{Message: fmt.Sprintf("%s couldn't say which image %s is: %s", r.ref.host, r.image, why)}
}

// The error without the URL it was for.
func (r read) unanswered(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return r.other(err.Error())
}

func namedDigest(headers http.Header) (string, bool) {
	digest := headers.Get(contentDigest)
	if !strings.HasPrefix(digest, "sha256:") {
		return "", false
	}
	return digest, true
}

// A quoted value may hold commas.
func challengeParams(params string) map[string]string {
	out := map[string]string{}
	rest := strings.TrimSpace(params)
	for {
		name, after, found := strings.Cut(rest, "=")
		if !found {
			break
		}
		name = strings.ToLower(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(name), ",")))
		var value, next string
		if quoted, ok := strings.CutPrefix(after, `"`); ok {
			end := strings.Index(quoted, `"`)
			if end < 0 {
				end = len(quoted)
			}
			value = quoted[:end]
			if end+1 <= len(quoted) {
				next = quoted[end+1:]
			}
		} else {
			end := strings.Index(after, ",")
			if end < 0 {
				end = len(after)
			}
			value = after[:end]
			next = after[end:]
		}
		out[name] = value
		rest = strings.TrimSpace(strings.TrimLeft(next, ","))
	}
	return out
}
