# MCP servers, plugins and connectors

Configure Claude Code and Codex together. The operator supplies the same MCP servers, Git marketplaces and plugins
to both. Each agent handles its own sign-ins, plugin installation and updates.

## For every environment

Add repeatable flags to the operator deployment.

```yaml
- --mcp-server=litellm=https://litellm.example.com/mcp
- --plugin-marketplace=company=https://github.com/example/plugins.git
- --plugin=code-review@company
```

## For one environment

Add entries to the user's [T3Environment](../examples/environments/mcp-servers.yaml).

```yaml
spec:
  mcpServers:
    team:
      url: https://team.example.com/mcp
  pluginMarketplaces:
    personal:
      url: https://github.com/example/personal-plugins.git
  plugins:
    - code-review@company
    - dev-tools@personal
```

With the operator flags above, both agents get the `litellm` and `team` servers, both marketplaces, and one entry
each for `code-review@company` and `dev-tools@personal`. You can use any of the three settings independently.

## Managed MCP servers

Use HTTPS endpoints without credentials. Keep tokens out of URLs, including query strings. When an agent needs
OAuth, follow its sign-in prompt in T3 Code. Claude Code and Codex can each ask you to sign in.

If a name appears at both levels, the operator's URL wins. The existing `MCPServerConflict` condition lists
the environment entries to rename.

```sh
kubectl get t3env alice -o jsonpath='{.status.conditions[?(@.type=="MCPServerConflict")].message}'
```

## Plugins and marketplaces

Use a marketplace's declared name and its HTTPS Git repository URL. Each agent needs a compatible catalog in that
repository. Check that both catalogs offer the plugin IDs you enable. To distribute just skills, use a plugin that
contains only skills. Avoid adding the same MCP server separately if a plugin already supplies it.

The operator's marketplace URL takes precedence when names overlap. Plugins from both lists are enabled by their
full `plugin@marketplace` ID. Repeating an ID has no effect. A plugin can reference a marketplace already available
to the agents.

Private repositories require [Git access](git-and-github.md) in the environment. If access is unavailable when
an agent starts, the plugin may only become available in a later session. The operator never fetches repositories
or waits for plugin installation.

## Configuration files

The `t3code-policy` ConfigMap supplies read-only files to the T3 Code container. Changes to the effective files
restart the environment. Removing an entry withdraws its declaration. The operator leaves user files, credentials
and plugin caches on the home volume alone.

| File | Contents |
|---|---|
| `/etc/claude-code/managed-settings.d/10-t3code.json` | [Additional MCP servers](https://code.claude.com/docs/en/managed-mcp#provide-servers-through-managed-settings), [marketplaces and enabled plugins](https://code.claude.com/docs/en/plugins/org), and the connector setting when needed |
| `/etc/codex/config.toml` | [System defaults](https://developers.openai.com/codex/config-reference/) for MCP servers, marketplaces and plugins. User and trusted project settings can override them. |
| `/etc/codex/requirements.toml` | `features.apps = false` while cloud connectors are disabled |

## Upgrading from the T3 Code MCP gateway

Apply the updated CRD and operator together. Keep existing `--mcp-server` flags and `spec.mcpServers` entries.
The next rollout removes the operator's `/etc/t3code/policy.json` mount and delivers the endpoints directly to
Claude Code and Codex. Use agent versions that support the settings above, including Claude Code's
`managedMcpServers`.

Gateway sign-ins do not transfer to the agents. Expect to sign in again. Check **Settings → Tools** for personal
T3 Code entries that could duplicate the new configuration. Other agents that relied on the operator's gateway
entries need their own setup.

## Cloud connectors

By default, Claude Code and Codex skip connectors from the user's claude.ai and ChatGPT accounts. To let both
agents load account connectors, set this in the environment.

```yaml
spec:
  enableCloudConnectors: true
```

Opting in removes `disableClaudeAiConnectors` from Claude's settings and the Codex requirements file. Explicit
MCP servers, marketplaces and plugins stay configured. Set the field to `false` or remove it to disable account
connectors again.

See also [T3Environment reference](reference/t3environment.md#specmcpservers) and
[operator flags](reference/operator-flags.md#environments).
