# t3code-operator

A Kubernetes operator that gives each user their own [T3 Code](https://t3.codes) environment. You create a
`T3Environment` for a user, and the operator provisions a persistent home volume, a pod running T3 Code, and a route
at `https://<name><hostname-suffix>`.

> This is a community project. It is not affiliated with, endorsed by, or supported by the T3 Code authors.
> "T3 Code" refers to their product; this repository only provides a way to run it on Kubernetes.

- **One environment per user.** A namespace with a retained home volume, a T3 Code pod and an HTTPRoute.
- **Choose your own toolchain.** Use [mise](docs/environments.md#install-development-tools) to install runtimes and
  command-line tools and switch versions between projects. Your tools persist across image upgrades.
- **Self-service device pairing.** Each environment has an owner-only admin page at `/_admin` for pairing links,
  QR codes and device revocation.
- **Declarative or point-and-click.** Manage environments in Git, or create them from the operator's web admin.

## Prerequisites

- Kubernetes with a default StorageClass.
- [Gateway API](https://gateway-api.sigs.k8s.io/) CRDs and a Gateway for the environment routes.
- A CNI that enforces NetworkPolicy. Without it, environment pods are reachable from anywhere in the cluster.
- An identity provider: either [native OpenID Connect](docs/authentication.md#native-openid-connect), or an
  authenticating proxy in front of your Gateway that sets trusted identity headers.

## Quick start

**1. Install the operator.** Copy [`examples/quickstart`](examples/quickstart/kustomization.yaml), point its base at
a [release](https://github.com/tecnobrat/t3code-operator/releases), and set your hostname, Gateway and admin group:

```yaml
resources:
  - https://github.com/tecnobrat/t3code-operator//deploy?ref=v0.1.6 # x-release-please-version
```

```sh
kubectl apply -k .
```

The quickstart trusts identity headers from your Gateway. Your authenticating proxy must set them itself and strip any
copies the client sends; without it, anyone can claim to be an admin. See [Security model](docs/security.md). For
native OIDC instead, add the settings from [`examples/oidc`](examples/oidc/kustomization.yaml) and skip the header
flags.

**2. Create an environment.** The owner must match the username your identity provider reports:

```yaml
apiVersion: t3code.tecnobrat.com/v1alpha1
kind: T3Environment
metadata:
  name: alice
spec:
  owner: alice@example.com
```

```sh
kubectl apply -f alice.yaml
kubectl get t3env alice   # wait for Ready=True
```

**3. Pair a device.** Open `https://alice<hostname-suffix>/_admin`, name the device, and choose **Open in T3 Code**
or **Show QR code**. Then add your coding agents from T3 Code's provider settings.

[`examples/environments`](examples/environments) has more complete manifests.

## Documentation

| Guide | What's in it |
|---|---|
| [Architecture](docs/architecture.md) | What the operator creates, how requests flow and how images are versioned |
| [Installation](docs/installation.md) | Images, overlays, the web admin route, upgrades |
| [Authentication](docs/authentication.md) | Identity headers, Traefik forwardAuth and native OIDC |
| [Environments](docs/environments.md) | Creating, pairing, suspending, deleting, channels and versions |
| [Git and GitHub](docs/git-and-github.md) | Commit identity and the GitHub auth modes |
| [MCP servers and connectors](docs/mcp-and-connectors.md) | Managed MCP servers and claude.ai/ChatGPT connectors |
| [Tailscale](docs/tailscale.md) | Linking environments over a tailnet |
| [Security model](docs/security.md) | Trust boundaries and what the operator does and doesn't protect |

Reference: [operator flags](docs/reference/operator-flags.md) ·
[`T3Environment` spec](docs/reference/t3environment.md)

## Development

This repo uses [mise](https://mise.jdx.dev) for its toolchain and tasks; `mise.toml` is the source of truth for tool
versions. Run `mise install`, then:

```sh
mise run format   # regenerate CRD/RBAC/deepcopy and format sources
mise run check    # everything CI runs: lint, tests with coverage, build, security scans
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for how to propose changes, and [AGENTS.md](AGENTS.md) for the repository's
working rules. Report vulnerabilities as described in [SECURITY.md](SECURITY.md).

## License

[Apache-2.0](LICENSE). The environment image also contains third-party software under its own licenses, including T3
Code (MIT, at `/opt/t3/LICENSE` in the image).
