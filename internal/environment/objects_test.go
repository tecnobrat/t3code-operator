package environment

import (
	"reflect"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
)

func testEnv() *t3codev1alpha1.T3Environment {
	return &t3codev1alpha1.T3Environment{
		ObjectMeta: metav1.ObjectMeta{Name: "alice"},
		Spec: t3codev1alpha1.T3EnvironmentSpec{
			Storage: t3codev1alpha1.StorageSpec{Size: resource.MustParse("20Gi")},
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("2Gi")},
			},
		},
	}
}

func existing() metav1.ObjectMeta {
	return metav1.ObjectMeta{CreationTimestamp: metav1.Now()}
}

func TestNamesAndURL(t *testing.T) {
	env, cfg := testEnv(), validConfig()
	if got := NamespaceName(env); got != "t3code-env-alice" {
		t.Errorf("NamespaceName = %q", got)
	}
	if got := Hostname(env, cfg); got != "alice-t3.example.dev" {
		t.Errorf("Hostname = %q", got)
	}
	if got := URL(env, cfg); got != "https://alice-t3.example.dev" {
		t.Errorf("URL = %q", got)
	}
}

func TestLabels(t *testing.T) {
	want := map[string]string{
		"app.kubernetes.io/name":           "t3code",
		"app.kubernetes.io/managed-by":     "t3code-operator",
		"t3code.tecnobrat.com/environment": "alice",
	}
	got := Labels(testEnv())
	if len(got) != len(want) {
		t.Fatalf("Labels = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("Labels[%q] = %q, want %q", k, got[k], v)
		}
	}
}

func TestMutateNamespaceMergesLabels(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"foo": "bar"}}}
	MutateNamespace(ns, testEnv())
	if ns.Labels["foo"] != "bar" {
		t.Error("foreign label removed")
	}
	if ns.Labels[ManagedByLabel] != ManagedByValue || ns.Labels[EnvironmentLabel] != "alice" {
		t.Errorf("missing operator labels: %v", ns.Labels)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Errorf("missing pod-security label: %v", ns.Labels)
	}
}

func TestMutateHomeClaimOnCreate(t *testing.T) {
	pvc := &corev1.PersistentVolumeClaim{}
	MutateHomeClaim(pvc, testEnv())
	if got := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; got.String() != "20Gi" {
		t.Errorf("storage request = %s, want 20Gi", got.String())
	}
	if len(pvc.Spec.AccessModes) != 1 || pvc.Spec.AccessModes[0] != corev1.ReadWriteOnce {
		t.Errorf("access modes = %v", pvc.Spec.AccessModes)
	}
	if pvc.Spec.StorageClassName != nil {
		t.Errorf("storage class = %v, want nil", *pvc.Spec.StorageClassName)
	}
	if pvc.Labels[EnvironmentLabel] != "alice" {
		t.Errorf("labels = %v", pvc.Labels)
	}
}

func TestMutateHomeClaimEmptyStorageClassUsesDefault(t *testing.T) {
	env := testEnv()
	env.Spec.Storage.StorageClassName = ptr.To("")
	pvc := &corev1.PersistentVolumeClaim{}
	MutateHomeClaim(pvc, env)
	if pvc.Spec.StorageClassName != nil {
		t.Errorf("storage class = %q, want nil so the cluster default applies", *pvc.Spec.StorageClassName)
	}
}

func TestMutateHomeClaimPassesThroughStorageClass(t *testing.T) {
	env := testEnv()
	env.Spec.Storage.StorageClassName = ptr.To("fast")
	pvc := &corev1.PersistentVolumeClaim{}
	MutateHomeClaim(pvc, env)
	if pvc.Spec.StorageClassName == nil || *pvc.Spec.StorageClassName != "fast" {
		t.Errorf("storage class = %v, want fast", pvc.Spec.StorageClassName)
	}
}

func TestMutateHomeClaimLeavesExistingSpec(t *testing.T) {
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: existing()}
	pvc.Spec.Resources.Requests = corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}
	MutateHomeClaim(pvc, testEnv())
	if got := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; got.String() != "10Gi" {
		t.Errorf("storage request = %s, want unchanged 10Gi", got.String())
	}
	if pvc.Labels[EnvironmentLabel] != "alice" {
		t.Errorf("labels not applied to existing claim: %v", pvc.Labels)
	}
}

func TestMutateServiceAccountDisablesTokenMount(t *testing.T) {
	sa := &corev1.ServiceAccount{}
	MutateServiceAccount(sa, testEnv())
	if sa.AutomountServiceAccountToken == nil || *sa.AutomountServiceAccountToken {
		t.Error("AutomountServiceAccountToken should be false")
	}
}

func TestMutateDeploymentRunning(t *testing.T) {
	d := &appsv1.Deployment{}
	MutateDeployment(d, testEnv(), validConfig(), Image(testEnv(), validConfig()))

	if d.Spec.Replicas == nil || *d.Spec.Replicas != 1 {
		t.Errorf("replicas = %v, want 1", d.Spec.Replicas)
	}
	if d.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
		t.Errorf("strategy = %s, want Recreate", d.Spec.Strategy.Type)
	}
	if d.Spec.Selector == nil || d.Spec.Selector.MatchLabels[EnvironmentLabel] != "alice" {
		t.Errorf("selector = %v", d.Spec.Selector)
	}
	if d.Spec.Template.Labels[EnvironmentLabel] != "alice" {
		t.Errorf("template labels = %v", d.Spec.Template.Labels)
	}

	pod := d.Spec.Template.Spec
	if pod.Hostname != "alice" {
		t.Errorf("hostname = %q, want alice", pod.Hostname)
	}
	if pod.ServiceAccountName != WorkloadName || pod.AutomountServiceAccountToken == nil || *pod.AutomountServiceAccountToken {
		t.Errorf("service account settings wrong: %q %v", pod.ServiceAccountName, pod.AutomountServiceAccountToken)
	}
	if pod.EnableServiceLinks == nil || *pod.EnableServiceLinks {
		t.Errorf("EnableServiceLinks = %v, want false", pod.EnableServiceLinks)
	}
	if pod.SecurityContext == nil || *pod.SecurityContext.RunAsUser != UserID || *pod.SecurityContext.FSGroup != UserID {
		t.Errorf("pod security context = %+v", pod.SecurityContext)
	}
	if sc := pod.SecurityContext; sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot {
		t.Errorf("pod RunAsNonRoot = %v, want true", sc.RunAsNonRoot)
	}
	if sc := pod.SecurityContext; sc.SeccompProfile == nil || sc.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Errorf("seccomp profile = %+v, want RuntimeDefault", sc.SeccompProfile)
	}
	if sc := pod.SecurityContext; sc.FSGroupChangePolicy == nil || *sc.FSGroupChangePolicy != corev1.FSGroupChangeOnRootMismatch {
		t.Errorf("FSGroupChangePolicy = %v, want OnRootMismatch", sc.FSGroupChangePolicy)
	}
	if len(pod.ImagePullSecrets) != 1 || pod.ImagePullSecrets[0].Name != "pull" {
		t.Errorf("image pull secrets = %v", pod.ImagePullSecrets)
	}
	if len(pod.Volumes) != 1 || pod.Volumes[0].PersistentVolumeClaim == nil || pod.Volumes[0].PersistentVolumeClaim.ClaimName != HomeClaimName {
		t.Errorf("volumes = %+v", pod.Volumes)
	}

	if len(pod.Containers) != 2 {
		t.Fatalf("containers = %d, want 2", len(pod.Containers))
	}
	c := pod.Containers[0]
	if c.Image != "registry.example/env:latest" || c.ImagePullPolicy != corev1.PullAlways {
		t.Errorf("image = %q policy = %q", c.Image, c.ImagePullPolicy)
	}
	if len(c.Ports) != 1 || c.Ports[0].ContainerPort != ServerPort || c.Ports[0].Name != "http" {
		t.Errorf("ports = %+v", c.Ports)
	}
	if len(c.VolumeMounts) != 1 || c.VolumeMounts[0].MountPath != HomeDir {
		t.Errorf("volume mounts = %+v", c.VolumeMounts)
	}
	wantEnv := []corev1.EnvVar{
		{Name: "HOME", Value: HomeDir},
		{Name: "T3CODE_ENVIRONMENT_LABEL", Value: "alice-t3.example.dev"},
		{Name: "T3CODE_ENVIRONMENT_MACHINE_KIND", Value: "cloud"},
	}
	if !reflect.DeepEqual(c.Env, wantEnv) {
		t.Errorf("env = %+v, want %+v", c.Env, wantEnv)
	}
	if c.ReadinessProbe == nil || c.ReadinessProbe.TCPSocket == nil || c.ReadinessProbe.TCPSocket.Port != intstr.FromString("http") {
		t.Errorf("readiness probe = %+v", c.ReadinessProbe)
	}
	if got := c.Resources.Requests[corev1.ResourceMemory]; got.String() != "2Gi" {
		t.Errorf("memory request = %s, want 2Gi", got.String())
	}
	if c.SecurityContext == nil || c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Errorf("container security context = %+v", c.SecurityContext)
	}
	if caps := c.SecurityContext.Capabilities; caps == nil || len(caps.Drop) != 1 || caps.Drop[0] != "ALL" {
		t.Errorf("capabilities = %+v, want drop [ALL]", caps)
	}
}

func TestDisplayNameOverridesLabel(t *testing.T) {
	env, cfg := testEnv(), validConfig()
	if got := DisplayName(env, cfg); got != "alice-t3.example.dev" {
		t.Errorf("default DisplayName = %q", got)
	}
	env.Spec.DisplayName = "Alice's box"
	d := &appsv1.Deployment{}
	MutateDeployment(d, env, cfg, Image(env, cfg))
	if got := d.Spec.Template.Spec.Containers[0].Env[1]; got.Name != "T3CODE_ENVIRONMENT_LABEL" || got.Value != "Alice's box" {
		t.Errorf("label env = %+v", got)
	}
}

func TestMutateDeploymentSuspended(t *testing.T) {
	env := testEnv()
	env.Spec.Suspend = true
	d := &appsv1.Deployment{}
	MutateDeployment(d, env, validConfig(), Image(env, validConfig()))
	if d.Spec.Replicas == nil || *d.Spec.Replicas != 0 {
		t.Errorf("replicas = %v, want 0", d.Spec.Replicas)
	}
}

func TestMutateDeploymentImageOverride(t *testing.T) {
	env := testEnv()
	env.Spec.Image = "registry.example/custom:dev"
	d := &appsv1.Deployment{}
	MutateDeployment(d, env, validConfig(), Image(env, validConfig()))
	if got := d.Spec.Template.Spec.Containers[0].Image; got != "registry.example/custom:dev" {
		t.Errorf("image = %q", got)
	}
}

func TestImageFollowsChannelAndVersion(t *testing.T) {
	for _, tc := range []struct {
		channel        t3codev1alpha1.Channel
		version, image string
		want           string
	}{
		{"", "", "", "registry.example/env:latest"},
		{t3codev1alpha1.ChannelLatest, "", "", "registry.example/env:latest"},
		{t3codev1alpha1.ChannelNightly, "", "", "registry.example/env-nightly:latest"},
		{t3codev1alpha1.ChannelLatest, "0.1.13", "", "registry.example/env:0.1.13"},
		{t3codev1alpha1.ChannelNightly, "0.1.14-nightly.20261201.5564", "", "registry.example/env-nightly:0.1.14-nightly.20261201.5564"},
		{t3codev1alpha1.ChannelNightly, "", "registry.example/custom:dev", "registry.example/custom:dev"},
	} {
		env := testEnv()
		env.Spec.Channel, env.Spec.Version, env.Spec.Image = tc.channel, tc.version, tc.image
		if got := Image(env, validConfig()); got != tc.want {
			t.Errorf("channel %q version %q image %q: image = %q, want %q", tc.channel, tc.version, tc.image, got, tc.want)
		}
	}
}

func TestImageVersionReplacesConfiguredTagOrDigest(t *testing.T) {
	env := testEnv()
	env.Spec.Version = "0.1.13"
	for _, configured := range []string{
		"registry.example:5000/team/env",
		"registry.example:5000/team/env:latest",
		"registry.example:5000/team/env:latest@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	} {
		cfg := validConfig()
		cfg.DefaultImage = configured
		if got := Image(env, cfg); got != "registry.example:5000/team/env:0.1.13" {
			t.Errorf("%s: image = %q", configured, got)
		}
	}
}

func TestMutateDeploymentRunsGivenImageInBothContainers(t *testing.T) {
	d := &appsv1.Deployment{}
	MutateDeployment(d, testEnv(), validConfig(), "registry.example/env:latest@sha256:abc")
	for _, c := range d.Spec.Template.Spec.Containers {
		if c.Image != "registry.example/env:latest@sha256:abc" {
			t.Errorf("%s image = %q", c.Name, c.Image)
		}
	}
}

func TestMutateDeploymentWithoutPullSecret(t *testing.T) {
	cfg := validConfig()
	cfg.ImagePullSecret = ""
	d := &appsv1.Deployment{}
	MutateDeployment(d, testEnv(), cfg, Image(testEnv(), cfg))
	if d.Spec.Template.Spec.ImagePullSecrets != nil {
		t.Errorf("image pull secrets = %v, want nil", d.Spec.Template.Spec.ImagePullSecrets)
	}
}

func TestMutateDeploymentKeepsExistingSelector(t *testing.T) {
	d := &appsv1.Deployment{ObjectMeta: existing()}
	d.Spec.Selector = &metav1.LabelSelector{MatchLabels: map[string]string{"legacy": "true"}}
	MutateDeployment(d, testEnv(), validConfig(), Image(testEnv(), validConfig()))
	if d.Spec.Selector.MatchLabels["legacy"] != "true" || len(d.Spec.Selector.MatchLabels) != 1 {
		t.Errorf("selector changed: %v", d.Spec.Selector.MatchLabels)
	}
}

func TestMutateDeploymentUpdatesExisting(t *testing.T) {
	d := &appsv1.Deployment{ObjectMeta: existing()}
	MutateDeployment(d, testEnv(), validConfig(), Image(testEnv(), validConfig()))

	env := testEnv()
	env.Spec.Image = "registry.example/custom:v2"
	env.Spec.Resources.Requests[corev1.ResourceMemory] = resource.MustParse("4Gi")
	MutateDeployment(d, env, validConfig(), Image(env, validConfig()))

	c := d.Spec.Template.Spec.Containers[0]
	if c.Image != "registry.example/custom:v2" {
		t.Errorf("image = %q, want updated", c.Image)
	}
	if got := c.Resources.Requests[corev1.ResourceMemory]; got.String() != "4Gi" {
		t.Errorf("memory request = %s, want 4Gi", got.String())
	}
}

func TestMutateService(t *testing.T) {
	svc := &corev1.Service{}
	MutateService(svc, testEnv(), validConfig())
	if svc.Spec.Selector[EnvironmentLabel] != "alice" {
		t.Errorf("selector = %v", svc.Spec.Selector)
	}
	ports := svc.Spec.Ports
	if len(ports) != 2 {
		t.Fatalf("ports = %+v, want 2", ports)
	}
	if ports[0].Name != "http" || ports[0].Port != ServerPort || ports[0].TargetPort != intstr.FromString("http") {
		t.Errorf("http port = %+v", ports[0])
	}
	if ports[1].Name != "admin" || ports[1].Port != AdminPort || ports[1].TargetPort != intstr.FromString("admin") {
		t.Errorf("admin port = %+v", ports[1])
	}
}

func TestMutateNetworkPolicyAdmitsOnlyTheGateway(t *testing.T) {
	np := &networkingv1.NetworkPolicy{}
	MutateNetworkPolicy(np, testEnv(), validConfig())
	if np.Spec.PodSelector.MatchLabels[EnvironmentLabel] != "alice" || len(np.Spec.Ingress) != 1 {
		t.Fatalf("spec = %+v", np.Spec)
	}
	from := np.Spec.Ingress[0].From
	if len(from) != 1 || from[0].NamespaceSelector.MatchLabels[corev1.LabelMetadataName] != "gw-system" || from[0].PodSelector != nil {
		t.Errorf("from = %+v, want only the gateway namespace", from)
	}

	cfg := validConfig()
	cfg.IngressNamespace = "gw-proxies"
	MutateNetworkPolicy(np, testEnv(), cfg)
	if got := np.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels[corev1.LabelMetadataName]; got != "gw-proxies" {
		t.Errorf("ingress namespace = %q, want the override", got)
	}
}

func TestMutateMiddleware(t *testing.T) {
	mw := NewMiddleware("t3code-env-alice")
	if err := MutateMiddleware(mw, testEnv(), validConfig()); err != nil {
		t.Fatal(err)
	}
	if mw.GroupVersionKind() != MiddlewareGVK || mw.GetName() != MiddlewareName || mw.GetNamespace() != "t3code-env-alice" {
		t.Errorf("identity = %s %s/%s", mw.GroupVersionKind(), mw.GetNamespace(), mw.GetName())
	}
	address, _, _ := unstructured.NestedString(mw.Object, "spec", "forwardAuth", "address")
	if address != validConfig().TraefikForwardAuthURL {
		t.Errorf("address = %q", address)
	}
	headers, _, _ := unstructured.NestedStringSlice(mw.Object, "spec", "forwardAuth", "authResponseHeaders")
	if len(headers) != 2 || headers[0] != "X-Auth-User" || headers[1] != "X-Auth-Groups" {
		t.Errorf("authResponseHeaders = %v, want the configured identity headers", headers)
	}
	trust, _, _ := unstructured.NestedBool(mw.Object, "spec", "forwardAuth", "trustForwardHeader")
	if !trust {
		t.Error("trustForwardHeader should be true")
	}
	if mw.GetLabels()[EnvironmentLabel] != "alice" {
		t.Errorf("labels = %v", mw.GetLabels())
	}
}

func TestMutateHTTPRoute(t *testing.T) {
	route := &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{"foo": "bar"}}}
	MutateHTTPRoute(route, testEnv(), validConfig())

	if route.Annotations["foo"] != "bar" {
		t.Error("foreign annotation removed")
	}
	if got := route.Annotations["example.com/health"]; got != "url: https://alice-t3.example.dev/_admin/healthz" {
		t.Errorf("route annotation = %q", got)
	}
	if len(route.Spec.Hostnames) != 1 || route.Spec.Hostnames[0] != "alice-t3.example.dev" {
		t.Errorf("hostnames = %v", route.Spec.Hostnames)
	}
	parents := route.Spec.ParentRefs
	if len(parents) != 1 || parents[0].Name != "gw" || parents[0].Namespace == nil || *parents[0].Namespace != "gw-system" {
		t.Errorf("parentRefs = %+v", parents)
	}
	if len(route.Spec.Rules) != 3 {
		t.Fatalf("rules = %d, want 3", len(route.Spec.Rules))
	}

	healthz := route.Spec.Rules[0]
	if len(healthz.Matches) != 1 || healthz.Matches[0].Path == nil ||
		*healthz.Matches[0].Path.Type != gatewayv1.PathMatchExact || *healthz.Matches[0].Path.Value != "/_admin/healthz" ||
		healthz.Matches[0].Method == nil || *healthz.Matches[0].Method != gatewayv1.HTTPMethodGet {
		t.Errorf("healthz matches = %+v", healthz.Matches)
	}
	if len(healthz.Filters) != 0 {
		t.Errorf("healthz rule must skip auth: filters=%+v", healthz.Filters)
	}
	if len(healthz.BackendRefs) != 1 || healthz.BackendRefs[0].Name != WorkloadName || *healthz.BackendRefs[0].Port != AdminPort {
		t.Errorf("healthz backendRefs = %+v", healthz.BackendRefs)
	}

	admin := route.Spec.Rules[1]
	if len(admin.Matches) != 1 || admin.Matches[0].Path == nil ||
		*admin.Matches[0].Path.Type != gatewayv1.PathMatchPathPrefix || *admin.Matches[0].Path.Value != AdminPathPrefix {
		t.Errorf("admin matches = %+v", admin.Matches)
	}
	if len(admin.Filters) != 1 || admin.Filters[0].Type != gatewayv1.HTTPRouteFilterExtensionRef {
		t.Fatalf("admin filters = %+v", admin.Filters)
	}
	ref := admin.Filters[0].ExtensionRef
	if ref.Group != "traefik.io" || ref.Kind != "Middleware" || ref.Name != MiddlewareName {
		t.Errorf("extensionRef = %+v", ref)
	}
	if len(admin.BackendRefs) != 1 || admin.BackendRefs[0].Name != WorkloadName || *admin.BackendRefs[0].Port != AdminPort {
		t.Errorf("admin backendRefs = %+v", admin.BackendRefs)
	}

	app := route.Spec.Rules[2]
	if len(app.Matches) != 1 || *app.Matches[0].Path.Type != gatewayv1.PathMatchPathPrefix || *app.Matches[0].Path.Value != "/" {
		t.Errorf("app rule must match everything: matches=%+v", app.Matches)
	}
	assertForwardedProtoHTTPS(t, app.Filters)
	if len(app.BackendRefs) != 1 || app.BackendRefs[0].Name != WorkloadName || *app.BackendRefs[0].Port != ServerPort {
		t.Errorf("app backendRefs = %+v", app.BackendRefs)
	}
}

func assertForwardedProtoHTTPS(t *testing.T, filters []gatewayv1.HTTPRouteFilter) {
	t.Helper()
	want := []gatewayv1.HTTPRouteFilter{{
		Type: gatewayv1.HTTPRouteFilterRequestHeaderModifier,
		RequestHeaderModifier: &gatewayv1.HTTPHeaderFilter{
			Set: []gatewayv1.HTTPHeader{{Name: "X-Forwarded-Proto", Value: "https"}},
		},
	}}
	if !reflect.DeepEqual(filters, want) {
		t.Errorf("app filters = %+v, want only X-Forwarded-Proto: https", filters)
	}
}

func TestMutateHTTPRouteWithoutTraefikHasNoAdminFilters(t *testing.T) {
	cfg := validConfig()
	cfg.TraefikForwardAuthURL = ""
	cfg.RouteAnnotations = nil
	route := &gatewayv1.HTTPRoute{}
	MutateHTTPRoute(route, testEnv(), cfg)
	for _, rule := range route.Spec.Rules[:2] {
		if len(rule.Filters) != 0 {
			t.Errorf("rule %+v has filters", rule)
		}
	}
	assertForwardedProtoHTTPS(t, route.Spec.Rules[2].Filters)
	if len(route.Annotations) != 0 {
		t.Errorf("annotations = %v, want none", route.Annotations)
	}
}

func TestMutateNetworkPolicyAdmitsCIDRs(t *testing.T) {
	cfg := validConfig()
	cfg.IngressCIDRs = []string{"10.0.0.0/16", "10.1.0.0/16"}
	np := &networkingv1.NetworkPolicy{}
	MutateNetworkPolicy(np, testEnv(), cfg)
	from := np.Spec.Ingress[0].From
	if len(from) != 2 || from[0].IPBlock == nil || from[0].IPBlock.CIDR != "10.0.0.0/16" || from[1].IPBlock.CIDR != "10.1.0.0/16" {
		t.Errorf("from = %+v, want only the CIDRs", from)
	}

	cfg.IngressNamespace = "gw-proxies"
	MutateNetworkPolicy(np, testEnv(), cfg)
	if from := np.Spec.Ingress[0].From; len(from) != 3 || from[0].NamespaceSelector == nil {
		t.Errorf("from = %+v, want the namespace and both CIDRs", from)
	}
}

func TestOwnerDefaultsToName(t *testing.T) {
	env := testEnv()
	if got := Owner(env); got != "alice" {
		t.Errorf("Owner = %q, want alice", got)
	}
	env.Spec.Owner = "alice.smith"
	if got := Owner(env); got != "alice.smith" {
		t.Errorf("Owner = %q, want alice.smith", got)
	}
}

func adminContainer(t *testing.T, d *appsv1.Deployment) corev1.Container {
	t.Helper()
	for _, c := range d.Spec.Template.Spec.Containers {
		if c.Name == AdminContainerName {
			return c
		}
	}
	t.Fatalf("no %s container in %+v", AdminContainerName, d.Spec.Template.Spec.Containers)
	return corev1.Container{}
}

func envValue(c corev1.Container, name string) string {
	for _, e := range c.Env {
		if e.Name == name {
			return e.Value
		}
	}
	return ""
}

func TestMutateDeploymentAdminSidecar(t *testing.T) {
	d := &appsv1.Deployment{}
	MutateDeployment(d, testEnv(), validConfig(), Image(testEnv(), validConfig()))

	if shared := d.Spec.Template.Spec.ShareProcessNamespace; shared == nil || !*shared {
		t.Error("admin must see the server PID to revoke sessions")
	}
	if got := d.Spec.Template.Spec.Containers[0].Name; got != WorkloadName {
		t.Errorf("first container = %q, want %q", got, WorkloadName)
	}
	c := adminContainer(t, d)
	if c.Image != "registry.example/env:latest" || c.ImagePullPolicy != corev1.PullAlways {
		t.Errorf("image = %q policy = %q", c.Image, c.ImagePullPolicy)
	}
	if len(c.Command) != 1 || c.Command[0] != AdminCommand {
		t.Errorf("command = %v", c.Command)
	}
	if len(c.Ports) != 1 || c.Ports[0].ContainerPort != AdminPort || c.Ports[0].Name != "admin" {
		t.Errorf("ports = %+v", c.Ports)
	}
	if len(c.VolumeMounts) != 1 || c.VolumeMounts[0].Name != HomeClaimName || c.VolumeMounts[0].MountPath != HomeDir {
		t.Errorf("volume mounts = %+v", c.VolumeMounts)
	}
	for name, want := range map[string]string{
		"HOME":                     HomeDir,
		"T3CODE_ADMIN_OWNER":       "alice",
		"T3CODE_ADMIN_USER_HEADER": "X-Auth-User",
		"T3CODE_ADMIN_BASE_URL":    "https://alice-t3.example.dev",
		"T3CODE_ADMIN_BASE_PATH":   AdminPathPrefix,
		"T3CODE_ADMIN_LISTEN":      ":3774",
		"T3CODE_ADMIN_T3_BASE_DIR": "/home/node/.t3",
	} {
		if got := envValue(c, name); got != want {
			t.Errorf("env %s = %q, want %q", name, got, want)
		}
	}
	probe := c.ReadinessProbe
	if probe == nil || probe.HTTPGet == nil || probe.HTTPGet.Path != "/_admin/healthz" || probe.HTTPGet.Port != intstr.FromString("admin") {
		t.Errorf("readiness probe = %+v", probe)
	}
	if len(c.Resources.Requests) != 0 || len(c.Resources.Limits) != 0 {
		t.Errorf("resources = %+v, want none", c.Resources)
	}
	if c.SecurityContext == nil || c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Errorf("container security context = %+v", c.SecurityContext)
	}
	if caps := c.SecurityContext.Capabilities; caps == nil || len(caps.Drop) != 1 || caps.Drop[0] != "ALL" {
		t.Errorf("capabilities = %+v, want drop [ALL]", caps)
	}
}

func TestMutateDeploymentAdminOwnerOverride(t *testing.T) {
	env := testEnv()
	env.Spec.Owner = "alice.smith"
	d := &appsv1.Deployment{}
	MutateDeployment(d, env, validConfig(), Image(env, validConfig()))
	if got := envValue(adminContainer(t, d), "T3CODE_ADMIN_OWNER"); got != "alice.smith" {
		t.Errorf("owner = %q, want alice.smith", got)
	}
}

func TestMutateDeploymentImageOverrideAppliesToAdmin(t *testing.T) {
	env := testEnv()
	env.Spec.Image = "registry.example/custom:dev"
	d := &appsv1.Deployment{}
	MutateDeployment(d, env, validConfig(), Image(env, validConfig()))
	if got := adminContainer(t, d).Image; got != "registry.example/custom:dev" {
		t.Errorf("admin image = %q", got)
	}
}

func TestGitSpec(t *testing.T) {
	ref := &t3codev1alpha1.GitSecretRef{Name: "my-secret", Key: "github-key"}
	for _, tc := range []struct {
		gh   t3codev1alpha1.GitHubSpec
		file string
	}{
		{t3codev1alpha1.GitHubSpec{Auth: "token", TokenSecretRef: ref}, "token"},
		{t3codev1alpha1.GitHubSpec{Auth: "ssh", SSHKeySecretRef: ref}, "identity"},
		{t3codev1alpha1.GitHubSpec{Auth: "gh"}, ""},
		{t3codev1alpha1.GitHubSpec{Auth: "generateSSH"}, ""},
		{t3codev1alpha1.GitHubSpec{Auth: "none"}, ""},
	} {
		env := testEnv()
		env.Spec.Git = t3codev1alpha1.GitSpec{Name: "Alice $(HOME)", Email: "alice@example.com", GitHub: tc.gh}
		pod := podSpec(env, validConfig(), "image")
		main, admin := pod.Containers[0], pod.Containers[1]
		values := map[string]string{}
		for _, v := range main.Env {
			values[v.Name] = v.Value
		}
		if values["T3CODE_GIT_NAME"] != "Alice $$(HOME)" || values["T3CODE_GIT_EMAIL"] != "alice@example.com" || values["T3CODE_GIT_AUTH"] != tc.gh.Auth {
			t.Errorf("unexpected git settings: %+v", values)
		}
		if tc.gh.Auth == "generateSSH" && values["T3CODE_GIT_KEY_COMMENT"] != "alice@alice-t3.example.dev" {
			t.Error("missing SSH key comment")
		}
		if len(admin.VolumeMounts) != 1 || admin.VolumeMounts[0].Name != HomeClaimName {
			t.Errorf("admin got credentials: %+v", admin.VolumeMounts)
		}
		if tc.file == "" {
			if len(pod.Volumes) != 1 || len(main.VolumeMounts) != 1 {
				t.Errorf("extra volume for %q", tc.gh.Auth)
			}
			continue
		}
		secret := pod.Volumes[1].Secret
		mount := main.VolumeMounts[1]
		if !mount.ReadOnly || mount.Name != pod.Volumes[1].Name || secret.SecretName != ref.Name || *secret.DefaultMode != 0o440 || len(secret.Items) != 1 || secret.Items[0].Key != ref.Key || secret.Items[0].Path != tc.file {
			t.Errorf("%s: mount %+v, source %+v", tc.gh.Auth, mount, secret)
		}
		if tc.file == "identity" && (mount.SubPath != "identity" || mount.MountPath != "/run/t3code-git/identity") {
			t.Errorf("SSH mount: %+v", mount)
		}
		if tc.file == "token" && (mount.SubPath != "" || mount.MountPath != "/run/t3code-git") {
			t.Errorf("token mount: %+v", mount)
		}
	}
}

func TestOIDCSeparatesAdminBackends(t *testing.T) {
	cfg := validConfig()
	cfg.TraefikForwardAuthURL = ""
	env := testEnv()
	var old, newRoute gatewayv1.HTTPRoute
	MutateHTTPRoute(&old, env, cfg)
	cfg.OIDCURL = "https://t3.example.dev"
	MutateHTTPRoute(&newRoute, env, cfg)
	if !reflect.DeepEqual(old.Spec.Rules[2], newRoute.Spec.Rules[2]) {
		t.Fatal("changed application routing")
	}
	var svc corev1.Service
	MutateService(&svc, env, cfg)
	port := svc.Spec.Ports[1]
	if port.Port == AdminPort || port.TargetPort != intstr.FromInt32(port.Port) {
		t.Fatalf("OIDC service can target header-mode pods: %+v", port)
	}
	for _, rule := range newRoute.Spec.Rules[:2] {
		if *rule.BackendRefs[0].Port != port.Port || len(rule.Filters) != 0 {
			t.Fatalf("unexpected OIDC route: %+v", rule)
		}
	}
	pod := podSpec(env, cfg, "image")
	admin := pod.Containers[1]
	if admin.Ports[0].ContainerPort != port.Port {
		t.Fatal("admin listener mismatch")
	}
	var found bool
	for _, e := range admin.Env {
		switch e.Name {
		case "T3CODE_ADMIN_OIDC_URL":
			found = e.Value == cfg.OIDCURL
		case "T3CODE_ADMIN_USER_HEADER", "OIDC_CLIENT_SECRET", "SESSION_KEY":
			t.Errorf("unexpected %s", e.Name)
		}
	}
	if !found {
		t.Error("operator URL missing")
	}
}
