# MCP servers and connectors

Give environments shared and personal MCP servers through T3 Code, and decide whether Claude Code and Codex also load
connectors from users' claude.ai and ChatGPT accounts.

## Managed MCP servers

### For every environment

Add a repeatable `--mcp-server` flag to the operator:

```yaml
- --mcp-server=litellm=https://litellm.example.com/mcp
- --mcp-server=docs=https://docs.example.com/mcp
```

### For one environment

Users add their own in their `T3Environment`. See
[`examples/environments/mcp-servers.yaml`](../examples/environments/mcp-servers.yaml):

```yaml
spec:
  mcpServers:
    team:
      url: https://team.example.com/mcp
```

With the flags above, this environment gets `litellm`, `docs` and `team`.

### Rules

- **HTTPS only, no credentials.** Never put tokens in the URL or its query string. Each user signs in through
  [T3 Code](https://t3.codes/docs/tools), which stores the OAuth grants on the home volume and shares them across
  supported agents in that environment. Changing a server's name or URL can require signing in again.
- **Names** start with a lowercase letter and have up to 48 lowercase letters, digits, hyphens or underscores.
  `t3-code` and `t3-code-direct` are reserved.
- **Up to 64** personal servers per environment, not counting the operator's.
- **Operator names win.** If an environment uses a name the operator also sets, the operator's URL is used and the
  `MCPServerConflict` condition lists the entries to rename:

  ```sh
  kubectl get t3env alice -o jsonpath='{.status.conditions[?(@.type=="MCPServerConflict")].message}'
  ```

Users can still add other servers themselves in T3 Code under Settings → Tools.

### How it works

With any managed servers, the operator enables T3 Code's Labs MCP gateway and locks each named entry with
[managed policy](https://t3.codes/docs/managed-policy). It writes the policy to the `t3code-policy` ConfigMap, which
the T3 Code container mounts read-only at `/etc/t3code/policy.json`.

Changes to the effective policy restart the environment. Removing the last managed server removes the file and
restores the user's own T3 Code settings.

T3 Code can refuse to start on a policy setting it doesn't know. Check that pinned (`spec.version`) and custom
(`spec.image`) environments are new enough before you roll out managed servers.

## Cloud connectors

By default, Claude Code and Codex skip connectors from the user's claude.ai and ChatGPT accounts, even in environments
without managed MCP servers. This avoids duplicate tools when the same service is also configured in T3 Code.

To let both providers load account connectors, set this in the environment:

```yaml
spec:
  enableCloudConnectors: true
```

Set it to `false` or remove it to turn them off again. Either change restarts only that environment, and keeps
sign-ins, personal configuration files and T3 Code MCP servers intact.

### How it works

While connectors are off, the `t3code-policy` ConfigMap adds two read-only files to the T3 Code container:

| Provider | File | Setting |
|---|---|---|
| Claude Code | `/etc/claude-code/managed-settings.d/10-t3code.json` | `disableClaudeAiConnectors` in [managed settings](https://code.claude.com/docs/en/managed-settings) |
| Codex | `/etc/codex/requirements.toml` | `features.apps = false` in [managed configuration](https://developers.openai.com/codex/enterprise/managed-configuration/) |

Opting in removes both files, leaving connector availability to each provider and the user's account settings.

See also: [`T3Environment` reference](reference/t3environment.md#specmcpservers) ·
[Operator flags](reference/operator-flags.md#environments)
