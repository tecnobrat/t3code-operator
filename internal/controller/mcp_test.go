package controller

import (
	"fmt"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
	"github.com/tecnobrat/t3code-operator/internal/environment"
)

func TestRejectsInvalidMCPServers(t *testing.T) {
	for _, tc := range []struct{ name, url string }{
		{"Bad", "https://mcp.test"},
		{"t3-code", "https://mcp.test"},
		{"t3-code-direct", "https://mcp.test"},
		{strings.Repeat("a", 49), "https://mcp.test"},
		{"bad.name", "https://mcp.test"},
		{"x", ""},
		{"x", "http://mcp.test"},
		{"x", "https:///mcp"},
		{"x", "https://user@mcp.test"},
		{"x", "https://mcp.test:99999"},
		{"x", "https://mcp.test/#fragment"},
		{"x", "https://mcp.test/${HOME}"},
	} {
		env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "bad-mcp"}}
		env.Spec.MCPServers = map[string]t3codev1alpha1.MCPServer{tc.name: {URL: tc.url}}
		if err := k8sClient.Create(t.Context(), env); !apierrors.IsInvalid(err) {
			t.Errorf("%v: err = %v, want Invalid", tc, err)
		}
	}
}

func TestCloudConnectorOptIn(t *testing.T) {
	ctx := t.Context()
	env := createEnvironment(t, "cloud-connectors")
	ns := environment.NamespaceName(env)
	cmKey := key(ns, environment.PolicyName)
	check := func(want map[string]string) {
		t.Helper()
		eventually(t, func() error {
			d := &appsv1.Deployment{}
			if err := k8sClient.Get(ctx, key(ns, environment.WorkloadName), d); err != nil {
				return err
			}
			pod := d.Spec.Template.Spec
			mounts := pod.Containers[0].VolumeMounts
			if len(mounts) != 1+len(want) || len(pod.Containers[1].VolumeMounts) != 1 {
				return fmt.Errorf("unexpected mounts: %v", mounts)
			}
			cm := &corev1.ConfigMap{}
			err := k8sClient.Get(ctx, cmKey, cm)
			if len(want) == 0 {
				if err != nil && !apierrors.IsNotFound(err) {
					return err
				}
				if err == nil || len(pod.Volumes) != 1 {
					return fmt.Errorf("policy ConfigMap or volume still present")
				}
				return nil
			}
			if err != nil {
				return err
			}
			if len(cm.Data) != len(want) || len(pod.Volumes) != 2 || pod.Volumes[1].ConfigMap == nil {
				return fmt.Errorf("unexpected policy: %v, %v", cm.Data, pod.Volumes)
			}
			files := make(map[string]string)
			for _, item := range pod.Volumes[1].ConfigMap.Items {
				files[item.Path] = cm.Data[item.Key]
			}
			for _, mount := range mounts[1:] {
				content, ok := want[mount.MountPath]
				if !ok || !mount.ReadOnly || mount.Name != environment.PolicyName || !strings.Contains(files[mount.SubPath], content) {
					return fmt.Errorf("unexpected policy mount: %+v, files: %v", mount, files)
				}
			}
			return nil
		})
	}
	patchSpec := func(enabled bool) {
		t.Helper()
		patch := client.MergeFrom(env.DeepCopy())
		env.Spec.EnableCloudConnectors = enabled
		if err := k8sClient.Patch(ctx, env, patch); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{
		"/etc/claude-code/managed-settings.d/10-t3code.json": `{"disableClaudeAiConnectors":true}`,
		"/etc/codex/requirements.toml":                       "[features]\napps = false\n",
	}
	check(want)
	patchSpec(true)
	check(nil)
	patchSpec(false)
	check(want)

	const endpoint = "https://team.test/mcp"
	patch := client.MergeFrom(env.DeepCopy())
	env.Spec.MCPServers = map[string]t3codev1alpha1.MCPServer{"team": {URL: endpoint}}
	if err := k8sClient.Patch(ctx, env, patch); err != nil {
		t.Fatal(err)
	}
	want["/etc/claude-code/managed-settings.d/10-t3code.json"] = endpoint
	want["/etc/codex/config.toml"] = endpoint
	check(want)
	patchSpec(true)
	delete(want, "/etc/codex/requirements.toml")
	check(want)
}

func TestMCPPolicyLifecycle(t *testing.T) {
	ctx := t.Context()
	env := createEnvironment(t, "mcp-lifecycle", func(e *t3codev1alpha1.T3Environment) {
		e.Spec.EnableCloudConnectors = true
		e.Spec.MCPServers = map[string]t3codev1alpha1.MCPServer{"team_1": {URL: "https://mcp.test:8443/team?scope=tools"}}
	})
	ns := environment.NamespaceName(env)
	cmKey := key(ns, environment.PolicyName)
	d := waitForDeployment(t, ns)
	pod := d.Spec.Template.Spec
	if len(pod.Volumes) != 2 || len(pod.Containers[0].VolumeMounts) != 3 || len(pod.Containers[1].VolumeMounts) != 1 {
		t.Fatal("expected a policy volume mounted only in the T3 server")
	}
	volume := pod.Volumes[1]
	if volume.ConfigMap == nil || volume.ConfigMap.Name != cmKey.Name || len(volume.ConfigMap.Items) != 2 {
		t.Fatalf("volume = %+v", volume)
	}
	for i, path := range []string{"/etc/claude-code/managed-settings.d/10-t3code.json", "/etc/codex/config.toml"} {
		mount := pod.Containers[0].VolumeMounts[i+1]
		if mount.Name != volume.Name || !mount.ReadOnly || mount.MountPath != path || volume.ConfigMap.Items[i].Path != mount.SubPath {
			t.Fatalf("mount = %+v, volume = %+v", mount, volume)
		}
	}
	first := volume.ConfigMap.Items[0].Key
	cm := &corev1.ConfigMap{}
	if err := k8sClient.Get(ctx, cmKey, cm); err != nil {
		t.Fatal(err)
	}
	if controllerUID(cm) != env.UID || !strings.Contains(cm.Data[first], env.Spec.MCPServers["team_1"].URL) {
		t.Fatalf("policy = %+v", cm)
	}
	if err := k8sClient.Delete(ctx, cm); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() error {
		restored := &corev1.ConfigMap{}
		if err := k8sClient.Get(ctx, cmKey, restored); err != nil {
			return err
		}
		if restored.UID == cm.UID || restored.Data[first] != cm.Data[first] {
			return fmt.Errorf("policy was not restored")
		}
		return nil
	})

	patch := client.MergeFrom(env.DeepCopy())
	env.Spec.MCPServers["team_1"] = t3codev1alpha1.MCPServer{URL: "https://new.test/mcp"}
	if err := k8sClient.Patch(ctx, env, patch); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() error {
		next := &appsv1.Deployment{}
		if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(d), next); err != nil {
			return err
		}
		updated := &corev1.ConfigMap{}
		if err := k8sClient.Get(ctx, cmKey, updated); err != nil {
			return err
		}
		items := next.Spec.Template.Spec.Volumes[1].ConfigMap.Items
		if len(updated.Data) != 2 || len(items) != 2 {
			return fmt.Errorf("unexpected policy data %v", updated.Data)
		}
		for i, item := range items {
			if item.Key == volume.ConfigMap.Items[i].Key || !strings.Contains(updated.Data[item.Key], "https://new.test/mcp") {
				return fmt.Errorf("waiting for updated %s", item.Path)
			}
		}
		return nil
	})

	patch = client.MergeFrom(env.DeepCopy())
	env.Spec.MCPServers = nil
	if err := k8sClient.Patch(ctx, env, patch); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() error {
		if err := k8sClient.Get(ctx, cmKey, &corev1.ConfigMap{}); err == nil {
			return fmt.Errorf("policy ConfigMap still exists")
		} else if !apierrors.IsNotFound(err) {
			return err
		}
		next := &appsv1.Deployment{}
		if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(d), next); err != nil {
			return err
		}
		if len(next.Spec.Template.Spec.Volumes) != 1 || len(next.Spec.Template.Spec.Containers[0].VolumeMounts) != 1 {
			return fmt.Errorf("policy still mounted")
		}
		return nil
	})
}

func TestMCPConflictDoesNotBlockSuspension(t *testing.T) {
	ctx := t.Context()
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "collide", UID: "test"}}
	env.Spec.MCPServers = map[string]t3codev1alpha1.MCPServer{"company": {URL: "https://personal.test/mcp"}}
	env.Spec.Suspend = true
	c := newFakeClient(env)
	r := &T3EnvironmentReconciler{Client: c, Scheme: c.Scheme(), Config: testCfg}
	r.Config.MCPServers = map[string]string{"company": "https://company.test/mcp"}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(env)}
	reconcile := func() {
		t.Helper()
		if _, err := r.Reconcile(ctx, req); err != nil {
			t.Fatal(err)
		}
		if err := c.Get(ctx, req.NamespacedName, env); err != nil {
			t.Fatal(err)
		}
	}
	reconcile()
	conflict := meta.FindStatusCondition(env.Status.Conditions, "MCPServerConflict")
	if conflict == nil || !strings.Contains(conflict.Message, "company") || meta.FindStatusCondition(env.Status.Conditions, "Ready").Reason != "Suspended" {
		t.Fatalf("conditions = %+v", env.Status.Conditions)
	}
	r.Config.MCPServers = nil
	reconcile()
	if meta.FindStatusCondition(env.Status.Conditions, "MCPServerConflict") != nil {
		t.Fatalf("stale conflict in %+v", env.Status.Conditions)
	}
}

func TestMCPPolicyLeavesUnownedConfigMapAlone(t *testing.T) {
	ctx := t.Context()
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "other", UID: "test"}}
	env.Spec.EnableCloudConnectors = true
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Namespace: environment.NamespaceName(env), Name: environment.PolicyName, UID: "foreign",
	}, Data: map[string]string{"existing": "keep"}}
	c := newFakeClient(env, cm)
	r := &T3EnvironmentReconciler{Client: c, Scheme: c.Scheme(), Config: testCfg}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(env)}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	r.Config.MCPServers = map[string]string{"team": "https://team.test"}
	if _, err := r.Reconcile(ctx, req); err == nil || !strings.Contains(err.Error(), "not controlled") {
		t.Fatalf("expected an ownership error, got %v", err)
	}
	got := &corev1.ConfigMap{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(cm), got); err != nil || got.Data["existing"] != "keep" {
		t.Fatalf("unexpected ConfigMap %v, err = %v", got, err)
	}
	other := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "another", UID: "another"}}
	got.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(other, t3codev1alpha1.GroupVersion.WithKind("T3Environment"))}
	if err := c.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, req); err == nil {
		t.Fatal("expected an ownership error for another controller")
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(cm), got); err != nil || got.Data["existing"] != "keep" || controllerUID(got) != other.UID {
		t.Fatalf("modified another controller's ConfigMap %v, err = %v", got, err)
	}
}

func TestRejectsInvalidPlugins(t *testing.T) {
	for _, tc := range []struct{ name, repo, id string }{
		{"bad.name", "https://git.test/a", "review@lab"},
		{"lab", "https://git.test", "review@lab"},
		{"lab", "http://git.test/a", "review@lab"},
		{"lab", "https://user@git.test/a", "review@lab"},
		{"lab", "https://git.test/a?key=value", "review@lab"},
		{"lab", "https://git.test/a#fragment", "review@lab"},
		{"lab", "https://git.test/a", "missing"},
		{"lab", "https://git.test/a", "review@bad@lab"},
	} {
		env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "bad-plugin"}}
		env.Spec.PluginMarketplaces = map[string]t3codev1alpha1.PluginMarketplace{tc.name: {URL: tc.repo}}
		env.Spec.Plugins = []string{tc.id}
		if err := k8sClient.Create(t.Context(), env, client.DryRunAll); !apierrors.IsInvalid(err) {
			t.Errorf("%v: err = %v, want Invalid", tc, err)
		}
	}
}
