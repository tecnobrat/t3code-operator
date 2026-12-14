package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
	"github.com/tecnobrat/t3code-operator/internal/environment"
	"github.com/tecnobrat/t3code-operator/internal/webadmin"
)

func createEnvironment(t *testing.T, name string, mutate ...func(*t3codev1alpha1.T3Environment)) *t3codev1alpha1.T3Environment {
	t.Helper()
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: name}}
	for _, m := range mutate {
		m(env)
	}
	if err := k8sClient.Create(context.Background(), env); err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return env
}

func key(namespace, name string) types.NamespacedName {
	return types.NamespacedName{Namespace: namespace, Name: name}
}

func waitForDeployment(t *testing.T, namespace string) *appsv1.Deployment {
	t.Helper()
	d := &appsv1.Deployment{}
	eventually(t, func() error { return k8sClient.Get(context.Background(), key(namespace, environment.WorkloadName), d) })
	return d
}

func readyCondition(t *testing.T, name string) *metav1.Condition {
	t.Helper()
	env := &t3codev1alpha1.T3Environment{}
	if err := k8sClient.Get(context.Background(), key("", name), env); err != nil {
		t.Fatalf("get %s: %v", name, err)
	}
	return meta.FindStatusCondition(env.Status.Conditions, "Ready")
}

func expectReady(t *testing.T, name string, status metav1.ConditionStatus, reason string) {
	t.Helper()
	eventually(t, func() error {
		c := readyCondition(t, name)
		if c == nil || c.Status != status || c.Reason != reason {
			return fmt.Errorf("Ready = %+v, want %s/%s", c, status, reason)
		}
		return nil
	})
}

func controllerUID(obj metav1.Object) types.UID {
	if ref := metav1.GetControllerOf(obj); ref != nil {
		return ref.UID
	}
	return ""
}

func TestRejectsInvalidNames(t *testing.T) {
	for _, name := range []string{"has.dot", strings.Repeat("a", 53)} {
		env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: name}}
		err := k8sClient.Create(context.Background(), env)
		if !apierrors.IsInvalid(err) {
			t.Errorf("create %q: err = %v, want Invalid", name, err)
		}
	}
}

func TestRejectsNonPositiveStorageSize(t *testing.T) {
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "size-negative"}}
	env.Spec.Storage.Size = resource.MustParse("-1Gi")
	err := k8sClient.Create(context.Background(), env)
	if !apierrors.IsInvalid(err) || !strings.Contains(err.Error(), "size must be greater than zero") {
		t.Errorf("create with a negative size: err = %v, want Invalid", err)
	}
	createEnvironment(t, "size-ok", func(e *t3codev1alpha1.T3Environment) {
		e.Spec.Storage.Size = resource.MustParse("1Gi")
	})
}

func TestOmittedSpecGetsNestedDefaults(t *testing.T) {
	ctx := context.Background()
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(t3codev1alpha1.GroupVersion.WithKind("T3Environment"))
	obj.SetName("no-spec")
	if err := k8sClient.Create(ctx, obj); err != nil {
		t.Fatal(err)
	}
	env := &t3codev1alpha1.T3Environment{}
	if err := k8sClient.Get(ctx, key("", "no-spec"), env); err != nil {
		t.Fatal(err)
	}
	if got := env.Spec.Storage.Size.String(); got != "50Gi" || env.Spec.Channel != t3codev1alpha1.ChannelLatest {
		t.Errorf("spec = %+v, want CRD defaults", env.Spec)
	}
}

func TestRejectsSpecsDerivedObjectsWouldRefuse(t *testing.T) {
	q := resource.MustParse
	for _, tc := range []struct {
		name   string
		mutate func(*t3codev1alpha1.T3Environment)
		want   string
	}{
		{"negative cpu request", func(e *t3codev1alpha1.T3Environment) {
			e.Spec.Resources.Requests = corev1.ResourceList{corev1.ResourceCPU: q("-1")}
		}, "cpu request must not be negative"},
		{"negative memory limit", func(e *t3codev1alpha1.T3Environment) {
			e.Spec.Resources.Limits = corev1.ResourceList{corev1.ResourceMemory: q("-1Gi")}
		}, "memory limit must not be negative"},
		{"cpu request over limit", func(e *t3codev1alpha1.T3Environment) {
			e.Spec.Resources.Requests = corev1.ResourceList{corev1.ResourceCPU: q("2")}
			e.Spec.Resources.Limits = corev1.ResourceList{corev1.ResourceCPU: q("500m")}
		}, "cpu request must not exceed the cpu limit"},
		{"memory request over limit", func(e *t3codev1alpha1.T3Environment) {
			e.Spec.Resources.Requests = corev1.ResourceList{corev1.ResourceMemory: q("8Gi")}
			e.Spec.Resources.Limits = corev1.ResourceList{corev1.ResourceMemory: q("4Gi")}
		}, "memory request must not exceed the memory limit"},
		{"unknown channel", func(e *t3codev1alpha1.T3Environment) {
			e.Spec.Channel = "beta"
		}, "spec.channel"},
		{"invalid storage class", func(e *t3codev1alpha1.T3Environment) {
			e.Spec.Storage.StorageClassName = ptr.To("Bad Class")
		}, "spec.storage.storageClassName"},
		{"version that is not an image tag", func(e *t3codev1alpha1.T3Environment) {
			e.Spec.Version = "0.1.13/../latest"
		}, "spec.version"},
		{"both image and version", func(e *t3codev1alpha1.T3Environment) {
			e.Spec.Image = "registry.test/custom:1"
			e.Spec.Version = "0.1.13"
		}, "set image or version, not both"},
	} {
		env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "bad-spec"}}
		tc.mutate(env)
		err := k8sClient.Create(context.Background(), env)
		if !apierrors.IsInvalid(err) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want Invalid with %q", tc.name, err, tc.want)
		}
	}
}

func TestEmptyStorageClassSelectsClusterDefault(t *testing.T) {
	createEnvironment(t, "default-class", func(e *t3codev1alpha1.T3Environment) {
		e.Spec.Storage.StorageClassName = ptr.To("")
	})
	pvc := &corev1.PersistentVolumeClaim{}
	eventually(t, func() error {
		return k8sClient.Get(context.Background(), key(environment.NamespacePrefix+"default-class", environment.HomeClaimName), pvc)
	})
	if pvc.Spec.StorageClassName != nil {
		t.Errorf("storage class = %q, want unset", *pvc.Spec.StorageClassName)
	}
}

func TestKeepsResourcesBeyondCPUAndMemory(t *testing.T) {
	createEnvironment(t, "extended-resources", func(e *t3codev1alpha1.T3Environment) {
		e.Spec.Resources.Requests = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500.0m"), "nvidia.com/gpu": resource.MustParse("1")}
		e.Spec.Resources.Limits = corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("1")}
		e.Spec.Storage.StorageClassName = ptr.To("longhorn.fast")
	})
	d := waitForDeployment(t, environment.NamespacePrefix+"extended-resources")
	if gpu := d.Spec.Template.Spec.Containers[0].Resources.Limits["nvidia.com/gpu"]; gpu.String() != "1" {
		t.Errorf("gpu limit = %s, want 1", gpu.String())
	}
}

func TestChannelDefaultsToLatestAndSwitchRollsImage(t *testing.T) {
	env := createEnvironment(t, "channel-switch")
	if env.Spec.Channel != t3codev1alpha1.ChannelLatest {
		t.Fatalf("channel = %q, want defaulted to latest", env.Spec.Channel)
	}
	ns := environment.NamespacePrefix + "channel-switch"
	if got := waitForDeployment(t, ns).Spec.Template.Spec.Containers[0].Image; got != testCfg.DefaultImage {
		t.Errorf("image = %q, want %q", got, testCfg.DefaultImage)
	}

	patch := client.MergeFrom(env.DeepCopy())
	env.Spec.Channel = t3codev1alpha1.ChannelNightly
	if err := k8sClient.Patch(context.Background(), env, patch); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() error {
		d := &appsv1.Deployment{}
		if err := k8sClient.Get(context.Background(), key(ns, environment.WorkloadName), d); err != nil {
			return err
		}
		if got := d.Spec.Template.Spec.Containers[0].Image; got != testCfg.NightlyImage {
			return fmt.Errorf("image = %q, want %q", got, testCfg.NightlyImage)
		}
		return nil
	})
}

func TestVersionPinsTheChannelImage(t *testing.T) {
	createEnvironment(t, "pinned", func(e *t3codev1alpha1.T3Environment) {
		e.Spec.Channel = t3codev1alpha1.ChannelNightly
		e.Spec.Version = "0.1.14-nightly.20261201.5564"
	})
	want := "registry.test/environment-nightly:0.1.14-nightly.20261201.5564"
	if got := waitForDeployment(t, environment.NamespacePrefix+"pinned").Spec.Template.Spec.Containers[0].Image; got != want {
		t.Errorf("image = %q, want %q", got, want)
	}
}

func TestStorageIsImmutable(t *testing.T) {
	env := createEnvironment(t, "frank", func(e *t3codev1alpha1.T3Environment) {
		e.Spec.Storage.Size = resource.MustParse("10Gi")
	})
	// A merge patch carries no resourceVersion, so concurrent status writes cannot turn this into a Conflict.
	patch := client.MergeFrom(env.DeepCopy())
	env.Spec.Storage.Size = resource.MustParse("20Gi")
	if err := k8sClient.Patch(context.Background(), env, patch); !apierrors.IsInvalid(err) {
		t.Fatalf("update storage: err = %v, want Invalid", err)
	}
}

func TestReconcileCreatesEnvironment(t *testing.T) {
	ctx := context.Background()
	env := createEnvironment(t, "alice")
	ns := "t3code-env-alice"

	route := &gatewayv1.HTTPRoute{}
	eventually(t, func() error { return k8sClient.Get(ctx, key(ns, environment.WorkloadName), route) })
	if route.Spec.Hostnames[0] != "alice-t3.test" {
		t.Errorf("hostname = %q", route.Spec.Hostnames[0])
	}
	if len(route.Spec.Rules) != 3 {
		t.Errorf("route rules = %d, want healthz, admin, and app rules", len(route.Spec.Rules))
	}
	if got := route.Annotations["example.com/health"]; got != "url: https://alice-t3.test/_admin/healthz" {
		t.Errorf("route annotation = %q", got)
	}
	if controllerUID(route) != env.UID {
		t.Error("HTTPRoute is not controlled by the environment")
	}

	namespace := &corev1.Namespace{}
	if err := k8sClient.Get(ctx, key("", ns), namespace); err != nil {
		t.Fatal(err)
	}
	if namespace.Labels[environment.ManagedByLabel] != environment.ManagedByValue || len(namespace.OwnerReferences) != 0 {
		t.Errorf("namespace labels=%v ownerRefs=%v", namespace.Labels, namespace.OwnerReferences)
	}

	claim := &corev1.PersistentVolumeClaim{}
	if err := k8sClient.Get(ctx, key(ns, environment.HomeClaimName), claim); err != nil {
		t.Fatal(err)
	}
	if got := claim.Spec.Resources.Requests[corev1.ResourceStorage]; got.String() != "50Gi" {
		t.Errorf("claim size = %s, want CRD default 50Gi", got.String())
	}
	if len(claim.OwnerReferences) != 0 {
		t.Errorf("claim must not be owned: %v", claim.OwnerReferences)
	}

	deployment := waitForDeployment(t, ns)
	if *deployment.Spec.Replicas != 1 || controllerUID(deployment) != env.UID {
		t.Errorf("deployment replicas=%d controller=%s", *deployment.Spec.Replicas, controllerUID(deployment))
	}

	for _, obj := range []client.Object{&corev1.Service{}, &corev1.ServiceAccount{}} {
		if err := k8sClient.Get(ctx, key(ns, environment.WorkloadName), obj); err != nil {
			t.Fatalf("get %T: %v", obj, err)
		}
		if controllerUID(obj) != env.UID {
			t.Errorf("%T is not controlled by the environment", obj)
		}
	}
	policy := &networkingv1.NetworkPolicy{}
	if err := k8sClient.Get(ctx, key(ns, environment.WorkloadName), policy); err != nil {
		t.Fatal(err)
	}
	if controllerUID(policy) != env.UID || len(policy.Spec.Ingress) != 1 {
		t.Errorf("NetworkPolicy ingress=%+v controlled=%v", policy.Spec.Ingress, controllerUID(policy) == env.UID)
	}

	middleware := environment.NewMiddleware(ns)
	if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(middleware), middleware); err != nil {
		t.Fatal(err)
	}
	if controllerUID(middleware) != env.UID {
		t.Error("Middleware is not controlled by the environment")
	}

	expectReady(t, "alice", metav1.ConditionFalse, "Progressing")
	eventually(t, func() error {
		got := &t3codev1alpha1.T3Environment{}
		if err := k8sClient.Get(ctx, key("", "alice"), got); err != nil {
			return err
		}
		if got.Status.URL != "https://alice-t3.test" || got.Status.ObservedGeneration != got.Generation {
			return fmt.Errorf("status = %+v", got.Status)
		}
		return nil
	})
}

func TestReconcileReportsReadyWhenDeploymentAvailable(t *testing.T) {
	createEnvironment(t, "bob")
	deployment := waitForDeployment(t, "t3code-env-bob")

	deployment.Status.ObservedGeneration = deployment.Generation
	deployment.Status.Replicas = 1
	deployment.Status.ReadyReplicas = 1
	deployment.Status.AvailableReplicas = 1
	if err := k8sClient.Status().Update(context.Background(), deployment); err != nil {
		t.Fatal(err)
	}
	expectReady(t, "bob", metav1.ConditionTrue, "Available")
}

func TestReconcileStaysProgressingUntilRolloutObserved(t *testing.T) {
	createEnvironment(t, "hana")
	deployment := waitForDeployment(t, "t3code-env-hana")
	expectReady(t, "hana", metav1.ConditionFalse, "Progressing")

	staleGeneration := deployment.Generation - 1
	if staleGeneration < 0 {
		staleGeneration = 0
	}
	deployment.Status.ObservedGeneration = staleGeneration
	deployment.Status.Replicas = 1
	deployment.Status.ReadyReplicas = 1
	deployment.Status.AvailableReplicas = 1
	if err := k8sClient.Status().Update(context.Background(), deployment); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c := readyCondition(t, "hana"); c == nil || c.Status != metav1.ConditionFalse || c.Reason != "Progressing" {
			t.Fatalf("Ready = %+v, want False/Progressing while the rollout is unobserved", c)
		}
		time.Sleep(100 * time.Millisecond)
	}

	deployment.Status.ObservedGeneration = deployment.Generation
	if err := k8sClient.Status().Update(context.Background(), deployment); err != nil {
		t.Fatal(err)
	}
	expectReady(t, "hana", metav1.ConditionTrue, "Available")
}

func adminOwner(d *appsv1.Deployment) string {
	for _, c := range d.Spec.Template.Spec.Containers {
		if c.Name != environment.AdminContainerName {
			continue
		}
		for _, e := range c.Env {
			if e.Name == "T3CODE_ADMIN_OWNER" {
				return e.Value
			}
		}
	}
	return ""
}

func TestReconcilePropagatesOwner(t *testing.T) {
	ctx := context.Background()
	env := createEnvironment(t, "ivan")
	if got := adminOwner(waitForDeployment(t, "t3code-env-ivan")); got != "ivan" {
		t.Errorf("owner = %q, want the environment name", got)
	}

	patch := client.MergeFrom(env.DeepCopy())
	env.Spec.Owner = "ivan.petrov"
	if err := k8sClient.Patch(ctx, env, patch); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() error {
		d := &appsv1.Deployment{}
		if err := k8sClient.Get(ctx, key("t3code-env-ivan", environment.WorkloadName), d); err != nil {
			return err
		}
		if got := adminOwner(d); got != "ivan.petrov" {
			return fmt.Errorf("owner = %q", got)
		}
		return nil
	})
}

func TestReconcileSuspendScalesToZero(t *testing.T) {
	ctx := context.Background()
	env := createEnvironment(t, "dana")
	waitForDeployment(t, "t3code-env-dana")

	patch := client.MergeFrom(env.DeepCopy())
	env.Spec.Suspend = true
	if err := k8sClient.Patch(ctx, env, patch); err != nil {
		t.Fatal(err)
	}

	eventually(t, func() error {
		d := &appsv1.Deployment{}
		if err := k8sClient.Get(ctx, key("t3code-env-dana", environment.WorkloadName), d); err != nil {
			return err
		}
		if *d.Spec.Replicas != 0 {
			return fmt.Errorf("replicas = %d", *d.Spec.Replicas)
		}
		return nil
	})
	expectReady(t, "dana", metav1.ConditionFalse, "Suspended")
}

func TestReconcileRecreateAdoptsRetainedData(t *testing.T) {
	ctx := context.Background()
	ns := "t3code-env-carol"
	first := createEnvironment(t, "carol")

	claim := &corev1.PersistentVolumeClaim{}
	eventually(t, func() error { return k8sClient.Get(ctx, key(ns, environment.HomeClaimName), claim) })
	waitForDeployment(t, ns)

	if err := k8sClient.Delete(ctx, first); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() error {
		err := k8sClient.Get(ctx, key("", "carol"), &t3codev1alpha1.T3Environment{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		return errors.New("environment still present")
	})

	second := createEnvironment(t, "carol")
	eventually(t, func() error {
		d := &appsv1.Deployment{}
		if err := k8sClient.Get(ctx, key(ns, environment.WorkloadName), d); err != nil {
			return err
		}
		if controllerUID(d) != second.UID {
			return fmt.Errorf("deployment controller = %s, want %s", controllerUID(d), second.UID)
		}
		cm := &corev1.ConfigMap{}
		if err := k8sClient.Get(ctx, key(ns, environment.PolicyName), cm); err != nil {
			return err
		}
		if controllerUID(cm) != second.UID {
			return fmt.Errorf("policy controller = %s, want %s", controllerUID(cm), second.UID)
		}
		return nil
	})

	claims := &corev1.PersistentVolumeClaimList{}
	if err := k8sClient.List(ctx, claims, client.InNamespace(ns)); err != nil {
		t.Fatal(err)
	}
	if len(claims.Items) != 1 || claims.Items[0].UID != claim.UID {
		t.Fatalf("claims = %d (uid %v), want the original claim %s", len(claims.Items), claims.Items, claim.UID)
	}
}

func TestReconcileReportsErrorWhenNamespaceTerminating(t *testing.T) {
	ctx := context.Background()
	ns := "t3code-env-erin"
	createEnvironment(t, "erin")
	waitForDeployment(t, ns)

	// envtest runs no namespace controller, so a deleted namespace stays Terminating and rejects creates.
	if err := k8sClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
		t.Fatal(err)
	}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: environment.WorkloadName}}
	if err := k8sClient.Delete(ctx, service); err != nil {
		t.Fatal(err)
	}

	expectReady(t, "erin", metav1.ConditionFalse, "ReconcileError")
}

func TestReconcileStopsWhileEnvironmentIsDeleting(t *testing.T) {
	ctx := context.Background()
	ns := "t3code-env-gina"
	env := createEnvironment(t, "gina")
	waitForDeployment(t, ns)

	// envtest runs no garbage collector, so foreground deletion leaves the environment terminating.
	if err := k8sClient.Delete(ctx, env, client.PropagationPolicy(metav1.DeletePropagationForeground)); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() error {
		got := &t3codev1alpha1.T3Environment{}
		if err := k8sClient.Get(ctx, key("", "gina"), got); err != nil {
			return err
		}
		if got.DeletionTimestamp.IsZero() {
			return errors.New("environment is not terminating yet")
		}
		return nil
	})

	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: environment.WorkloadName}}
	if err := k8sClient.Delete(ctx, service); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		err := k8sClient.Get(ctx, client.ObjectKeyFromObject(service), &corev1.Service{})
		if !apierrors.IsNotFound(err) {
			t.Fatalf("service recreated while environment is deleting: err = %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestWebAdminCreatesReconciledEnvironment(t *testing.T) {
	h := (&webadmin.Server{Client: k8sClient, AdminGroup: "admins", UserHeader: "X-Auth-User", GroupsHeader: "X-Auth-Groups", GroupsSeparator: ",", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}).Handler()
	post := func(form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/new", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Auth-Groups", "admins")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := post(url.Values{"name": {"Not.Valid"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("invalid name: status = %d, want 422", rec.Code)
	}
	rec := post(url.Values{"name": {"web-bad-resources"}, "memoryRequest": {"8Gi"}, "memoryLimit": {"4Gi"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "memory request must not exceed the memory limit") {
		t.Errorf("request over limit: status = %d, want 422 with the CRD message", rec.Code)
	}
	if rec := post(url.Values{"name": {"web-created"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("create: status = %d body = %s", rec.Code, rec.Body)
	}
	waitForDeployment(t, environment.NamespacePrefix+"web-created")
}

func TestReconcileUnchangedEnvironmentSendsNoUpdates(t *testing.T) {
	ctx := context.Background()
	createEnvironment(t, "steady", func(e *t3codev1alpha1.T3Environment) {
		e.Spec.MCPServers = map[string]t3codev1alpha1.MCPServer{"steady": {URL: "https://mcp.test"}}
		e.Spec.Git.GitHub = t3codev1alpha1.GitHubSpec{Auth: "token", TokenSecretRef: &t3codev1alpha1.GitSecretRef{Name: "github", Key: "token"}}
	})
	pod := waitForDeployment(t, "t3code-env-steady").Spec.Template.Spec
	if len(pod.Volumes) != 3 || pod.Volumes[1].Secret == nil || pod.Volumes[2].ConfigMap == nil {
		t.Fatalf("expected home, Git credentials and MCP policy volumes, got %+v", pod.Volumes)
	}
	expectReady(t, "steady", metav1.ConditionFalse, "Progressing")

	var updated []string
	c, err := client.NewWithWatch(restConfig, client.Options{Scheme: k8sClient.Scheme()})
	if err != nil {
		t.Fatal(err)
	}
	counting := interceptor.NewClient(c, interceptor.Funcs{
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			updated = append(updated, fmt.Sprintf("%T", obj))
			return c.Update(ctx, obj, opts...)
		},
	})
	r := &T3EnvironmentReconciler{Client: counting, Scheme: counting.Scheme(), Config: testCfg}
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key("", "steady")}); err != nil {
		t.Fatal(err)
	}
	if len(updated) != 0 {
		t.Errorf("reconciling an unchanged environment updated %v", updated)
	}
}

func TestGitHubValidation(t *testing.T) {
	ref := &t3codev1alpha1.GitSecretRef{Name: "github-login", Key: "key"}
	for _, gh := range []t3codev1alpha1.GitHubSpec{
		{Auth: "unknown"},
		{Auth: "ssh"},
		{Auth: "token"},
		{Auth: "gh", TokenSecretRef: ref},
		{Auth: "generateSSH", SSHKeySecretRef: ref},
		{Auth: "none", TokenSecretRef: ref},
		{SSHKeySecretRef: ref},
		{Auth: "token", TokenSecretRef: ref, SSHKeySecretRef: ref},
		{Auth: "token", TokenSecretRef: &t3codev1alpha1.GitSecretRef{Name: "other/name", Key: "token"}},
		{Auth: "ssh", SSHKeySecretRef: &t3codev1alpha1.GitSecretRef{Name: "github", Key: "..data"}},
	} {
		env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "invalid-git"}}
		env.Spec.Git.GitHub = gh
		if err := k8sClient.Create(t.Context(), env, client.DryRunAll); !apierrors.IsInvalid(err) {
			t.Errorf("%+v: expected Invalid, got %v", gh, err)
		}
	}
	for _, gh := range []t3codev1alpha1.GitHubSpec{
		{Auth: "token", TokenSecretRef: ref}, {Auth: "ssh", SSHKeySecretRef: ref}, {Auth: "generateSSH"}, {Auth: "gh"}, {Auth: "none"}, {},
	} {
		env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "valid-git"}}
		env.Spec.Git = t3codev1alpha1.GitSpec{Name: "Alice", GitHub: gh}
		if err := k8sClient.Create(t.Context(), env, client.DryRunAll); err != nil {
			t.Errorf("%+v: %v", gh, err)
		}
	}
}

func TestGitChangesRollDeployment(t *testing.T) {
	env := createEnvironment(t, "git-credentials", func(e *t3codev1alpha1.T3Environment) {
		e.Spec.Git.GitHub = t3codev1alpha1.GitHubSpec{Auth: "ssh", SSHKeySecretRef: &t3codev1alpha1.GitSecretRef{Name: "github", Key: "private"}}
	})
	ns := environment.NamespaceName(env)
	if got := waitForDeployment(t, ns).Spec.Template.Spec.Volumes; len(got) != 3 || got[1].Secret == nil {
		t.Fatalf("missing Secret: %+v", got)
	}
	patch := client.MergeFrom(env.DeepCopy())
	env.Spec.Git.GitHub = t3codev1alpha1.GitHubSpec{Auth: "gh"}
	if err := k8sClient.Patch(t.Context(), env, patch); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() error {
		d := &appsv1.Deployment{}
		if err := k8sClient.Get(t.Context(), key(ns, environment.WorkloadName), d); err != nil {
			return err
		}
		if volumes := d.Spec.Template.Spec.Volumes; len(volumes) != 2 || volumes[1].ConfigMap == nil {
			return errors.New("old credential volume still mounted")
		}
		return nil
	})
}
