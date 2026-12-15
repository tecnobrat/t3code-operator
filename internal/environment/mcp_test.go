package environment

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/pelletier/go-toml/v2"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
)

func TestNativePolicies(t *testing.T) {
	env, cfg := testEnv(), validConfig()
	cfg.MCPServers = map[string]string{"company": "https://company.test/mcp"}
	cfg.PluginMarketplaces = map[string]string{"company": "https://git.test/company.git"}
	cfg.Plugins = []string{"review@company"}
	env.Spec.MCPServers = map[string]t3codev1alpha1.MCPServer{
		"company": {URL: "https://ignored.test/mcp"},
		"team":    {URL: "https://team.test/mcp?a=1&b=2"},
	}
	env.Spec.PluginMarketplaces = map[string]t3codev1alpha1.PluginMarketplace{
		"company":  {URL: "https://git.test/ignored.git"},
		"personal": {URL: "https://git.test/personal.git"},
	}
	env.Spec.Plugins = []string{"review@company", "dev-tools@personal"}
	files, err := PolicyFiles(env, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 || files[0].mountPath != "/etc/claude-code/managed-settings.d/10-t3code.json" ||
		files[1].mountPath != "/etc/codex/config.toml" ||
		files[2] != (PolicyFile{"/etc/codex/requirements.toml", "[features]\napps = false\n"}) {
		t.Fatalf("unexpected policy files: %+v", files)
	}
	check := func(content, want string, decode func([]byte, any) error) {
		t.Helper()
		var got, expected map[string]any
		if err := decode([]byte(content), &got); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(want), &expected); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, expected) {
			t.Errorf("got %s, want %s", content, want)
		}
	}
	check(files[0].content, `{
		"disableClaudeAiConnectors": true,
		"managedMcpServers": {
			"company": {"type": "http", "url": "https://company.test/mcp"},
			"team": {"type": "http", "url": "https://team.test/mcp?a=1&b=2"}
		},
		"extraKnownMarketplaces": {
			"company": {"source": {"source": "git", "url": "https://git.test/company.git"}, "autoUpdate": true},
			"personal": {"source": {"source": "git", "url": "https://git.test/personal.git"}, "autoUpdate": true}
		},
		"enabledPlugins": {"review@company": true, "dev-tools@personal": true}
		}`, json.Unmarshal)
	check(files[1].content, `{
		"mcp_servers": {
			"company": {"url": "https://company.test/mcp"},
			"team": {"url": "https://team.test/mcp?a=1&b=2"}
		},
		"marketplaces": {
			"company": {"source_type": "git", "source": "https://git.test/company.git"},
			"personal": {"source_type": "git", "source": "https://git.test/personal.git"}
		},
		"plugins": {"review@company": {"enabled": true}, "dev-tools@personal": {"enabled": true}}
		}`, toml.Unmarshal)
	delete(env.Spec.MCPServers, "company")
	delete(env.Spec.PluginMarketplaces, "company")
	env.Spec.Plugins = []string{"dev-tools@personal"}
	same, err := PolicyFiles(env, cfg)
	if err != nil || !slices.Equal(files, same) {
		t.Fatalf("shadowed entries changed output: %v, %v", same, err)
	}
}

func TestPluginsWithoutMCP(t *testing.T) {
	env, cfg := testEnv(), validConfig()
	env.Spec.EnableCloudConnectors = true
	env.Spec.Plugins = []string{"review@company"}
	files, err := PolicyFiles(env, cfg)
	if err != nil || len(files) != 2 {
		t.Fatalf("files = %v, err = %v", files, err)
	}
	if files[0].content != `{"enabledPlugins":{"review@company":true}}` {
		t.Errorf("Claude settings = %s", files[0].content)
	}
	var got map[string]any
	if err := toml.Unmarshal([]byte(files[1].content), &got); err != nil || len(got) != 1 || got["plugins"] == nil {
		t.Errorf("Codex settings = %s, err = %v", files[1].content, err)
	}
}
