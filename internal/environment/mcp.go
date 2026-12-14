package environment

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
)

const PolicyName = "t3code-policy"

type PolicyFile struct {
	mountPath string
	content   string
}

func PolicyFiles(env *t3codev1alpha1.T3Environment, cfg Config) ([]PolicyFile, error) {
	policy, err := t3Policy(env, cfg)
	if err != nil {
		return nil, err
	}
	var files []PolicyFile
	if policy != "" {
		files = append(files, PolicyFile{"/etc/t3code/policy.json", policy})
	}
	if id := cfg.TailscaleRequiredTailnet; env.Spec.Tailscale.Enabled && id != "" {
		files = append(files, PolicyFile{"/etc/tailscale/syspolicy.json", fmt.Sprintf(`{"Tailnet":%q}`, "required:"+id)})
	}
	if !env.Spec.EnableCloudConnectors {
		files = append(files,
			PolicyFile{"/etc/claude-code/managed-settings.d/10-t3code.json", `{"disableClaudeAiConnectors":true}`},
			PolicyFile{"/etc/codex/requirements.toml", "[features]\napps = false\n"},
		)
	}
	return files, nil
}

func t3Policy(env *t3codev1alpha1.T3Environment, cfg Config) (string, error) {
	if len(env.Spec.MCPServers) == 0 && len(cfg.MCPServers) == 0 {
		return "", nil
	}

	settings := map[string]any{
		"mcpGatewayEnabled": map[string]any{"value": true, "locked": true},
	}
	// Policy validation round-trips the full transport, including defaults. Lock only the named entry.
	add := func(name, endpoint string) {
		settings["mcpServers."+name] = map[string]any{
			"locked": true,
			"value": map[string]any{
				"enabled":   true,
				"transport": map[string]any{"type": "http", "url": endpoint, "headers": []string{}},
			},
		}
	}
	for name, server := range env.Spec.MCPServers {
		add(name, server.URL)
	}
	for name, endpoint := range cfg.MCPServers {
		add(name, endpoint)
	}
	data, err := json.Marshal(map[string]any{
		"schemaVersion": 1,
		"organization":  ManagedByValue,
		"settings":      settings,
	})
	return string(data), err
}

// Content-specific keys roll the pod and prevent it from starting with stale files
// while the kubelet's ConfigMap cache catches up.
func (f PolicyFile) key() string {
	name := path.Base(f.mountPath)
	ext := path.Ext(name)
	return fmt.Sprintf("%s-%x%s", strings.TrimSuffix(name, ext), sha256.Sum256([]byte(f.content)), ext)
}

func MutatePolicy(cm *corev1.ConfigMap, env *t3codev1alpha1.T3Environment, files []PolicyFile) {
	cm.Labels = withLabels(cm.Labels, Labels(env))
	cm.Data = make(map[string]string, len(files))
	for _, file := range files {
		cm.Data[file.key()] = file.content
	}
}

func MountPolicy(pod *corev1.PodSpec, files []PolicyFile) {
	server := &pod.Containers[0]
	items := make([]corev1.KeyToPath, 0, len(files))
	for _, file := range files {
		name := path.Base(file.mountPath)
		items = append(items, corev1.KeyToPath{Key: file.key(), Path: name})
		server.VolumeMounts = append(server.VolumeMounts, corev1.VolumeMount{
			Name: PolicyName, MountPath: file.mountPath, SubPath: name, ReadOnly: true,
		})
	}
	pod.Volumes = append(pod.Volumes, corev1.Volume{
		Name: PolicyName,
		VolumeSource: corev1.VolumeSource{
			ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: PolicyName},
				DefaultMode:          ptr.To(corev1.ConfigMapVolumeSourceDefaultMode),
				Items:                items,
			},
		},
	})
}
