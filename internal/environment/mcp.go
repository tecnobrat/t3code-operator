package environment

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
)

const PolicyName = "t3code-policy"

type PolicyFile struct {
	mountPath string
	content   string
}

type claudeSettings struct {
	DisableConnectors bool                         `json:"disableClaudeAiConnectors,omitempty"`
	Servers           map[string]map[string]string `json:"managedMcpServers,omitempty"`
	Marketplaces      map[string]claudeMarketplace `json:"extraKnownMarketplaces,omitempty"`
	Plugins           map[string]bool              `json:"enabledPlugins,omitempty"`
}

type claudeMarketplace struct {
	Source     map[string]string `json:"source"`
	AutoUpdate bool              `json:"autoUpdate"`
}

type codexSettings struct {
	Servers      map[string]map[string]string `toml:"mcp_servers,omitempty"`
	Marketplaces map[string]map[string]string `toml:"marketplaces,omitempty"`
	Plugins      map[string]map[string]bool   `toml:"plugins,omitempty"`
}

func PolicyFiles(env *t3codev1alpha1.T3Environment, cfg Config) ([]PolicyFile, error) {
	spec := env.Spec
	claude := claudeSettings{
		DisableConnectors: !spec.EnableCloudConnectors,
		Servers:           make(map[string]map[string]string),
		Marketplaces:      make(map[string]claudeMarketplace),
		Plugins:           make(map[string]bool),
	}
	codex := codexSettings{
		Servers:      make(map[string]map[string]string),
		Marketplaces: make(map[string]map[string]string),
		Plugins:      make(map[string]map[string]bool),
	}
	addServer := func(name, endpoint string) {
		claude.Servers[name] = map[string]string{"type": "http", "url": endpoint}
		codex.Servers[name] = map[string]string{"url": endpoint}
	}
	for name, server := range spec.MCPServers {
		addServer(name, server.URL)
	}
	for name, endpoint := range cfg.MCPServers {
		addServer(name, endpoint)
	}

	addMarketplace := func(name, repo string) {
		claude.Marketplaces[name] = claudeMarketplace{Source: map[string]string{"source": "git", "url": repo}, AutoUpdate: true}
		codex.Marketplaces[name] = map[string]string{"source_type": "git", "source": repo}
	}
	for name, market := range spec.PluginMarketplaces {
		addMarketplace(name, market.URL)
	}
	for name, repo := range cfg.PluginMarketplaces {
		addMarketplace(name, repo)
	}
	for _, id := range slices.Concat(spec.Plugins, cfg.Plugins) {
		claude.Plugins[id] = true
		codex.Plugins[id] = map[string]bool{"enabled": true}
	}

	hasTools := len(claude.Servers)+len(claude.Marketplaces)+len(claude.Plugins) > 0
	var files []PolicyFile
	if claude.DisableConnectors || hasTools {
		data, err := json.Marshal(claude)
		if err != nil {
			return nil, err
		}
		files = append(files, PolicyFile{"/etc/claude-code/managed-settings.d/10-t3code.json", string(data)})
	}
	if hasTools {
		data, err := toml.Marshal(codex)
		if err != nil {
			return nil, err
		}
		files = append(files, PolicyFile{"/etc/codex/config.toml", string(data)})
	}
	if !spec.EnableCloudConnectors {
		files = append(files, PolicyFile{"/etc/codex/requirements.toml", "[features]\napps = false\n"})
	}
	if id := cfg.TailscaleRequiredTailnet; spec.Tailscale.Enabled && id != "" {
		files = append(files, PolicyFile{"/etc/tailscale/syspolicy.json", fmt.Sprintf(`{"Tailnet":%q}`, "required:"+id)})
	}
	return files, nil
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
