package environment

import (
	"encoding/json"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
)

func TestCloudConnectorOptInPreservesGatewayPolicy(t *testing.T) {
	env, cfg := testEnv(), validConfig()
	cfg.MCPServers = map[string]string{"team": "https://team.example.com/mcp"}
	cm := &corev1.ConfigMap{}
	render := func() corev1.PodSpec {
		t.Helper()
		files, err := PolicyFiles(env, cfg)
		if err != nil {
			t.Fatal(err)
		}
		MutatePolicy(cm, env, files)
		pod := corev1.PodSpec{Containers: []corev1.Container{{}}}
		MountPolicy(&pod, files)
		return pod
	}
	pod := render()
	items := pod.Volumes[0].ConfigMap.Items
	if len(items) != 3 || len(cm.Data) != 3 || len(pod.Containers[0].VolumeMounts) != 3 {
		t.Fatalf("expected gateway and two provider policies, got %v", items)
	}
	gateway := items[0]
	content := cm.Data[gateway.Key]
	if gateway.Path != "policy.json" || content == "" {
		t.Fatalf("missing gateway policy: %v", gateway)
	}

	env.Spec.EnableCloudConnectors = true
	pod = render()
	if !reflect.DeepEqual(pod.Volumes[0].ConfigMap.Items, []corev1.KeyToPath{gateway}) ||
		len(cm.Data) != 1 || cm.Data[gateway.Key] != content {
		t.Fatalf("opt-in should retain only the original gateway policy, got %v", cm.Data)
	}
	mounts := pod.Containers[0].VolumeMounts
	if len(mounts) != 1 || mounts[0].SubPath != gateway.Path || !mounts[0].ReadOnly {
		t.Fatalf("unexpected gateway mounts: %v", mounts)
	}

	cfg.MCPServers["team"] = "https://new.example.com/mcp"
	if next := render().Volumes[0].ConfigMap.Items[0]; next.Key == gateway.Key || next.Path != gateway.Path {
		t.Fatalf("changed gateway should use a fresh key at the original path, got %v", next)
	}
}

func TestT3Policy(t *testing.T) {
	env, cfg := testEnv(), validConfig()
	if policy, err := t3Policy(env, cfg); err != nil || policy != "" {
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
	policy, err := t3Policy(env, cfg)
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
	if same, err := t3Policy(env, cfg); err != nil || same != policy {
		t.Fatalf("removing the shadowed entry changed the policy to %s, err = %v", same, err)
	}
}
