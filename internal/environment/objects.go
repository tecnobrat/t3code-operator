package environment

import (
	"fmt"
	"maps"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
)

var MiddlewareGVK = schema.GroupVersionKind{Group: "traefik.io", Version: "v1alpha1", Kind: "Middleware"}

func withLabels(current, desired map[string]string) map[string]string {
	if current == nil {
		current = map[string]string{}
	}
	maps.Copy(current, desired)
	return current
}

func MutateNamespace(ns *corev1.Namespace, env *t3codev1alpha1.T3Environment) {
	ns.Labels = withLabels(ns.Labels, Labels(env))
	ns.Labels["pod-security.kubernetes.io/enforce"] = "restricted"
}

func MutateHomeClaim(pvc *corev1.PersistentVolumeClaim, env *t3codev1alpha1.T3Environment) {
	pvc.Labels = withLabels(pvc.Labels, Labels(env))
	if !pvc.CreationTimestamp.IsZero() {
		return
	}
	pvc.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}
	pvc.Spec.StorageClassName = nil
	if class := env.Spec.Storage.StorageClassName; class != nil && *class != "" {
		pvc.Spec.StorageClassName = class
	}
	pvc.Spec.Resources.Requests = corev1.ResourceList{corev1.ResourceStorage: env.Spec.Storage.Size}
}

func MutateServiceAccount(sa *corev1.ServiceAccount, env *t3codev1alpha1.T3Environment) {
	sa.Labels = withLabels(sa.Labels, Labels(env))
	sa.AutomountServiceAccountToken = ptr.To(false)
}

// MutateDeployment runs image, the environment's Image as the reconciler resolved it, in both containers.
func MutateDeployment(d *appsv1.Deployment, env *t3codev1alpha1.T3Environment, cfg Config, image string) {
	labels := Labels(env)
	d.Labels = withLabels(d.Labels, labels)
	if d.CreationTimestamp.IsZero() {
		d.Spec.Selector = &metav1.LabelSelector{MatchLabels: labels}
	}

	replicas := int32(1)
	if env.Spec.Suspend {
		replicas = 0
	}
	d.Spec.Replicas = &replicas
	d.Spec.Strategy = appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}
	d.Spec.Template.Labels = withLabels(d.Spec.Template.Labels, labels)
	d.Spec.Template.Spec = podSpec(env, cfg, image)
}

// Image is the image an environment runs: spec.image as given, else its channel's image, tagged with spec.version
// when that pins a release.
func Image(env *t3codev1alpha1.T3Environment, cfg Config) string {
	if env.Spec.Image != "" {
		return env.Spec.Image
	}
	image := cfg.DefaultImage
	if env.Spec.Channel == t3codev1alpha1.ChannelNightly {
		image = cfg.NightlyImage
	}
	if env.Spec.Version == "" {
		return image
	}
	return withTag(image, env.Spec.Version)
}

func withTag(image, tag string) string {
	image, _, _ = strings.Cut(image, "@")
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	return image + ":" + tag
}

func podSpec(env *t3codev1alpha1.T3Environment, cfg Config, image string) corev1.PodSpec {
	var pullSecrets []corev1.LocalObjectReference
	if cfg.ImagePullSecret != "" {
		pullSecrets = []corev1.LocalObjectReference{{Name: cfg.ImagePullSecret}}
	}

	identity := corev1.EnvVar{Name: "T3CODE_ADMIN_USER_HEADER", Value: cfg.UserHeader}
	if cfg.OIDCURL != "" {
		identity = corev1.EnvVar{Name: "T3CODE_ADMIN_OIDC_URL", Value: cfg.OIDCURL}
	}
	// Explicit API server defaults keep CreateOrUpdate from seeing a difference, and updating, on every reconcile.
	pod := corev1.PodSpec{
		Hostname:                      env.Name,
		RestartPolicy:                 corev1.RestartPolicyAlways,
		DNSPolicy:                     corev1.DNSClusterFirst,
		SchedulerName:                 corev1.DefaultSchedulerName,
		TerminationGracePeriodSeconds: ptr.To(int64(corev1.DefaultTerminationGracePeriodSeconds)),
		ServiceAccountName:            WorkloadName,
		DeprecatedServiceAccount:      WorkloadName,
		AutomountServiceAccountToken:  ptr.To(false),
		// Service links would inject T3CODE_PORT=tcp://... for the `t3code` Service, which T3 Code reads as its port.
		EnableServiceLinks: ptr.To(false),
		// The admin sidecar's "t3 auth session revoke" checks the server PID before sending it the revocation.
		ShareProcessNamespace: ptr.To(true),
		ImagePullSecrets:      pullSecrets,
		SecurityContext: &corev1.PodSecurityContext{
			RunAsNonRoot: ptr.To(true),
			RunAsUser:    ptr.To(int64(UserID)),
			RunAsGroup:   ptr.To(int64(UserID)),
			FSGroup:      ptr.To(int64(UserID)),
			// Avoids a recursive chmod of the home volume on every mount, which would loosen ~/.ssh key permissions.
			FSGroupChangePolicy: ptr.To(corev1.FSGroupChangeOnRootMismatch),
			SeccompProfile:      &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		Containers: []corev1.Container{
			{
				Name:            WorkloadName,
				Image:           image,
				ImagePullPolicy: corev1.PullAlways,
				Env: []corev1.EnvVar{
					{Name: "HOME", Value: HomeDir},
					{Name: "T3CODE_ENVIRONMENT_LABEL", Value: DisplayName(env, cfg)},
					// Without it T3 Code guesses from the node's DMI data, so the icon would vary by node.
					{Name: "T3CODE_ENVIRONMENT_MACHINE_KIND", Value: "cloud"},
				},
				Ports:                    []corev1.ContainerPort{{Name: "http", ContainerPort: ServerPort, Protocol: corev1.ProtocolTCP}},
				ReadinessProbe:           readinessProbe(corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromString("http")}}),
				TerminationMessagePath:   corev1.TerminationMessagePathDefault,
				TerminationMessagePolicy: corev1.TerminationMessageReadFile,
				Resources:                env.Spec.Resources,
				SecurityContext:          containerSecurityContext(),
				VolumeMounts:             homeMounts(),
			},
			{
				Name:            AdminContainerName,
				Image:           image,
				ImagePullPolicy: corev1.PullAlways,
				Command:         []string{AdminCommand},
				Env: []corev1.EnvVar{
					{Name: "HOME", Value: HomeDir},
					{Name: "T3CODE_ADMIN_OWNER", Value: Owner(env)},
					{Name: "T3CODE_ADMIN_BASE_URL", Value: URL(env, cfg)},
					{Name: "T3CODE_ADMIN_BASE_PATH", Value: AdminPathPrefix},
					{Name: "T3CODE_ADMIN_LISTEN", Value: fmt.Sprintf(":%d", cfg.adminPort())},
					{Name: "T3CODE_ADMIN_T3_BASE_DIR", Value: T3BaseDir},
					identity,
				},
				Ports: []corev1.ContainerPort{{Name: "admin", ContainerPort: cfg.adminPort(), Protocol: corev1.ProtocolTCP}},
				ReadinessProbe: readinessProbe(corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{
					Path:   AdminHealthzPath,
					Port:   intstr.FromString("admin"),
					Scheme: corev1.URISchemeHTTP,
				}}),
				TerminationMessagePath:   corev1.TerminationMessagePathDefault,
				TerminationMessagePolicy: corev1.TerminationMessageReadFile,
				SecurityContext:          containerSecurityContext(),
				VolumeMounts:             homeMounts(),
			},
		},
		Volumes: []corev1.Volume{{
			Name: HomeClaimName,
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: HomeClaimName},
			},
		}},
	}
	configureGit(&pod, env, cfg)
	if env.Spec.Tailscale.Enabled {
		main := &pod.Containers[0]
		main.Env = append(main.Env, corev1.EnvVar{Name: "T3CODE_TAILSCALE_SERVE", Value: "true"})
		if cfg.TailscaleRequiredTailnet != "" {
			main.Env = append(main.Env, corev1.EnvVar{Name: "T3CODE_TAILSCALE_REQUIRED_TAILNET", Value: cfg.TailscaleRequiredTailnet})
		}
	}
	return pod
}

func configureGit(pod *corev1.PodSpec, env *t3codev1alpha1.T3Environment, cfg Config) {
	git := env.Spec.Git
	main := &pod.Containers[0]
	// Kubelet expands $(VAR) in literal environment values, including user-supplied names.
	add := func(name, value string) {
		if value != "" {
			main.Env = append(main.Env, corev1.EnvVar{Name: name, Value: strings.ReplaceAll(value, "$", "$$")})
		}
	}
	add("T3CODE_GIT_NAME", git.Name)
	add("T3CODE_GIT_EMAIL", git.Email)
	add("T3CODE_GIT_AUTH", git.GitHub.Auth)
	if git.GitHub.Auth == "generateSSH" {
		add("T3CODE_GIT_KEY_COMMENT", Owner(env)+"@"+Hostname(env, cfg))
	}

	ref, file := git.GitHub.TokenSecretRef, "token"
	if git.GitHub.Auth == "ssh" {
		ref, file = git.GitHub.SSHKeySecretRef, "identity"
	}
	if ref == nil {
		return
	}
	const volume = "github-credentials"
	pod.Volumes = append(pod.Volumes, corev1.Volume{
		Name: volume,
		VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
			SecretName:  ref.Name,
			DefaultMode: ptr.To(int32(0o440)),
			Items:       []corev1.KeyToPath{{Key: ref.Key, Path: file}},
		}},
	})
	mount := corev1.VolumeMount{Name: volume, MountPath: "/run/t3code-git", ReadOnly: true}
	if git.GitHub.Auth == "ssh" {
		// Pin the private key to the public key derived at startup until the next rollout.
		mount.SubPath = file
		mount.MountPath += "/" + file
	}
	main.VolumeMounts = append(main.VolumeMounts, mount)
}

func readinessProbe(handler corev1.ProbeHandler) *corev1.Probe {
	return &corev1.Probe{
		ProbeHandler:     handler,
		TimeoutSeconds:   1,
		PeriodSeconds:    10,
		SuccessThreshold: 1,
		FailureThreshold: 3,
	}
}

func containerSecurityContext() *corev1.SecurityContext {
	return &corev1.SecurityContext{
		AllowPrivilegeEscalation: ptr.To(false),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
	}
}

func homeMounts() []corev1.VolumeMount {
	return []corev1.VolumeMount{{Name: HomeClaimName, MountPath: HomeDir}}
}

func MutateService(svc *corev1.Service, env *t3codev1alpha1.T3Environment, cfg Config) {
	target := intstr.FromString("admin")
	if cfg.OIDCURL != "" {
		target = intstr.FromInt32(cfg.adminPort())
	}
	svc.Labels = withLabels(svc.Labels, Labels(env))
	svc.Spec.Selector = Labels(env)
	svc.Spec.Ports = []corev1.ServicePort{
		{Name: "http", Port: ServerPort, TargetPort: intstr.FromString("http"), Protocol: corev1.ProtocolTCP},
		{Name: "admin", Port: cfg.adminPort(), TargetPort: target, Protocol: corev1.ProtocolTCP},
	}
}

// MutateNetworkPolicy admits only the gateway data plane: the admin sidecar trusts the identity header forwardAuth
// sets, so any other in-cluster caller could forge it.
func MutateNetworkPolicy(np *networkingv1.NetworkPolicy, env *t3codev1alpha1.T3Environment, cfg Config) {
	np.Labels = withLabels(np.Labels, Labels(env))
	np.Spec = networkingv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{MatchLabels: Labels(env)},
		PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		Ingress: []networkingv1.NetworkPolicyIngressRule{{
			From: ingressPeers(cfg),
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromString("http"))},
				{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromString("admin"))},
			},
		}},
	}
}

func ingressPeers(cfg Config) []networkingv1.NetworkPolicyPeer {
	var peers []networkingv1.NetworkPolicyPeer
	if ns := cfg.IngressSourceNamespace(); ns != "" {
		peers = append(peers, networkingv1.NetworkPolicyPeer{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: ns}},
		})
	}
	for _, cidr := range cfg.IngressCIDRs {
		peers = append(peers, networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: cidr}})
	}
	return peers
}

func NewMiddleware(namespace string) *unstructured.Unstructured {
	mw := &unstructured.Unstructured{}
	mw.SetGroupVersionKind(MiddlewareGVK)
	mw.SetNamespace(namespace)
	mw.SetName(MiddlewareName)
	return mw
}

func MutateMiddleware(mw *unstructured.Unstructured, env *t3codev1alpha1.T3Environment, cfg Config) error {
	mw.SetLabels(withLabels(mw.GetLabels(), Labels(env)))
	return unstructured.SetNestedMap(mw.Object, map[string]any{
		"address":             cfg.TraefikForwardAuthURL,
		"trustForwardHeader":  true,
		"authResponseHeaders": authResponseHeaders(cfg),
	}, "spec", "forwardAuth")
}

func authResponseHeaders(cfg Config) []any {
	headers := []any{cfg.UserHeader}
	if cfg.GroupsHeader != "" {
		headers = append(headers, cfg.GroupsHeader)
	}
	return headers
}

func MutateHTTPRoute(route *gatewayv1.HTTPRoute, env *t3codev1alpha1.T3Environment, cfg Config) {
	route.Labels = withLabels(route.Labels, Labels(env))
	for key, value := range cfg.RouteAnnotations {
		metav1.SetMetaDataAnnotation(&route.ObjectMeta, key, strings.ReplaceAll(value, "{url}", URL(env, cfg)))
	}
	gatewayNamespace := gatewayv1.Namespace(cfg.GatewayNamespace)
	// Spells out the Gateway API CRD defaults so CreateOrUpdate does not update the route on every reconcile.
	route.Spec = gatewayv1.HTTPRouteSpec{
		CommonRouteSpec: gatewayv1.CommonRouteSpec{
			ParentRefs: []gatewayv1.ParentReference{{
				Group:     ptr.To(gatewayv1.Group(gatewayv1.GroupName)),
				Kind:      ptr.To(gatewayv1.Kind("Gateway")),
				Name:      gatewayv1.ObjectName(cfg.GatewayName),
				Namespace: &gatewayNamespace,
			}},
		},
		Hostnames: []gatewayv1.Hostname{gatewayv1.Hostname(Hostname(env, cfg))},
		Rules: []gatewayv1.HTTPRouteRule{
			{
				Matches: []gatewayv1.HTTPRouteMatch{{
					Path: &gatewayv1.HTTPPathMatch{
						Type:  ptr.To(gatewayv1.PathMatchExact),
						Value: ptr.To(AdminHealthzPath),
					},
					Method: ptr.To(gatewayv1.HTTPMethodGet),
				}},
				BackendRefs: serviceBackend(cfg.adminPort()),
			},
			{
				Matches: []gatewayv1.HTTPRouteMatch{{
					Path: &gatewayv1.HTTPPathMatch{
						Type:  ptr.To(gatewayv1.PathMatchPathPrefix),
						Value: ptr.To(AdminPathPrefix),
					},
				}},
				Filters:     adminFilters(cfg),
				BackendRefs: serviceBackend(cfg.adminPort()),
			},
			{
				Matches: []gatewayv1.HTTPRouteMatch{{
					Path: &gatewayv1.HTTPPathMatch{
						Type:  ptr.To(gatewayv1.PathMatchPathPrefix),
						Value: ptr.To("/"),
					},
				}},
				Filters:     serverFilters(),
				BackendRefs: serviceBackend(ServerPort),
			},
		},
	}
}

// T3 Code checks DPoP proofs against an https URL only when X-Forwarded-Proto is exactly "https", but some gateways
// (Traefik) send "wss" on WebSocket upgrades. Environments are always served over https, so pin it.
func serverFilters() []gatewayv1.HTTPRouteFilter {
	return []gatewayv1.HTTPRouteFilter{{
		Type: gatewayv1.HTTPRouteFilterRequestHeaderModifier,
		RequestHeaderModifier: &gatewayv1.HTTPHeaderFilter{
			Set: []gatewayv1.HTTPHeader{{Name: "X-Forwarded-Proto", Value: "https"}},
		},
	}}
}

func adminFilters(cfg Config) []gatewayv1.HTTPRouteFilter {
	if !cfg.TraefikForwardAuth() {
		return nil
	}
	return []gatewayv1.HTTPRouteFilter{{
		Type: gatewayv1.HTTPRouteFilterExtensionRef,
		ExtensionRef: &gatewayv1.LocalObjectReference{
			Group: gatewayv1.Group(MiddlewareGVK.Group),
			Kind:  gatewayv1.Kind(MiddlewareGVK.Kind),
			Name:  MiddlewareName,
		},
	}}
}

func serviceBackend(port gatewayv1.PortNumber) []gatewayv1.HTTPBackendRef {
	return []gatewayv1.HTTPBackendRef{{
		BackendRef: gatewayv1.BackendRef{
			BackendObjectReference: gatewayv1.BackendObjectReference{
				Group: ptr.To(gatewayv1.Group("")),
				Kind:  ptr.To(gatewayv1.Kind("Service")),
				Name:  WorkloadName,
				Port:  ptr.To(port),
			},
			Weight: ptr.To(int32(1)),
		},
	}}
}
