package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Channel is the upstream T3 Code release track an environment follows.
// +kubebuilder:validation:Enum=latest;nightly
type Channel string

const (
	ChannelLatest  Channel = "latest"
	ChannelNightly Channel = "nightly"
)

// +kubebuilder:validation:XValidation:rule="!has(self.image) || !has(self.version)",message="set image or version, not both"
type T3EnvironmentSpec struct {
	// Git configures commit identity and GitHub access at environment startup.
	// +optional
	Git GitSpec `json:"git,omitzero"`

	// Channel selects the stable (latest) or nightly T3 Code environment image.
	// +kubebuilder:default=latest
	// +optional
	Channel Channel `json:"channel,omitempty"`

	// Version pins the environment to one T3 Code release of its channel, such as 0.1.13 or
	// 0.1.14-nightly.20261201.5564. Empty follows the channel's newest release.
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`
	// +optional
	Version string `json:"version,omitempty"`

	// Image replaces the channel's image entirely and is used as given. It must be built from the default image,
	// which provides the t3 and t3code-admin binaries both containers run.
	// +optional
	Image string `json:"image,omitempty"`

	// Owner is the username, as the auth layer reports it in the identity header, allowed into the admin app. Defaults to the resource name.
	// +optional
	Owner string `json:"owner,omitempty"`

	// DisplayName is the name T3 Code shows for this environment. Defaults to the environment's route hostname. A
	// name the user sets in T3 Code's own settings takes precedence.
	// +kubebuilder:validation:MaxLength=64
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// MCPServers supplies HTTPS endpoints to Claude Code and Codex. Operator-wide names take precedence.
	// +kubebuilder:validation:MaxProperties=64
	// +kubebuilder:validation:XValidation:rule="self.all(n, n.matches('^[a-z][a-z0-9_-]{0,47}$') && !(n in ['t3-code', 't3-code-direct']))",message="use an unreserved T3 Code MCP server name of up to 48 lowercase letters, digits, hyphens or underscores starting with a letter"
	// +optional
	MCPServers map[string]MCPServer `json:"mcpServers,omitempty"`

	// PluginMarketplaces registers Git marketplaces by name. Operator-wide names take precedence.
	// +kubebuilder:validation:MaxProperties=64
	// +kubebuilder:validation:XValidation:rule="self.all(n, n.matches('^[a-z0-9][a-z0-9_-]{0,63}$'))",message="use a lowercase marketplace name of up to 64 letters, digits, hyphens or underscores starting with a letter or digit"
	// +optional
	PluginMarketplaces map[string]PluginMarketplace `json:"pluginMarketplaces,omitempty"`

	// Plugins enables the listed plugin@marketplace IDs alongside operator-wide plugins.
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9][a-z0-9_-]{0,63}@[a-z0-9][a-z0-9_-]{0,63}$`
	// +optional
	Plugins []string `json:"plugins,omitempty"`

	// EnableCloudConnectors lets Claude Code and Codex load connectors from the user's claude.ai and ChatGPT
	// accounts. Defaults to false. Explicit MCP servers are unaffected.
	// +optional
	EnableCloudConnectors bool `json:"enableCloudConnectors,omitempty"`

	// Tailscale configures user-managed tailnet access for T3 Code.
	// +optional
	Tailscale TailscaleSpec `json:"tailscale,omitzero"`

	// Suspend scales the environment to zero while keeping its data.
	// +optional
	Suspend bool `json:"suspend,omitempty"`

	// +kubebuilder:default={}
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="storage is immutable"
	// +optional
	Storage StorageSpec `json:"storage,omitzero"`

	// Resources for the environment container. CPU and memory quantities must not be negative and a request must not
	// exceed its limit, so a spec the pod would reject is refused on write.
	// +kubebuilder:validation:XValidation:rule="!has(self.requests) || !('cpu' in self.requests) || !quantity(string(self.requests['cpu'])).isLessThan(quantity('0'))",message="cpu request must not be negative"
	// +kubebuilder:validation:XValidation:rule="!has(self.requests) || !('memory' in self.requests) || !quantity(string(self.requests['memory'])).isLessThan(quantity('0'))",message="memory request must not be negative"
	// +kubebuilder:validation:XValidation:rule="!has(self.limits) || !('cpu' in self.limits) || !quantity(string(self.limits['cpu'])).isLessThan(quantity('0'))",message="cpu limit must not be negative"
	// +kubebuilder:validation:XValidation:rule="!has(self.limits) || !('memory' in self.limits) || !quantity(string(self.limits['memory'])).isLessThan(quantity('0'))",message="memory limit must not be negative"
	// +kubebuilder:validation:XValidation:rule="!has(self.requests) || !has(self.limits) || !('cpu' in self.requests) || !('cpu' in self.limits) || !quantity(string(self.requests['cpu'])).isGreaterThan(quantity(string(self.limits['cpu'])))",message="cpu request must not exceed the cpu limit"
	// +kubebuilder:validation:XValidation:rule="!has(self.requests) || !has(self.limits) || !('memory' in self.requests) || !('memory' in self.limits) || !quantity(string(self.requests['memory'])).isGreaterThan(quantity(string(self.limits['memory'])))",message="memory request must not exceed the memory limit"
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`
}

type TailscaleSpec struct {
	// Enabled runs Tailscale in userspace and lets T3 Code manage Serve. The user signs in with tailscale up.
	// +optional
	Enabled bool `json:"enabled,omitempty"`
}

type MCPServer struct {
	// URL is the public endpoint. Never include credentials here. Each provider handles sign-in.
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:Pattern=`^https://[^/@?#{}\s\\]+([/?][^#{}\s\\]*)?$`
	// +kubebuilder:validation:XValidation:rule="isURL(self) && url(self).getHostname() != '' && (url(self).getPort() == '' || int(url(self).getPort()) <= 65535)",message="provide a valid HTTPS endpoint"
	URL string `json:"url"`
}

type PluginMarketplace struct {
	// URL is the HTTPS Git repository URL without credentials, query or fragment.
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:Pattern=`^https://[^/@?#{}\s\\]+/[^?#{}\s\\]+$`
	// +kubebuilder:validation:XValidation:rule="isURL(self) && url(self).getHostname() != '' && (url(self).getPort() == '' || int(url(self).getPort()) <= 65535)",message="provide a valid HTTPS repository URL"
	URL string `json:"url"`
}

type GitSpec struct {
	// +optional
	Name string `json:"name,omitempty"`
	// +optional
	Email string `json:"email,omitempty"`
	// +optional
	GitHub GitHubSpec `json:"github,omitzero"`
}

// +kubebuilder:validation:XValidation:rule="(has(self.auth) && self.auth == 'token') == has(self.tokenSecretRef)",message="tokenSecretRef is required only for token auth"
// +kubebuilder:validation:XValidation:rule="(has(self.auth) && self.auth == 'ssh') == has(self.sshKeySecretRef)",message="sshKeySecretRef is required only for ssh auth"
type GitHubSpec struct {
	// Auth defaults to gh on a fresh home. Omit it to preserve an existing user's setup.
	// +kubebuilder:validation:Enum=gh;token;ssh;generateSSH;none
	// +optional
	Auth string `json:"auth,omitempty"`
	// +optional
	TokenSecretRef *GitSecretRef `json:"tokenSecretRef,omitempty"`
	// +optional
	SSHKeySecretRef *GitSecretRef `json:"sshKeySecretRef,omitempty"`
}

// GitSecretRef selects one key in a Secret in the environment's namespace.
type GitSecretRef struct {
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`
	Name string `json:"name"`
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[-._a-zA-Z0-9]+$`
	// +kubebuilder:validation:XValidation:rule="self != '.' && !self.startsWith('..')",message="invalid Secret key"
	Key string `json:"key"`
}

type StorageSpec struct {
	// +kubebuilder:default="50Gi"
	// +kubebuilder:validation:XValidation:rule="quantity(string(self)).isGreaterThan(quantity('0'))",message="size must be greater than zero"
	// +optional
	Size resource.Quantity `json:"size,omitzero"`

	// +kubebuilder:validation:MaxLength=253
	// An empty class selects the cluster default; anything else must be a DNS subdomain, as the PVC requires.
	// +kubebuilder:validation:Pattern=`^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*)?$`
	// +optional
	StorageClassName *string `json:"storageClassName,omitempty"`
}

type T3EnvironmentStatus struct {
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// +optional
	URL string `json:"url,omitempty"`

	// Image is the image the environment runs, pinned by digest when the operator could resolve it.
	// +optional
	Image string `json:"image,omitempty"`

	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=t3env
// +kubebuilder:printcolumn:name="URL",type=string,JSONPath=`.status.url`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Channel",type=string,JSONPath=`.spec.channel`
// +kubebuilder:printcolumn:name="Version",type=string,JSONPath=`.spec.version`
// +kubebuilder:printcolumn:name="Suspended",type=boolean,JSONPath=`.spec.suspend`
// +kubebuilder:validation:XValidation:rule="self.metadata.name.size() <= 52 && self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="name must be a DNS label of at most 52 characters"
type T3Environment struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// +kubebuilder:default={}
	// +optional
	Spec   T3EnvironmentSpec   `json:"spec,omitempty"`
	Status T3EnvironmentStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type T3EnvironmentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []T3Environment `json:"items"`
}
