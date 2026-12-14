# t3code-operator

A Kubernetes operator that gives each user their own [T3 Code](https://t3.codes) environment. You create a
`T3Environment` for a user, and the operator provisions a persistent home volume, a pod running T3 Code, and a route
at `https://<name><hostname-suffix>`.

> This is a community project. It is not affiliated with, endorsed by, or supported by the T3 Code authors.
> "T3 Code" refers to their product; this repository only provides a way to run it on Kubernetes.

## How it works

Each `T3Environment` named `<name>` reconciles into the namespace `t3code-env-<name>`:

- **Home volume:** a `PersistentVolumeClaim` mounted at `/home/node`. It holds the user's code, tools and agent
  logins, and is kept when the environment is deleted.
- **Pod:** a single-replica Deployment that runs two containers from the environment image:
  - `t3 serve`, the T3 Code web app, at `/`. It is protected by T3 Code's own device pairing.
  - `t3code-admin`, a small admin page at `/_admin`. The environment's owner uses it to create pairing links (with QR
    codes), revoke paired devices, see GitHub login status and copy an SSH public key.
- **Service and HTTPRoute:** a Service, and a Gateway API HTTPRoute that attaches to your Gateway. The route sets
  `X-Forwarded-Proto: https` on requests to T3 Code, because its device auth checks the request scheme and some
  gateways (Traefik) send `wss` on WebSocket upgrades.
- **NetworkPolicy:** admits traffic only from the sources you configure, such as your gateway's namespace or your load
  balancer's subnet.

The operator also serves a **web admin** for creating and editing environments. It only edits environments it created
itself, which carry the label `app.kubernetes.io/managed-by: t3code-admin`. Environments managed with GitOps or
`kubectl` are shown read-only.

### Agents

The environment image includes T3 Code, [mise](https://mise.jdx.dev), the GitHub CLI and common build tools. It does
not include any coding agents. Install and sign in to them from T3 Code's provider settings, which walk you through
each one. [Cloud connectors](#opt-in-to-cloud-connectors) are off by default.

## Prerequisites

- **Kubernetes** with a default StorageClass, or a StorageClass you name per environment.
- **[Gateway API](https://gateway-api.sigs.k8s.io/)** CRDs and a Gateway for the environment routes.
- **A CNI that enforces NetworkPolicy.** Without it, environment pods are reachable from anywhere in the cluster.
- **Admin authentication** through [native OpenID Connect](#native-openid-connect) or an external authenticator
  that sets trusted identity headers (the default). See [Security model](#security-model).
- **Traefik CRDs**, only if you use `--traefik-forward-auth-url`.

## Install

Images are multi-arch (amd64 and arm64) on GHCR, with build provenance attestations. The operator and the T3 Code
environments are versioned separately:

- `ghcr.io/tecnobrat/t3code-operator/operator` is published by each
  [release](https://github.com/tecnobrat/t3code-operator/releases), tagged with the operator version.
- `ghcr.io/tecnobrat/t3code-operator/environment` (stable) and
  `ghcr.io/tecnobrat/t3code-operator/environment-nightly` (nightly) are published whenever a new T3 Code release
  lands, tagged with the T3 Code version (such as `0.1.13` or `0.1.14-nightly.20261201.5564`). `latest` always
  points to the newest.

Each release also attaches an `install.yaml` with the namespace, CRD, RBAC and operator, pinned to that release's
operator image.

The install manifests contain example values (`.t3.example.com`, a Gateway named `gateway` in `gateway-system`, and
the admin group `t3code-admins`). Override them with a kustomization that uses the release as its base:

```yaml
# kustomization.yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

resources:
  - https://github.com/tecnobrat/t3code-operator//deploy?ref=v0.1.0 # pick a release tag

patches:
  - target:
      kind: Deployment
      name: t3code-operator
    patch: |-
      - op: replace
        path: /spec/template/spec/containers/0/args/2
        value: --hostname-suffix=.t3.mycompany.dev
      - op: replace
        path: /spec/template/spec/containers/0/args/3
        value: --gateway-name=internal
      - op: replace
        path: /spec/template/spec/containers/0/args/4
        value: --gateway-namespace=gateway-infra
      - op: add
        path: /spec/template/spec/containers/0/args/-
        value: --user-header=X-Auth-Request-User
  - target:
      kind: HTTPRoute
      name: t3code-operator-web
    patch: |-
      - op: replace
        path: /spec/hostnames/0
        value: t3.mycompany.dev
```

```sh
kubectl apply -k .
```

The web admin's own HTTPRoute (`t3code-operator-web`) and NetworkPolicy are part of the base. Patch them to match
your Gateway and the namespace your gateway's proxies run in.

[`examples/traefik-forwardauth`](examples/traefik-forwardauth) is a complete overlay for Traefik with forwardAuth. It
adds a Middleware and attaches it to the web admin route.

### Native OpenID Connect

Use [the OIDC overlay](examples/oidc/kustomization.yaml) with one confidential client for the entire installation.
The operator handles sign-in for both admin pages. The T3 Code route at `/` on each environment keeps its existing
device authentication.

1. Register the exact callback `https://t3.example.com/oauth/callback` using the public operator web hostname.
   Enable authorization code flow with S256 PKCE, a client secret and asymmetric ID token signing. Grant application
   access to environment owners as well as administrators. Only members of `--admin-group` can use the operator UI.
2. Map an ID token string claim to the existing environment owners and a string array claim to group names. Choose a
   unique, non-reassignable identifier. If you use `email`, the token must include `email_verified: true`. A missing
   groups claim grants no operator access. The operator reads the ID token directly and does not call UserInfo.
3. Supply a Secret named `t3code-oidc` in the operator namespace through your secret manager. Its `client-secret`
   value is the provider credential. Its `session-key` value is **standard base64 text encoding 32 random bytes**,
   independent of the client secret. Use that text as the string value before Kubernetes Secret data encoding.
   Restart the operator after rotating either value.
4. Set the issuer, client ID and redirect URL in the overlay. Use HTTPS throughout and preserve the public Host
   header. Environment pods must be able to reach the operator's public HTTPS URL and trust its certificate.
   Keep callback query strings and authentication cookies out of access logs.

For an existing installation, upgrade pinned and custom environment images to an OIDC-capable sidecar first. Switching
mode recreates environment pods. Older sidecars cannot start in native mode, which can also make the environment
unavailable. Switch from the forwardAuth overlay to the OIDC overlay and remove external authentication from the
admin routes only when the corresponding workloads are ready. Do not combine native mode with
`--traefik-forward-auth-url`. To roll back, restore external protection before enabling header mode.

The operator uses an encrypted, host-only session cookie. Opening `/_admin` redirects through the operator, which
checks the current owner and issues a browser-bound, single-use code valid for up to one minute. The sidecar
redeems it over HTTPS and sets a cookie scoped to `/_admin` with the same absolute deadline. Only the operator
receives the Secret. A sidecar restart repeats the handoff. Keep one operator replica, as pending codes are in
memory. If it restarts during a handoff, reopen `/_admin`. Existing operator sessions survive a restart with the same
key and settings.

Sessions expire after 15 minutes by default or at ID token expiry, whichever comes first. The next page visit starts
a fresh authorization request, usually without a prompt if the provider session is still active. Expired submissions
are rejected and must be retried after signing in. Changes at the provider take effect when it next supplies updated
claims. There is no immediate session revocation or provider logout propagation.

## Create an environment

```yaml
apiVersion: t3code.tecnobrat.com/v1alpha1
kind: T3Environment
metadata:
  name: alice
spec:
  owner: alice@example.com # defaults to the name; must match the username in --user-header
  # displayName: Alice's box # optional: the name T3 Code shows; defaults to the route hostname
  channel: latest # or nightly
  # version: 0.1.13 # optional: pin a T3 Code release of the channel; omit to follow the newest
  storage:
    size: 50Gi # the default; immutable after creation
  resources:
    requests:
      cpu: "1"
      memory: 2Gi
```

The environment comes up at `https://alice<hostname-suffix>`. Open `/_admin` on that host and name the device
so you can identify it later. Choose **Open in T3 Code** to launch the desktop app or **Show QR code** to scan
with a phone. The pairing details also let you copy the URL or token, or retry opening the desktop app. All
options use the same single-use token, which expires after five minutes.

Use **Pair another** for each additional device. You can revoke devices and check read-only Git status on
`/_admin`. Add your agents from T3 Code's provider settings. Logins persist on the home volume.

- `spec.suspend: true` scales the environment to zero and keeps its data.
- Deleting a `T3Environment` keeps its namespace and volume. Re-creating it with the same name reuses them; delete
  the namespace to discard the data.
- `spec.channel` picks stable (`latest`) or nightly (`nightly`) T3 Code. Without `spec.version`, the environment
  follows the channel's newest release: the operator checks the channel's `latest` tag every
  `--image-refresh-interval` and restarts the environment onto a new build when the tag moves.
- `spec.version` pins one T3 Code release of the channel, such as `0.1.13` on `latest` or
  `0.1.14-nightly.20261201.5564` on `nightly`. Remove it to follow the newest again.
- `spec.image` replaces the channel's image entirely and is used as given; it must be built from the environment
  image, and it cannot be combined with `spec.version`.

### Link environments over Tailscale

Enable **Tailscale** in the web admin or set it on the `T3Environment`. It defaults to off.

```yaml
spec:
  tailscale:
    enabled: true
```

1. Open T3 Code through the usual gateway, run `tailscale up` in its terminal and follow the sign-in link.
   The environment joins the tailnet as your device. No cluster credentials or Tailscale Kubernetes operator are needed.
2. Make sure your tailnet has MagicDNS and HTTPS certificates enabled and permits access between the devices.
   T3 Code configures Tailscale Serve and discovers its HTTPS address. Check it with `tailscale serve status`.
3. Link the environments in T3 Code. If an already connected client still shows the old addresses, reconnect it.
   T3 Code pairing still applies. Continue using the gateway for `/_admin`.

The T3 container runs `tailscaled` as the environment user in userspace. T3 and its child processes inherit
`HTTPS_PROXY` pointing to the daemon's loopback proxy for outbound links. Other HTTPS tools that honor this
variable also use the proxy. The admin sidecar keeps its existing settings. Pinned or custom images need the
Tailscale binaries and updated entrypoint.

To restrict registration, set `--tailscale-required-tailnet=T123456CNTRL` on the operator using your stable
tailnet ID. This applies the [required Tailnet policy](https://tailscale.com/docs/features/tailscale-system-policies#set-a-suggested-or-required-tailnet)
to every opted-in environment. Startup checks that the bundled daemon loaded it. This governs registration
through that daemon. Users with shell access can run other networking software, including their own daemon.

The retained home volume stores each policy's device state separately. Switching to a new required tailnet
prompts a fresh sign-in. Switching back or re-enabling Tailscale can resume a previous login. To retire a
device, run `tailscale logout` before disabling the feature or remove the device in the Tailscale admin console.

### Manage MCP servers in Git

Add a repeatable argument to the operator Deployment to give every environment a shared server.

```yaml
- --mcp-server=litellm=https://litellm.example.com/mcp
```

Engineers can add servers in their own `T3Environment`. With the flag above, Alice gets both `litellm` and `team`.

```yaml
apiVersion: t3code.tecnobrat.com/v1alpha1
kind: T3Environment
metadata:
  name: alice
spec:
  mcpServers:
    team:
      url: https://team.example.com/mcp
```

Use HTTPS URLs without credentials. Never put tokens in the URL or its query string. Each user signs in through
[T3 Code](https://t3.codes/docs/tools), which stores OAuth grants on the home volume and shares them across
supported agents in that environment. Changing a server's name or URL can require signing in again.

Names start with a lowercase letter and can contain up to 48 lowercase letters, digits, hyphens or underscores.
`t3-code` and `t3-code-direct` are reserved. An environment can add up to 64 servers. If a name also appears in
the operator flags, the operator URL wins and the `MCPServerConflict` status condition lists the entries to rename.

With any managed servers, the operator enables T3 Code's Labs MCP gateway and locks each named entry using
[managed policy](https://t3.codes/docs/managed-policy). Users can still add other servers in Settings → Tools.
The operator mounts `/etc/t3code/policy.json` read-only from the `t3code-policy` ConfigMap in the T3 container.
Changes to the effective policy restart that environment. Removing the last managed server removes that file
and restores the user's own T3 settings.
Check that pinned and custom images support these policy settings before rollout, since
T3 Code can refuse to start on an unknown setting.

### Opt in to cloud connectors

By default, Claude Code and Codex skip connectors from your claude.ai and ChatGPT accounts, even in environments
without managed MCP servers. This avoids duplicate tools when the same service is also configured in T3 Code.
To allow both providers to load your account connectors, add this field to your own `T3Environment` in Git:

```yaml
spec:
  enableCloudConnectors: true
```

Set it to `false` or remove it to turn cloud connectors off again. Either change restarts only your environment.
Your sign-ins, personal configuration files and T3 Code MCP servers stay intact.

The default uses two read-only files from `t3code-policy` in the T3 container. Claude Code reads
`disableClaudeAiConnectors` from [managed settings](https://code.claude.com/docs/en/managed-settings)
at `/etc/claude-code/managed-settings.d/10-t3code.json`. Codex reads `features.apps = false` from
[`/etc/codex/requirements.toml`](https://developers.openai.com/codex/enterprise/managed-configuration/).
Opting in removes both files and leaves connector availability up to each provider and your account settings.

## Git and GitHub

A fresh environment uses the GitHub CLI for GitHub HTTPS remotes. Run
`gh auth login --hostname github.com --git-protocol https --web` once in a T3 Code terminal. Git and `gh`
then use the same login. Existing SSH remotes still use SSH.

To set the commit identity, add either or both fields to the environment. The `github` block is optional.

```yaml
spec:
  git:
    name: Alice
    email: alice@example.com
    github:
      auth: gh
```

Choose one of these values for `spec.git.github`.

| Configuration | Effect |
|---|---|
| `{auth: gh}` | Git asks the GitHub CLI for credentials. Check login status at `/_admin`. |
| `{auth: token, tokenSecretRef: {name: github, key: token}}` | Supply a GitHub token to Git over HTTPS and the bundled `gh` CLI. |
| `{auth: ssh, sshKeySecretRef: {name: github, key: ssh-privatekey}}` | Use a dedicated SSH private key from a Secret. |
| `{auth: generateSSH}` | Generate an Ed25519 key once, reusing `~/.ssh/id_ed25519` if present. |
| `{auth: none}` | Leave authentication to the user's Git configuration. |

Both SSH modes rewrite `https://github.com/` remotes to SSH. Copy the public key from `/_admin` and
[register it with GitHub](https://github.com/settings/ssh/new). Sign in to `gh` separately for API access.

Provision any referenced Secret in the environment namespace (for example, `t3code-env-alice`).
The pod needs the selected key to start. Only the main container mounts it. Token updates take effect on
subsequent CLI calls once Kubernetes updates the volume. To rotate an SSH key, change the reference to a
new Secret or recreate the pod so the private key and displayed public key change together.

The environment applies Git settings at startup through `~/.config/t3code/gitconfig`. Changes to the spec
roll the pod. When upgrading, use an environment image containing the Git setup command. Omitted fields
preserve previous admin settings until explicitly managed. Removing a previously declared identity field
falls back to the user's own config. Switching modes leaves keys and logins on the retained home volume.
Git settings on `/_admin` are read-only.

## Configuration

Operator flags:

| Flag | Default | Description |
|---|---|---|
| `--hostname-suffix` | required | Appended to the environment name to form its hostname, such as `.t3.example.com` |
| `--gateway-name`, `--gateway-namespace` | required | The Gateway that environment routes attach to |
| `--admin-group` (or `ADMIN_GROUP`) | required | Group allowed into the web admin |
| `--auth-mode` | `headers` | Admin authentication mode, `headers` or `oidc` |
| `--oidc-issuer` | required in OIDC mode | HTTPS issuer URL for discovery |
| `--oidc-client-id` | required in OIDC mode | Confidential client ID, with `OIDC_CLIENT_SECRET` and `SESSION_KEY` supplied separately |
| `--oidc-redirect-url` | required in OIDC mode | Exact operator HTTPS callback ending in `/oauth/callback` |
| `--oidc-username-claim` | `preferred_username` | ID token claim matching the owner |
| `--oidc-groups-claim` | `groups` | ID token claim containing group names |
| `--oidc-scopes` | `profile email` | Space-separated scopes in addition to `openid`. Add `groups` if the provider requires it. |
| `--session-duration` | `15m` | Maximum OIDC session lifetime |
| `--user-header` | `X-Forwarded-User` | Request header with the authenticated username |
| `--groups-header` | `X-Forwarded-Groups` | Request header with the user's groups |
| `--groups-separator` | `,` | Separator between groups in `--groups-header` |
| `--ingress-namespace` | `--gateway-namespace` | Namespace allowed to reach environment pods |
| `--ingress-cidr` | none | CIDR allowed to reach environment pods, such as a load balancer subnet. Repeatable. If only CIDRs are set, the namespace default is dropped. |
| `--traefik-forward-auth-url` | off | Create a Traefik forwardAuth Middleware per environment that calls this address, and attach it to `/_admin` |
| `--route-annotation key=value` | none | Annotation added to every environment HTTPRoute. `{url}` expands to the environment URL. Repeatable. |
| `--mcp-server name=https://host/path` | none | [Managed MCP server](#manage-mcp-servers-in-git) for every environment. Repeatable with distinct names. |
| `--tailscale-required-tailnet` | none | Single tailnet ID required for [Tailscale registration](#link-environments-over-tailscale) in opted-in environments. |
| `--environment-image`, `--environment-nightly-image` | `environment:latest`, `environment-nightly:latest` on GHCR | Environment images for the `latest` and `nightly` channels. `spec.version` replaces their tag. |
| `--image-refresh-interval` | `5m` | How often the operator looks up the digest behind each environment's image tag and rolls it onto a new build. Registry credentials come from the Docker config at `$DOCKER_CONFIG`; without one, lookups are anonymous. `0` runs tags as they are, so environments only update when their pods restart. |
| `--image-pull-secret` | none | Pull secret for environment pods |
| `--web-bind-address` | `:8082` | Web admin address |
| `--metrics-bind-address`, `--health-probe-bind-address` | `:8080`, `:8081` | Metrics and probe addresses |

For example, behind an AWS Application Load Balancer that authenticates with OIDC, set `--user-header` to
`x-amzn-oidc-identity`, or to a header your setup derives from the ALB's claims, and `--ingress-cidr` to the ALB's
subnets.

## Security model

Each environment runs AI coding agents with a shell, network access and the user's credentials. Treat it like that
user's workstation, and anyone who can reach its admin page as able to act as that user.

- **In header mode the identity headers are the trust boundary.** `/_admin` and the web admin believe whatever username and groups
  arrive in `--user-header` and `--groups-header`. Your auth layer must set those headers itself and remove any
  client-supplied copies. Never expose the pods or the operator's web port without it.
- **NetworkPolicy limits direct ingress.** Each environment's NetworkPolicy only admits `--ingress-namespace` and
  `--ingress-cidr`, and the operator's NetworkPolicy only admits the gateway namespace to the web admin. Both need a
  CNI that enforces NetworkPolicy. Egress is unrestricted. Tailscale Serve adds a path to T3 Code outside
  the gateway, governed by tailnet access rules and T3 Code pairing.
- **T3 Code itself is protected by pairing.** `/` only accepts paired devices, and pairing links come from `/_admin`.
  Revoke lost devices there.
- **The web admin can create environments for anyone.** Keep `--admin-group` small.
- **Pod hardening is not isolation.** Pods run as non-root under the `restricted` Pod Security Standard, with no
  service account token. They are not a sandbox against a determined user on the same node.
- **The operator's permissions are cluster-wide.** It creates namespaces and manages Services, Deployments, PVCs,
  NetworkPolicies and HTTPRoutes in them.

Report vulnerabilities privately as described in [SECURITY.md](SECURITY.md).

## Development

This repo uses [mise](https://mise.jdx.dev) for its toolchain and tasks. `mise.toml` is the source of truth for tool
versions. Run `mise install`, then:

```sh
mise run format   # regenerate CRD/RBAC/deepcopy and format sources
mise run check    # everything CI runs: lint, tests with coverage, build, security scans
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for how to propose changes, and [AGENTS.md](AGENTS.md) for the repository's
working rules.

## License

[Apache-2.0](LICENSE). The environment image also contains third-party software under its own licenses, including T3
Code (MIT, at `/opt/t3/LICENSE` in the image).
