package api

import (
	"net/http"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/cloudflare"
	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/githost"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/ingest"
	"github.com/bigint/meridian/server/live"
	"github.com/bigint/meridian/server/notify"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
	"github.com/bigint/meridian/server/web"
	"github.com/bigint/meridian/server/world"
)

const httpTimeout = 30 * time.Second

// AppState is what every route reads and writes through. Every field is a shared handle, so one
// state serves every request.
type AppState struct {
	Config     *config.Config
	Store      *store.Store
	Vault      *vault.Vault
	Auth       *auth.Auth
	HTTP       *http.Client
	Live       *hub.Hub
	Viewers    *live.Viewers
	Ingest     *ingest.Queue
	Cloudflare *cloudflare.Reconciler
	Clickhouse *clickhouse.Client
	Git        *githost.GitHub
	// Nil when Meridian serves no web pages.
	Web     *web.Files
	Started *presence.Started
	World   *world.Worlds
}

// NewAppState makes the state every handler shares from the config, the store, when the server
// started and the world it loaded.
func NewAppState(cfg config.Config, st *store.Store, started presence.Started, worlds *world.Worlds) *AppState {
	v := vault.New(cfg.SecretsKey)
	a := auth.New(st, cfg.SecretKey, cfg.HTTPS)
	// GitHub refuses requests without a User-Agent.
	client := &http.Client{
		Timeout: httpTimeout,
		Transport: &userAgent{
			agent: "meridian-server/" + proto.Version(),
			next:  http.DefaultTransport,
		},
	}
	// One kick for both: the hub's signal wakes the leader's Cloudflare pass.
	kick := make(chan struct{}, 1)
	h := hub.New(st, &cfg, kick)
	var files *web.Files
	if cfg.WebDir != "" {
		files = web.NewFiles(cfg.WebDir)
	}
	return &AppState{
		Config:     &cfg,
		Store:      st,
		Vault:      v,
		Auth:       a,
		HTTP:       client,
		Live:       h,
		Viewers:    live.NewViewers(h, a, &cfg),
		Ingest:     ingest.NewQueue(),
		Cloudflare: cloudflare.NewReconciler(st, v, client, worlds, kick, cfg.URL),
		Clickhouse: clickhouse.NewClient(cfg.ClickHouse),
		Git:        githost.New(),
		Web:        files,
		Started:    &started,
		World:      worlds,
	}
}

// Notifier is what notify reads and sends with.
func (s *AppState) Notifier() *notify.Notifier {
	return &notify.Notifier{Config: s.Config, Store: s.Store, Vault: s.Vault, Git: s.Git}
}

// userAgent sends the User-Agent on every request that has none of its own.
type userAgent struct {
	agent string
	next  http.RoundTripper
}

func (t *userAgent) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("User-Agent") != "" {
		return t.next.RoundTrip(r)
	}
	r = r.Clone(r.Context())
	r.Header.Set("User-Agent", t.agent)
	return t.next.RoundTrip(r)
}
