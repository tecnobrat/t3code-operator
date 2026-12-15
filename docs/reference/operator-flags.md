# Operator flags

Flags go in the operator Deployment's `args`. See [Installation](../installation.md) for how to patch them.
Repeatable flags can be given more than once.

## Required

| Flag | Description |
|---|---|
| `--hostname-suffix` | Appended to the environment name to form its hostname, such as `.t3.example.com` |
| `--gateway-name`, `--gateway-namespace` | The Gateway that environment routes attach to |
| `--admin-group` (or `ADMIN_GROUP`) | Group allowed into the web admin |

## Authentication

See [Authentication](../authentication.md).

| Flag | Default | Description |
|---|---|---|
| `--auth-mode` | `headers` | `headers` or `oidc` |
| `--user-header` | `X-Forwarded-User` | Header with the authenticated username |
| `--groups-header` | `X-Forwarded-Groups` | Header with the user's groups |
| `--groups-separator` | `,` | Separator between groups in `--groups-header` |
| `--traefik-forward-auth-url` | off | Create a Traefik forwardAuth Middleware per environment that calls this address, and attach it to `/_admin`. Needs the Traefik CRDs. |
| `--oidc-issuer` | required in OIDC mode | HTTPS issuer URL for discovery |
| `--oidc-client-id` | required in OIDC mode | Confidential client ID. Supply `OIDC_CLIENT_SECRET` and `SESSION_KEY` as environment variables. |
| `--oidc-redirect-url` | required in OIDC mode | Exact operator HTTPS callback ending in `/oauth/callback` |
| `--oidc-username-claim` | `preferred_username` | ID token claim matching `spec.owner` |
| `--oidc-groups-claim` | `groups` | ID token claim with group names |
| `--oidc-scopes` | `profile email` | Space-separated scopes in addition to `openid` |
| `--session-duration` | `15m` | Maximum OIDC session lifetime |

## Networking

| Flag | Default | Description |
|---|---|---|
| `--ingress-namespace` | `--gateway-namespace` | Namespace allowed to reach environment pods |
| `--ingress-cidr` | none | CIDR allowed to reach environment pods, such as a load balancer subnet. Repeatable. If only CIDRs are set, the namespace default is dropped. |
| `--route-annotation key=value` | none | Annotation on every environment HTTPRoute. `{url}` expands to the environment URL. Repeatable. |

For example, to have a monitoring tool health-check every environment:

```yaml
- --route-annotation=uptime.example.com/url={url}/_admin/healthz
```

## Environments

| Flag | Default | Description |
|---|---|---|
| `--environment-image` | `ghcr.io/tecnobrat/t3code-operator/environment:latest` | Image for the `latest` channel. `spec.version` replaces its tag. |
| `--environment-nightly-image` | `ghcr.io/tecnobrat/t3code-operator/environment-nightly:latest` | Image for the `nightly` channel. `spec.version` replaces its tag. |
| `--image-refresh-interval` | `5m` | How often to resolve each environment's image tag to a digest and roll it onto a new build. `0` runs tags as they are, so environments only update when their pods restart. |
| `--image-pull-secret` | none | Pull secret for environment pods. It must exist in each environment namespace. |
| `--mcp-server name=https://host/path` | none | [Managed MCP server](../mcp-and-connectors.md) for every environment. Repeatable, with distinct names. |
| `--plugin-marketplace name=https://host/repo.git` | none | [Git marketplace](../mcp-and-connectors.md#plugins-and-marketplaces) for both agents in every environment. Repeatable with distinct names. |
| `--plugin plugin@marketplace` | none | Enable a plugin for both agents in every environment. Repeatable. |
| `--tailscale-required-tailnet` | none | Tailnet ID, such as `T123456CNTRL`, that [Tailscale](../tailscale.md)-enabled environments may join. |

Image tag lookups use registry credentials from the Docker config at `$DOCKER_CONFIG`, or are anonymous without one.

## Listen addresses

| Flag | Default | Description |
|---|---|---|
| `--web-bind-address` | `:8082` | Web admin |
| `--metrics-bind-address` | `:8080` | Prometheus metrics |
| `--health-probe-bind-address` | `:8081` | `/healthz` and `/readyz` probes |
