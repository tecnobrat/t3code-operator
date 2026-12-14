# Installation

Install the operator with kustomize, using a release as the base and patching in your hostname, Gateway and auth.

## Before you start

- Kubernetes with a default StorageClass, or a StorageClass you name per environment.
- [Gateway API](https://gateway-api.sigs.k8s.io/) CRDs and a Gateway for the environment routes. See
  [Prepare the Gateway](#prepare-the-gateway).
- A CNI that enforces NetworkPolicy. Without it, environment pods are reachable from anywhere in the cluster.
- An [authentication](authentication.md) setup: native OIDC, or an authenticator that sets trusted identity headers.
- Traefik CRDs, only if you use `--traefik-forward-auth-url`.

## Prepare the Gateway

Environment routes live in each `t3code-env-<name>` namespace, and the web admin route in `t3code-operator`. Gateway
listeners only accept routes from their own namespace by default, so allow these with `allowedRoutes`:

```yaml
listeners:
  - name: https
    protocol: HTTPS
    port: 443
    hostname: "*.t3.example.com"
    allowedRoutes:
      namespaces:
        from: All # or Selector, matching t3code-operator and the t3code-env-* namespaces
```

You also need DNS and a TLS certificate covering `*<hostname-suffix>` and the web admin's hostname.

## Install

Use the operator's `deploy/` directory at a [release](https://github.com/tecnobrat/t3code-operator/releases) tag as a
kustomize base:

```yaml
resources:
  - https://github.com/tecnobrat/t3code-operator//deploy?ref=v0.1.6 # x-release-please-version
```

Each release also attaches an `install.yaml` with the same namespace, CRD, RBAC and operator, pinned to that release's
operator image, if you'd rather apply plain manifests.

The base contains placeholder values that every install overrides:

| Placeholder | Where | Override with |
|---|---|---|
| `.t3.example.com` | Operator `--hostname-suffix` | Your environments' DNS suffix |
| `gateway` in `gateway-system` | Operator `--gateway-name`/`--gateway-namespace`, web admin HTTPRoute and NetworkPolicy | Your Gateway |
| `t3.example.com` | Web admin HTTPRoute hostname | The web admin's hostname |
| `t3code-admins` | `ADMIN_GROUP` env on the operator | The group allowed into the web admin |

Start from one of these overlays:

| Overlay | Use when |
|---|---|
| [`examples/quickstart`](../examples/quickstart/kustomization.yaml) | Your gateway already authenticates users and sets identity headers |
| [`examples/traefik-forwardauth`](../examples/traefik-forwardauth/kustomization.yaml) | Traefik calls an auth service (such as oauth2-proxy) with forwardAuth |
| [`examples/oidc`](../examples/oidc/kustomization.yaml) | The operator handles sign-in itself with OpenID Connect |

Replace `../../deploy` with the release URL above, edit the values, then apply:

```sh
kubectl apply -k .
kubectl -n t3code-operator rollout status deploy/t3code-operator
```

Operator flags go in the Deployment's `args`. The base sets the first five in this order, so patches can `replace`
them by index and `add` everything else to the end:

```yaml
args:
  - --environment-image=$(ENVIRONMENT_IMAGE)          # 0
  - --environment-nightly-image=$(NIGHTLY_ENVIRONMENT_IMAGE)  # 1
  - --hostname-suffix=.t3.example.com                 # 2
  - --gateway-name=gateway                            # 3
  - --gateway-namespace=gateway-system                # 4
```

See the [operator flag reference](reference/operator-flags.md) for everything else.

## The web admin route

The base includes the web admin's own HTTPRoute (`t3code-operator-web`) and a NetworkPolicy that only admits your
gateway's namespace to it. Patch both to match your Gateway, as the
[quickstart overlay](../examples/quickstart/kustomization.yaml) does.

The NetworkPolicy must admit the namespace your gateway's **proxy pods** run in, which isn't always the namespace of
the Gateway resource. Likewise, set `--ingress-namespace` for environments when the two differ. `GET /healthz` on that route stays
unauthenticated so the gateway can health-check it.

The web admin trusts its identity headers in header mode, so it must only be reachable through your authenticating
gateway. See [Security model](security.md).

## Private registries

To use a private mirror, rewrite the environment images with a kustomize `images` entry. The base passes them to the
operator through the `ENVIRONMENT_IMAGE` and `NIGHTLY_ENVIRONMENT_IMAGE` env vars, which kustomize updates:

```yaml
images:
  - name: ghcr.io/tecnobrat/t3code-operator/environment
    newName: registry.example.com/t3code/environment
  - name: ghcr.io/tecnobrat/t3code-operator/environment-nightly
    newName: registry.example.com/t3code/environment-nightly
```

Two sets of credentials are involved:

- **Environment pods** pull with `--image-pull-secret`. The operator copies nothing for you, so that Secret must exist
  in each environment namespace.
- **The operator** resolves tags to digests itself. Mount a Docker `config.json` into the operator container and set
  `DOCKER_CONFIG` to its directory. Without one, lookups are anonymous.

## Upgrade

Bump the `ref` in your overlay to the new release and apply it. The CRD, RBAC and operator update together.
Environments keep running, and restart only if the new operator renders a different pod for them.

Read the [changelog](../CHANGELOG.md) first. Some features need a newer environment image, which matters if you pin
`spec.version` or use a custom `spec.image`.

## Uninstall

```sh
kubectl delete -k .
```

Deleting the CRD deletes every `T3Environment`. Their namespaces and home volumes are kept. Delete the
`t3code-env-*` namespaces to discard user data.

See also: [Authentication](authentication.md) · [Architecture](architecture.md)
