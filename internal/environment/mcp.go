package environment

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
)

const PolicyName = "t3code-policy"

func MCPPolicy(env *t3codev1alpha1.T3Environment, cfg Config) (string, error) {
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

// T3 reads policy only at startup. A content-specific key both rolls the pod and prevents it
// from starting with the previous policy while the kubelet's ConfigMap cache catches up.
func policyKey(policy string) string {
	return fmt.Sprintf("policy-%x.json", sha256.Sum256([]byte(policy)))
}

func MutatePolicy(cm *corev1.ConfigMap, env *t3codev1alpha1.T3Environment, policy string) {
	cm.Labels = withLabels(cm.Labels, Labels(env))
	cm.Data = map[string]string{policyKey(policy): policy}
}

func MountPolicy(pod *corev1.PodSpec, policy string) {
	pod.Volumes = append(pod.Volumes, corev1.Volume{
		Name: PolicyName,
		VolumeSource: corev1.VolumeSource{
			ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: PolicyName},
				DefaultMode:          ptr.To(int32(corev1.ConfigMapVolumeSourceDefaultMode)),
				Items:                []corev1.KeyToPath{{Key: policyKey(policy), Path: "policy.json"}},
			},
		},
	})
	server := &pod.Containers[0]
	server.VolumeMounts = append(server.VolumeMounts, corev1.VolumeMount{
		Name: PolicyName, MountPath: "/etc/t3code/policy.json", SubPath: "policy.json", ReadOnly: true,
	})
}
