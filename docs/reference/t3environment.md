# `T3Environment` reference

`t3code.tecnobrat.com/v1alpha1`, cluster-scoped, short name `t3env`.

```yaml
apiVersion: t3code.tecnobrat.com/v1alpha1
kind: T3Environment
metadata:
  name: alice               # DNS label, at most 52 characters
spec:
  owner: alice@example.com
  displayName: Alice's workspace
  channel: latest
  version: 0.1.13
  suspend: false
  storage:
    size: 50Gi
    storageClassName: fast
  resources:
    requests: {cpu: "1", memory: 2Gi}
    limits: {memory: 8Gi}
  git:
    name: Alice
    email: alice@example.com
    github:
      auth: gh
  mcpServers:
    team:
      url: https://team.example.com/mcp
  pluginMarketplaces:
    personal:
      url: https://github.com/example/personal-plugins.git
  plugins:
    - dev-tools@personal
  enableCloudConnectors: false
  tailscale:
    enabled: false
```

Complete manifests, validated against the CRD in CI, are in [`examples/environments`](../../examples/environments).
Changing most `spec` fields restarts the environment pod; `suspend` scales it instead.

## `metadata.name`

Becomes the hostname (`<name><hostname-suffix>`) and the namespace (`t3code-env-<name>`). A lowercase DNS label of at
most 52 characters.

## `spec`

| Field | Type | Default | Description |
|---|---|---|---|
| `owner` | string | `metadata.name` | The only user allowed into `/_admin`. Must match the username from [authentication](../authentication.md). |
| `displayName` | string | The route hostname | Name T3 Code shows for the environment, up to 64 characters. A name set in T3 Code's own settings takes precedence. |
| `channel` | `latest` \| `nightly` | `latest` | Stable or nightly T3 Code. |
| `version` | string | none | Pins one T3 Code release of the channel, such as `0.1.13` or `0.1.14-nightly.20261201.5564`. Empty follows the newest. |
| `image` | string | none | Replaces the channel's image, used as given. Must be built from the environment image. Can't be set with `version`. |
| `suspend` | bool | `false` | Scales the environment to zero and keeps its data. |
| `storage` | [`storage`](#specstorage) | `{size: 50Gi}` | Home volume. **Immutable.** |
| `resources` | [ResourceRequirements](https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/) | none | CPU and memory for the T3 Code container. Negative values and requests above limits are rejected. |
| `git` | [`git`](#specgit) | none | Commit identity and GitHub access. |
| `mcpServers` | map of [`mcpServers`](#specmcpservers) | none | Personal managed MCP servers. |
| `pluginMarketplaces` | [map](#specpluginmarketplaces) | none | Additional Git marketplaces for Claude Code and Codex. |
| `plugins` | [string list](#specplugins) | none | Plugins to enable in both agents. |
| `enableCloudConnectors` | bool | `false` | Lets Claude Code and Codex load connectors from the user's claude.ai and ChatGPT accounts. See [Cloud connectors](../mcp-and-connectors.md#cloud-connectors). |
| `tailscale` | [`tailscale`](#spectailscale) | off | User-managed tailnet access. |

### `spec.storage`

| Field | Type | Default | Description |
|---|---|---|---|
| `size` | quantity | `50Gi` | Size of the home PVC. Must be greater than zero. |
| `storageClassName` | string | Cluster default | StorageClass for the home PVC. |

### `spec.git`

See [Git and GitHub](../git-and-github.md).

| Field | Type | Default | Description |
|---|---|---|---|
| `name` | string | none | `user.name` for commits |
| `email` | string | none | `user.email` for commits |
| `github.auth` | `gh` \| `token` \| `ssh` \| `generateSSH` \| `none` | `gh` on a fresh home | How Git authenticates to GitHub. See [omitting `auth`](../git-and-github.md#choose-an-auth-mode). |
| `github.tokenSecretRef` | `{name, key}` | none | Secret in the environment namespace holding a GitHub token. Required for, and only allowed with, `auth: token`. |
| `github.sshKeySecretRef` | `{name, key}` | none | Secret in the environment namespace holding an SSH private key. Required for, and only allowed with, `auth: ssh`. |

### `spec.mcpServers`

A map from server name to server. See [MCP servers](../mcp-and-connectors.md#managed-mcp-servers).

| Field | Type | Description |
|---|---|---|
| *(key)* | string | Server name: a lowercase letter, then up to 47 lowercase letters, digits, hyphens or underscores. `t3-code` and `t3-code-direct` are reserved. |
| `url` | string | HTTPS endpoint, up to 2048 characters. No credentials. |

At most 64 entries. Names that the operator also sets with `--mcp-server` are ignored and reported in
`MCPServerConflict`.

### `spec.pluginMarketplaces`

A map of up to 64 marketplace names to objects with a required `url` field. Use an HTTPS Git repository URL of
up to 2048 characters without credentials, query or fragment. A marketplace name starts with a lowercase letter
or digit and contains up to 64 lowercase letters, digits, hyphens or underscores. Operator-wide marketplace
URLs take precedence.

### `spec.plugins`

A list of up to 64 `plugin@marketplace` strings. Both parts follow the marketplace naming rules. The operator
combines this list with all `--plugin` flags and includes each ID once.
See [plugins and marketplaces](../mcp-and-connectors.md#plugins-and-marketplaces).

### `spec.tailscale`

See [Tailscale](../tailscale.md).

| Field | Type | Default | Description |
|---|---|---|---|
| `enabled` | bool | `false` | Runs Tailscale in userspace next to T3 Code, which manages Tailscale Serve. The user signs in with `tailscale up`. |

## `status`

| Field | Description |
|---|---|
| `url` | The environment's URL |
| `image` | The image the pod runs, pinned by digest when the operator could resolve it |
| `observedGeneration` | The `metadata.generation` the status describes |
| `conditions` | See below |

### Conditions

| Type | Status | Reason | Meaning |
|---|---|---|---|
| `Ready` | `True` | `Available` | The environment is serving. |
| `Ready` | `False` | `Progressing` | Waiting for the pod to become available. |
| `Ready` | `False` | `Suspended` | `spec.suspend` is set. |
| `Ready` | `False` | `ReconcileError` | The operator couldn't apply the environment. The message says why. |
| `MCPServerConflict` | `True` | `OperatorNameReserved` | Some `spec.mcpServers` names are also set by the operator. The message lists them. |
