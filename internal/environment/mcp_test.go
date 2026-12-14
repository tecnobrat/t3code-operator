package environment

import (
	"encoding/json"
	"reflect"
	"testing"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
)

func TestMCPPolicy(t *testing.T) {
	env, cfg := testEnv(), validConfig()
	if policy, err := MCPPolicy(env, cfg); err != nil || policy != "" {
		t.Fatalf("unconfigured policy = %q, err = %v", policy, err)
	}
	cfg.MCPServers = map[string]string{"litellm": "https://litellm.example.com/mcp"}
	const want = `{
		"schemaVersion": 1,
		"organization": "t3code-operator",
		"settings": {
			"mcpGatewayEnabled": {"locked": true, "value": true},
			"mcpServers.litellm": {"locked": true, "value": {
				"enabled": true, "transport": {"type": "http", "url": "https://litellm.example.com/mcp", "headers": []}
			}},
			"mcpServers.team": {"locked": true, "value": {
				"enabled": true, "transport": {"type": "http", "url": "https://team.example.com/mcp", "headers": []}
			}}
		}
	}`
	env.Spec.MCPServers = map[string]t3codev1alpha1.MCPServer{
		"litellm": {URL: "https://other.example.com/mcp"},
		"team":    {URL: "https://team.example.com/mcp"},
	}
	policy, err := MCPPolicy(env, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var expected, got any
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(policy), &got); err != nil || !reflect.DeepEqual(got, expected) {
		t.Fatalf("policy = %s, want %s, err = %v", policy, want, err)
	}
	delete(env.Spec.MCPServers, "litellm")
	if same, err := MCPPolicy(env, cfg); err != nil || same != policy {
		t.Fatalf("removing the shadowed entry changed the policy to %s, err = %v", same, err)
	}
}
