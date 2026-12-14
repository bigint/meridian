package githost

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const renewBefore = 5 * time.Minute

// AppKey is the App's id and private key.
type AppKey struct {
	AppID int64
	key   *rsa.PrivateKey
}

// String leaves out the key, so it never reaches a log line.
func (k AppKey) String() string {
	return fmt.Sprintf("GitHub App %d", k.AppID)
}

// AppKeyFromPEM reads the App's private key: PKCS#1, as GitHub makes them, or PKCS#8. Only RSA keys
// of 2048 to 8192 bits.
func AppKeyFromPEM(appID int64, pem string) (AppKey, error) {
	pkcs8 := strings.Contains(pem, "BEGIN PRIVATE KEY")
	var body strings.Builder
	for line := range strings.Lines(pem) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "-----") {
			continue
		}
		body.WriteString(line)
	}
	der, err := base64.StdEncoding.Strict().DecodeString(body.String())
	if err != nil {
		return AppKey{}, newError("The GitHub App's private key isn't PEM.")
	}
	notRSA := newError("The GitHub App's private key isn't an RSA key.")
	var key *rsa.PrivateKey
	if pkcs8 {
		parsed, err := x509.ParsePKCS8PrivateKey(der)
		if err != nil {
			return AppKey{}, notRSA
		}
		rsaKey, ok := parsed.(*rsa.PrivateKey)
		if !ok {
			return AppKey{}, notRSA
		}
		key = rsaKey
	} else {
		key, err = x509.ParsePKCS1PrivateKey(der)
		if err != nil {
			return AppKey{}, notRSA
		}
	}
	if bits := key.N.BitLen(); bits < 2048 || bits > 8192 {
		return AppKey{}, notRSA
	}
	return AppKey{AppID: appID, key: key}, nil
}

// JWT is the App's own token, good for nine minutes: issued a minute ago for clock skew, under
// GitHub's ten.
func (k AppKey) JWT() (string, error) {
	now := time.Now().Unix()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	// The fields are in this order so the claims are written as they always have been.
	claims, err := json.Marshal(struct {
		Exp int64  `json:"exp"`
		Iat int64  `json:"iat"`
		Iss string `json:"iss"`
	}{
		Exp: now + 540,
		Iat: now - 60,
		Iss: strconv.FormatInt(k.AppID, 10),
	})
	if err != nil {
		return "", newError("Signing the GitHub App's JWT failed.")
	}
	signed := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(rand.Reader, k.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", newError("Signing the GitHub App's JWT failed.")
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// Installation is one account the App is installed on.
type Installation struct {
	ID      int64
	Account string
	HTMLURL string
	// `all` or `selected`.
	RepositorySelection string
}

type installToken struct {
	token string
	ends  time.Time
}

type installs struct {
	// By account, lowercase.
	byOwner map[string]Installation
	tokens  map[int64]installToken
}

func newInstalls() installs {
	return installs{
		byOwner: map[string]Installation{},
		tokens:  map[int64]installToken{},
	}
}

// Who a request sends as: the App itself, the installation on an owner, or an installation.
type sender struct {
	app          bool
	owner        string
	installation int64
}

func asApp() sender {
	return sender{app: true}
}

func asOwner(owner string) sender {
	return sender{owner: owner}
}

func asInstallation(id int64) sender {
	return sender{installation: id}
}

type listedInstallation struct {
	ID      int64 `json:"id"`
	Account *struct {
		Login string `json:"login"`
	} `json:"account"`
	HTMLURL             string `json:"html_url"`
	RepositorySelection string `json:"repository_selection"`
}

type tokenAnswer struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (g *GitHub) appKey() (AppKey, error) {
	key, ok := g.App()
	if !ok {
		return AppKey{}, newError(notConnected)
	}
	return key, nil
}

func (g *GitHub) bearer(ctx context.Context, who sender) (string, error) {
	if who.app {
		key, err := g.appKey()
		if err != nil {
			return "", err
		}
		return key.JWT()
	}
	if who.owner != "" {
		install, err := g.installationFor(ctx, who.owner)
		if err != nil {
			return "", err
		}
		return g.installToken(ctx, install.ID)
	}
	return g.installToken(ctx, who.installation)
}

// Installations lists the accounts the App is installed on, by account, and keeps them for later.
func (g *GitHub) Installations(ctx context.Context) ([]Installation, error) {
	u := endpoint("app", "installations")
	listed, err := getPages(ctx, g, u, asApp(), func(p []listedInstallation) []listedInstallation {
		return p
	})
	if err != nil {
		return nil, err
	}
	found := []Installation{}
	for _, l := range listed {
		if l.Account == nil {
			continue
		}
		found = append(found, Installation{
			ID:                  l.ID,
			Account:             l.Account.Login,
			HTMLURL:             l.HTMLURL,
			RepositorySelection: l.RepositorySelection,
		})
	}
	slices.SortStableFunc(found, func(a, b Installation) int {
		return strings.Compare(strings.ToLower(a.Account), strings.ToLower(b.Account))
	})
	g.installsLock.Lock()
	g.installs.byOwner = map[string]Installation{}
	for _, install := range found {
		g.installs.byOwner[strings.ToLower(install.Account)] = install
	}
	for id := range g.installs.tokens {
		kept := slices.ContainsFunc(found, func(install Installation) bool {
			return install.ID == id
		})
		if !kept {
			delete(g.installs.tokens, id)
		}
	}
	g.installsLock.Unlock()
	return found, nil
}

// ForgetInstallations drops the kept installations and their tokens.
func (g *GitHub) ForgetInstallations() {
	g.installsLock.Lock()
	g.installs = newInstalls()
	g.installsLock.Unlock()
}

func (g *GitHub) installationFor(ctx context.Context, owner string) (Installation, error) {
	key := strings.ToLower(owner)
	g.installsLock.Lock()
	found, ok := g.installs.byOwner[key]
	g.installsLock.Unlock()
	if ok {
		return found, nil
	}
	installations, err := g.Installations(ctx)
	if err != nil {
		return Installation{}, err
	}
	for _, install := range installations {
		if strings.ToLower(install.Account) == key {
			return install, nil
		}
	}
	return Installation{}, &Error{
		Message: fmt.Sprintf("The GitHub App isn't installed on %s: install it from Settings → GitHub.", owner),
		reason:  ErrNotFound,
	}
}

func (g *GitHub) installToken(ctx context.Context, id int64) (string, error) {
	now := time.Now()
	g.installsLock.Lock()
	kept, ok := g.installs.tokens[id]
	g.installsLock.Unlock()
	if ok && kept.ends.Add(-renewBefore).After(now) {
		return kept.token, nil
	}
	u := endpoint("app", "installations", strconv.FormatInt(id, 10), "access_tokens")
	key, err := g.appKey()
	if err != nil {
		return "", err
	}
	jwt, err := key.JWT()
	if err != nil {
		return "", err
	}
	token, err := changeJSON[tokenAnswer](ctx, g, http.MethodPost, u, jwt, nil)
	if err != nil {
		return "", err
	}
	if token == nil {
		return "", newError("GitHub gave no installation token.")
	}
	g.installsLock.Lock()
	g.installs.tokens[id] = installToken{token: token.Token, ends: token.ExpiresAt}
	g.installsLock.Unlock()
	return token.Token, nil
}
