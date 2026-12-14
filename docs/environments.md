# Environments

Create an environment for a user, pair their devices, and manage it over its lifetime.

## Create an environment

The smallest environment is a name and an owner:

```yaml
apiVersion: t3code.tecnobrat.com/v1alpha1
kind: T3Environment
metadata:
  name: alice
spec:
  owner: alice@example.com
```

- **`metadata.name`** becomes the hostname (`alice<hostname-suffix>`) and the namespace (`t3code-env-alice`). It must
  be a DNS label of at most 52 characters.
- **`spec.owner`** is the only user who can open `/_admin`. It must match the username your
  [authentication](authentication.md) reports, and defaults to the name.

Most teams also set Git identity, storage and resources. See [`examples/environments/basic.yaml`](../examples/environments/basic.yaml):

```yaml
spec:
  owner: alice@example.com
  displayName: Alice's workspace
  git:
    name: Alice
    email: alice@example.com
  storage:
    size: 100Gi
  resources:
    requests:
      cpu: "1"
      memory: 2Gi
    limits:
      memory: 8Gi
```

Apply it and wait for `Ready`:

```sh
kubectl apply -f examples/environments/basic.yaml
kubectl get t3env alice
```

```text
NAME    URL                            READY   CHANNEL   VERSION   SUSPENDED
alice   https://alice.t3.example.com   True    latest
```

Administrators can also create environments from the [web admin](architecture.md#the-web-admin).

## Pair a device

1. Open `https://alice<hostname-suffix>/_admin` and name the device so you can identify it later.
2. Choose **Open in T3 Code** to launch the desktop app, or **Show QR code** to scan it with a phone. You can also copy
   the URL or token, or retry opening the desktop app.
3. Use **Pair another** for each additional device.

Every option uses the same single-use token, which expires after five minutes. Revoke lost devices from `/_admin`.

Then add coding agents from T3 Code's provider settings. Their logins persist on the home volume.

## Install development tools

The standard environment images come with [mise](https://mise.jdx.dev/dev-tools/) ready to use. Open a terminal
in T3 Code and change to your project directory. If the project already has a `mise.toml`, review its contents
before trusting it, then run `mise install` to install the tools it declares.

To add tools to a project, use `mise use`. This example installs the current Node.js LTS and the latest Go release.
The `--pin` flag records their exact versions in `mise.toml`.

```sh
mise use --pin node@lts go@latest
```

Commit `mise.toml` to share those versions with your team. To set a personal default across projects, use
`mise use --global ruby@latest`. A project's version takes precedence over your personal default.

By default, mise installs tools in your home directory, so they survive restarts and image upgrades.
Some builds also need system libraries or headers. Environments run as a non-root user, so ask your administrator
to include any missing system packages in a [custom image](#choose-a-t3-code-version).

## Choose a T3 Code version

| Goal | Spec | Example |
|---|---|---|
| Follow stable releases | `channel: latest` (the default) | — |
| Follow nightly builds | `channel: nightly` | — |
| Pin one release | `version: 0.1.13` with the matching channel | [`pinned-nightly.yaml`](../examples/environments/pinned-nightly.yaml) |
| Run your own image | `image: registry.example.com/t3-env:custom` | — |

Without `version`, the environment restarts onto each new release of its channel after the operator's next image
refresh (every `--image-refresh-interval`). Remove `version` to follow the newest release again.

A custom `image` must be built `FROM` the environment image, because both containers run binaries it provides. It
can't be combined with `version`. See [Architecture](architecture.md#how-environments-follow-a-channel) for how
images are resolved.

## Suspend and resume

```sh
kubectl patch t3env alice --type merge -p '{"spec":{"suspend":true}}'
```

Suspending scales the environment to zero and keeps its data. Set `suspend` back to `false` to start it again.

## Storage

The home volume is created once, from `spec.storage`:

```yaml
spec:
  storage:
    size: 100Gi              # default 50Gi
    storageClassName: fast   # default: the cluster's default class
```

`spec.storage` is immutable. To grow a volume, expand the PVC `home` in `t3code-env-<name>` directly, if its
StorageClass allows it.

## Delete an environment

```sh
kubectl delete t3env alice
```

This removes the pod, route and other objects, but **keeps the namespace and home volume**. Re-creating an environment
with the same name reuses them. To discard the data:

```sh
kubectl delete namespace t3code-env-alice
```

## Status

```sh
kubectl get t3env alice -o jsonpath='{.status}'
```

The `Ready` condition explains what the environment is waiting for, and `status.image` shows the image it runs,
pinned by digest unless it comes from `spec.image`. See the [status reference](reference/t3environment.md#status).

See also: [`T3Environment` reference](reference/t3environment.md) · [Git and GitHub](git-and-github.md) ·
[MCP servers and connectors](mcp-and-connectors.md)
