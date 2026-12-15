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

<details>
<summary>View Alice's environment settings in the web admin</summary>

![Alice's storage, T3 Code version, CPU and memory settings, and Tailscale option](screenshots/environment-settings.png)

</details>

## Pair a device

1. Open `https://alice<hostname-suffix>/_admin` and name the device so you can identify it later.
2. Choose **Open in T3 Code** to launch the desktop app, or **Show QR code** to scan it with a phone. You can also copy
   the URL or token, or retry opening the desktop app.
3. Use **Pair another** for each additional device.

Every option uses the same single-use token, which expires after five minutes. Keep the link, QR code and token private.

<details>
<summary>See the pairing options for a phone</summary>

![Pairing page with a sample QR code, URL and nonfunctional token](screenshots/pairing-qr.png)

[View the device naming form on a phone](screenshots/pair-device-mobile.png)

</details>

After pairing, add coding agents from T3 Code's provider settings. Their logins persist on the home volume.

### Revoke a device

Open `/_admin` and find the device under **Paired devices**. Check its name and last connection time, then
choose **Revoke** to remove its access.

![Paired devices with last connection times, expiration dates and Revoke buttons](screenshots/paired-devices.png)

## Install development tools

The standard environment images include [mise](https://mise.jdx.dev/dev-tools/). You can use mise in T3 Code
without changing your repositories or installing it on your own computer. Your teammates can keep using
their preferred tools.

### Set personal defaults

Open a terminal in T3 Code and choose the tools you want available across your projects.

```sh
mise use --global node@lts go@latest ruby@latest
```

Here, `--global` means your user account in this environment. The command installs the tools and saves your
choices in `~/.config/mise/config.toml`. You can also edit that file directly and run `mise install` from your
home directory. Your settings and tools survive restarts and image upgrades.

### Share versions with your team (optional)

If everyone on a project needs the same tool versions, we recommend committing a `mise.toml` to the repository.
For example, run this from the project root to record the exact versions of Node.js and Go that mise installs.

```sh
mise use --pin node@lts go@latest
```

After cloning the repository, review the configuration. If you trust it, run `mise install` to get the same
versions. The project's versions override your personal defaults only while you work in that project.

### System dependencies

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
[MCP servers, plugins and connectors](mcp-and-connectors.md)
