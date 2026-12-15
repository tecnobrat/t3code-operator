# Security model

Each environment runs AI coding agents with a shell, network access and the user's credentials. Treat it like that
user's workstation, and anyone who can reach its `/_admin` page as able to act as that user.

## Trust boundaries

| Layer | Protects | Relies on |
|---|---|---|
| T3 Code device pairing | `/` on each environment | Pairing links, which only come from `/_admin` |
| [Authentication](authentication.md) | `/_admin` and the web admin | Your identity headers or OIDC provider |
| NetworkPolicy | Everything else reaching the pods | A CNI that enforces NetworkPolicy |
| [Tailscale](tailscale.md) (opt-in) | A second path to `/`, outside the gateway | Your tailnet's access rules, plus device pairing |

### Identity headers

In header mode, `/_admin` and the web admin believe whatever username and groups arrive in `--user-header` and
`--groups-header`. Your auth layer must set those headers itself and remove any copies the client sends. Never expose
the environment pods or the operator's web port without it.

### NetworkPolicy

Each environment's NetworkPolicy admits only `--ingress-namespace` and `--ingress-cidr`. The operator's own
NetworkPolicy admits only the gateway namespace to the web admin. Both need a CNI that enforces NetworkPolicy; without
one, pods are reachable from anywhere in the cluster. **Egress is not restricted.**

### Tailscale

An environment with Tailscale enabled is reachable on the tailnet through Tailscale Serve, bypassing the gateway and
NetworkPolicy. Tailnet access rules and T3 Code pairing govern that path. `--tailscale-required-tailnet` limits which
tailnet the bundled daemon can join, but users with a shell can still run their own networking software.

### Device pairing

`/` only accepts paired devices. Pairing tokens are single-use and expire after five minutes. Revoke lost devices from
`/_admin`.

## What to watch

- **The web admin can create environments for anyone.** Keep `--admin-group` small.
- **Pod hardening is not isolation.** Pods run as non-root under the `restricted` Pod Security Standard, with no
  service account token. They are not a sandbox against a determined user on the same node.
- **The operator's permissions are cluster-wide.** It creates namespaces and manages Services, Deployments, PVCs,
  NetworkPolicies and HTTPRoutes in them.
- **The two containers share a process namespace.** The admin sidecar needs to see the T3 Code server's PID to
  revoke sessions through the running server. Both containers run as the same user and can see each other's
  processes and access files through `/proc`, including Git credentials mounted only in the T3 Code container.
  OIDC client credentials and the session key stay in the operator.
- **MCP and marketplace URLs are visible in ConfigMaps.** Keep credentials out of flags and manifests.
  Each agent handles MCP sign-in and uses the environment's Git access for private marketplaces.
- **Only enable trusted plugins.** Plugins can include executable hooks. Treat permission to change marketplaces
  and plugins as permission to run code in the environment.

## Reporting vulnerabilities

Report vulnerabilities privately as described in [SECURITY.md](../SECURITY.md).
