# Architecture

What the operator creates for each user, how requests reach it, and how environment images are versioned.

## What a `T3Environment` creates

`T3Environment` is cluster-scoped. One named `alice` reconciles into the namespace `t3code-env-alice`:

```mermaid
flowchart LR
  user([Browser / T3 Code app]) --> gw[Gateway]
  gw -->|"alice.t3.example.com/"| t3["t3 serve<br/>(T3 Code)"]
  gw -->|"alice.t3.example.com/_admin"| admin["t3code-admin<br/>(sidecar)"]
  subgraph ns["namespace t3code-env-alice"]
    t3 --- home[(home PVC<br/>/home/node)]
    admin --- home
  end
```

| Object | Purpose |
|---|---|
| PersistentVolumeClaim | The home volume, mounted at `/home/node`. Holds code, tools and agent logins. **Kept when the environment is deleted.** |
| Deployment | One replica, two containers from the same environment image (below). |
| ServiceAccount | The pod's identity. No API token is mounted. |
| Service | Exposes both containers' ports. |
| HTTPRoute | `<name><hostname-suffix>` on your Gateway. Sends `/_admin` to the sidecar and everything else to T3 Code. |
| NetworkPolicy | Admits only `--ingress-namespace` and `--ingress-cidr`. |
| ConfigMap `t3code-policy` | Managed policy files for T3 Code, Claude Code, Codex and Tailscale, when any apply. See [MCP servers and connectors](mcp-and-connectors.md) and [Tailscale](tailscale.md). |
| Middleware | Only with `--traefik-forward-auth-url`: a Traefik forwardAuth Middleware attached to `/_admin`. |

### The two containers

- **`t3 serve`** is the T3 Code web app at `/`. It accepts only paired devices, using T3 Code's own device auth.
- **`t3code-admin`** is a small owner-only page at `/_admin`. It shares the home volume and runs `t3 auth` to create
  pairing links (with QR codes) and revoke devices. It also shows GitHub login status and the environment's SSH
  public key. `GET /_admin/healthz` stays unauthenticated for health checks.

The route sets `X-Forwarded-Proto: https` on requests to T3 Code. Its device auth checks the request scheme, and some
gateways (Traefik) send `wss` on WebSocket upgrades.

## The web admin

The operator also serves a web UI for creating and editing environments, at the hostname of its own
`t3code-operator-web` HTTPRoute. Only members of `--admin-group` can use it.

It edits only environments it created, which carry the label `app.kubernetes.io/managed-by: t3code-admin`.
Environments managed with GitOps or `kubectl` are shown read-only, so the web admin never fights your Git repository.

## Images and versions

The operator and the environments are versioned separately. All images are multi-arch (amd64 and arm64) on GHCR,
with build provenance attestations.

| Image | Tagged with | Published when |
|---|---|---|
| `ghcr.io/tecnobrat/t3code-operator/operator` | Operator version (`<major>.<minor>.<patch>`, `<major>.<minor>`, `latest`) | An operator [release](https://github.com/tecnobrat/t3code-operator/releases) |
| `ghcr.io/tecnobrat/t3code-operator/environment` | T3 Code version (`0.1.13`, `latest`) | A new stable T3 Code release |
| `ghcr.io/tecnobrat/t3code-operator/environment-nightly` | T3 Code version (`0.1.14-nightly.20261201.5564`, `latest`) | A new nightly T3 Code release |

### Why the environment image stays lean

The image provides T3 Code, Git, the GitHub CLI, common build tools and [mise](https://mise.jdx.dev). We include
mise so each project can choose its own runtimes and command-line tools. For example, two projects in the same
environment can use different versions of Node.js, even though the base image already includes Node.js.

Keeping those choices in each project's `mise.toml` lets teams share tool versions and upgrade on their own
schedule. Users can [install tools](environments.md#install-development-tools) without waiting for an image
rebuild. The shared image stays smaller and we maintain fewer runtime versions.

Users install and sign in to coding agents from T3 Code's provider settings. The image ships without agents,
and their logins persist on the home volume.

### How environments follow a channel

Each environment picks an image in this order:

1. `spec.image`, used exactly as given.
2. The channel's image (`--environment-image` or `--environment-nightly-image`) with its tag replaced by
   `spec.version`.
3. The channel's image as configured, `latest` by default.

For the second and third, the operator resolves the tag to a digest every `--image-refresh-interval` (5 minutes by
default) and runs the pod on that digest. When a tag moves, such as `latest` after a new T3 Code release, the
environment restarts onto the new build on the next successful lookup. If the registry can't be reached, the
environment keeps the digest it already runs.

`spec.image` is never resolved or refreshed, and `--image-refresh-interval=0` turns resolution off. `status.image`
shows the image reference each environment runs, pinned by digest when the operator resolved it.

See also: [Environments](environments.md) · [`T3Environment` reference](reference/t3environment.md)
