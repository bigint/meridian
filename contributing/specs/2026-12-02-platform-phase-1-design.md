# Platform phase 1: Meridian deploys without CI

Status: approved direction, 2026-12-02. Implemented by `contributing/plans/2026-12-02-platform-phase-1.md`.

## Where this goes

Meridian grows toward a Railway-style platform: build servers, regional compute nodes that run apps, and edge servers that only proxy and cache (Torii: TLS, routing, cache; never user containers). It stays in Go. Rust and WASM wait until a profile or a product feature asks for them (WASM through wazero, for edge functions).

| Phase | Delivers |
| --- | --- |
| **1 (this spec)** | A node reconciles its own containers from what Meridian serves. No CI or SSH in the deploy path. Bring an image, Meridian runs it. |
| 2 | Placement by region and replica count instead of `hosts:`. Builds: a build server with BuildKit turns a repo or Dockerfile into an image in Meridian's registry. |
| 3 | Edge servers: Torii in edge mode, a versioned route and cert snapshot from Meridian, certs issued centrally, WireGuard to compute, GeoDNS, cache purged on deploy. |
| 4 | Anycast, own ASN, tiered cache, only if traffic justifies it. |

## Phase 1 decisions

1. **A project chooses its deploy path.** `projects.deploy_mode` is `ci` (today's flow, unchanged) or `nodes`. Everything below applies only to `nodes` projects. Existing projects stay `ci`.
2. **Git stays the record.** Configs and version files live in the infra repository as today, and Deploy and Roll back still commit. What changes is who acts on a commit: the node, not CI.
3. **`kaji node` is the reconciler.** It's a long-running Kaji subcommand in a container on each node, with the Docker socket read-write. It reuses Kaji's per-host deploy (pull, lock, Torii health switch, prune), talking to the local socket instead of SSH. The meridian-agent stays read-only and unchanged, and keeps reporting snapshots.
4. **Nodes pull, Meridian never connects in.** `kaji node` polls `GET /agent/desired` (ETag, about every 5 s) and posts what it did to `POST /agent/reports`. If Meridian is unreachable, the node keeps what runs.
5. **Only a claimed, per-server token reads desired state.** The token has to be bound to a server by an agent snapshot. A fleet token, an unclaimed token or a revoked one gets `403`. A node sees only the units Git places on its own server.
6. **Meridian keeps secret values for `nodes` projects.** They're encrypted at rest (AES-256-GCM, key `MERIDIAN_SECRETS_KEY`, 32 bytes base64, AAD `<project id>/<name>`), never logged or shown, and sent only to a node that runs a unit naming them. A project can't switch to `nodes` while the key is unset. README principle 4 now reads: secrets are write-only, and live either in GitHub or encrypted in Meridian.
7. **Removal is explicit.** A node removes a unit's app containers only when Meridian lists its key under `remove`. Meridian lists a key when this server reported that unit, the unit's project is still `nodes`, and the app is gone from Git. Switching a project back to `ci`, deleting the project from Meridian, or a fetch error never removes anything. Accessories (databases) are never removed by a node.
8. **Deploy status comes from node reports.** A `nodes` deploy is `in_progress` once any assigned server reports `applying` at its version, `completed/success` when every assigned server reports `succeeded` at it, and `completed/failure` when any reports `failed` at it. Workflow runs aren't polled for `nodes` projects.
9. **Placement stays `hosts:` in phase 1.** The operator owns the fleet. Placement by region is phase 2.
10. **"Image" is a New app kind.** You give an image, a port, a hostname and a server. Meridian proposes a config with no Dockerfile notes and no source repository.
11. **A changed spec replaces a container.** Kaji labels app containers `meridian.spec.hash=<sha256 of the whole spec it was created from>`: image, env, labels, volumes and the rest. A role whose running container has the same version but a different spec hash is replaced. This holds for CI deploys too, where a rotated secret takes effect on the next deploy. On `nodes`, a unit's secrets are part of its fingerprint, so setting or rotating a secret re-applies every unit that reads it on the next poll, within seconds, accessories included.

## Contract: `github.com/bigint/meridian/kaji/nodeapi`

An exported package in the Kaji module, imported by the server, so both sides share one set of types.

```go
type Desired struct {
	Revision string   `json:"revision"` // sha256 of units and remove; also the ETag
	Units    []Unit   `json:"units"`
	Remove   []string `json:"remove"` // unit keys
}

type Unit struct {
	Key         string            `json:"key"`         // Key(app, destination): "<app>" or "<app>-<destination>"
	Project     int64             `json:"project"`
	Host        string            `json:"host"`        // the hosts: entry that names this server
	ConfigPath  string            `json:"config_path"`
	Destination string            `json:"destination"`
	Files       map[string]string `json:"files"`       // config path and overlay path -> text
	Version     string            `json:"version"`     // "" = accessories only
	Secrets     map[string]string `json:"secrets"`     // every name the config reads, and the registry password
	Redeploys   int64             `json:"redeploys"`
	Fingerprint string            `json:"fingerprint"` // Fingerprint(u) with this field empty
}

type Report struct {
	Units []UnitReport `json:"units"`
}

type UnitReport struct {
	Key         string    `json:"key"`
	Project     int64     `json:"project"`
	Version     string    `json:"version"`
	Fingerprint string    `json:"fingerprint"`
	Status      string    `json:"status"` // applying | succeeded | failed | removed
	Error       string    `json:"error,omitempty"` // at most 4 KiB
	At          time.Time `json:"at"`
}

func Key(app, destination string) string
func Fingerprint(u Unit) string // sha256 hex of the unit's JSON with Fingerprint emptied
func Revision(d Desired) string // sha256 hex of units' fingerprints, in key order, and remove, sorted
```

`GET /agent/desired` returns `200` with a `Desired` and an `ETag` of its revision, or `304` when `If-None-Match` matches. `POST /agent/reports` takes a `Report` of at most 256 KiB and answers `202`.

## `kaji node`

```
kaji node   # env: MERIDIAN_URL, MERIDIAN_TOKEN, KAJI_TORII_IMAGE, DOCKER_HOST (default unix:///var/run/docker.sock)
            # state: /var/lib/kaji-node/state.json
```

For each pass:

1. Fetch desired state. On an error or a `304`, skip to the next pass. Units still `failed` are retried every 60 s, with no fetch needed.
2. For each unit whose fingerprint differs from the last one applied in `state.json`, in key order, one at a time: report `applying`; load the config with `appconfig.Load(u.Files, u.ConfigPath, u.Destination)`; bring up the accessories that are missing (`AccessoryUp`); if `Version != ""`, run the per-host deploy for `u.Host` with secrets from `u.Secrets`, holder `kaji-node@<hostname>`; then report `succeeded` or `failed` and record it in `state.json`.
3. For each key in `remove` that `state.json` knows: remove that unit's app containers and Torii services, report `removed`, and forget it.
4. When it starts, the node releases any deploy lock whose holder is its own `kaji-node@<hostname>`, since that lock was left by a pass that crashed.

## Out of scope for phase 1

Placement, replicas, builds, our own registry, edge servers, central certs, WireGuard, multi-tenancy (decision 45 stands), and removing accessories from Meridian.
