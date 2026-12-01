package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
	"github.com/tecnobrat/t3code-operator/internal/environment"
)

type fakeResolver struct {
	digests map[string]string
	err     error
	asked   []string
}

func (f *fakeResolver) Resolve(_ context.Context, image string) (string, error) {
	f.asked = append(f.asked, image)
	if f.err != nil {
		return "", f.err
	}
	return image + "@" + f.digests[image], nil
}

func reconcileWithResolver(t *testing.T, c client.Client, images *fakeResolver, name string) ctrl.Result {
	t.Helper()
	r := &T3EnvironmentReconciler{Client: c, Scheme: c.Scheme(), Config: testCfg, Images: images, ImageRefresh: 5 * time.Minute}
	result, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key("", name)})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func runningImage(t *testing.T, c client.Client, env *t3codev1alpha1.T3Environment) string {
	t.Helper()
	d := &appsv1.Deployment{}
	if err := c.Get(context.Background(), key(environment.NamespaceName(env), environment.WorkloadName), d); err != nil {
		t.Fatal(err)
	}
	for _, container := range d.Spec.Template.Spec.Containers[1:] {
		if container.Image != d.Spec.Template.Spec.Containers[0].Image {
			t.Errorf("containers run different images: %+v", d.Spec.Template.Spec.Containers)
		}
	}
	return d.Spec.Template.Spec.Containers[0].Image
}

func newFakeClient(objs ...client.Object) client.Client {
	return fake.NewClientBuilder().WithScheme(NewScheme()).WithObjects(objs...).
		WithStatusSubresource(&t3codev1alpha1.T3Environment{}).Build()
}

func TestChannelImageRollsWhenItsTagMoves(t *testing.T) {
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "nora"}, Spec: t3codev1alpha1.T3EnvironmentSpec{Channel: t3codev1alpha1.ChannelNightly}}
	c := newFakeClient(env)
	images := &fakeResolver{digests: map[string]string{testCfg.NightlyImage: "sha256:one"}}

	if result := reconcileWithResolver(t, c, images, "nora"); result.RequeueAfter != 5*time.Minute {
		t.Errorf("requeue after = %v, want the refresh interval", result.RequeueAfter)
	}
	if got := runningImage(t, c, env); got != testCfg.NightlyImage+"@sha256:one" {
		t.Errorf("image = %q", got)
	}

	images.digests[testCfg.NightlyImage] = "sha256:two"
	reconcileWithResolver(t, c, images, "nora")
	if got := runningImage(t, c, env); got != testCfg.NightlyImage+"@sha256:two" {
		t.Errorf("image = %q, want the moved digest", got)
	}
	got := &t3codev1alpha1.T3Environment{}
	if err := c.Get(context.Background(), key("", "nora"), got); err != nil {
		t.Fatal(err)
	}
	if got.Status.Image != testCfg.NightlyImage+"@sha256:two" {
		t.Errorf("status image = %q", got.Status.Image)
	}
}

func TestPinnedVersionResolvesItsOwnTag(t *testing.T) {
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "pia"}, Spec: t3codev1alpha1.T3EnvironmentSpec{Version: "0.1.13"}}
	c := newFakeClient(env)
	images := &fakeResolver{digests: map[string]string{"registry.test/environment:0.1.13": "sha256:pinned"}}
	reconcileWithResolver(t, c, images, "pia")
	if got := runningImage(t, c, env); got != "registry.test/environment:0.1.13@sha256:pinned" {
		t.Errorf("image = %q", got)
	}
}

func TestUnreachableRegistryKeepsTheRunningDigest(t *testing.T) {
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "otto"}}
	c := newFakeClient(env)
	images := &fakeResolver{digests: map[string]string{testCfg.DefaultImage: "sha256:one"}}
	reconcileWithResolver(t, c, images, "otto")

	images.err = errors.New("registry down")
	reconcileWithResolver(t, c, images, "otto")
	if got := runningImage(t, c, env); got != testCfg.DefaultImage+"@sha256:one" {
		t.Errorf("image = %q, want the digest it already ran", got)
	}
}

func TestUnreachableRegistryFallsBackToTheTag(t *testing.T) {
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "rex"}}
	c := newFakeClient(env)
	reconcileWithResolver(t, c, &fakeResolver{err: errors.New("registry down")}, "rex")
	if got := runningImage(t, c, env); got != testCfg.DefaultImage {
		t.Errorf("image = %q, want the bare tag", got)
	}
}

func TestCustomImageIsUsedAsGivenWithoutRefresh(t *testing.T) {
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "ivy"}, Spec: t3codev1alpha1.T3EnvironmentSpec{Image: "registry.test/custom:1"}}
	c := newFakeClient(env)
	images := &fakeResolver{}
	if result := reconcileWithResolver(t, c, images, "ivy"); result.RequeueAfter != 0 {
		t.Errorf("requeue after = %v, want none for a custom image", result.RequeueAfter)
	}
	if got := runningImage(t, c, env); got != "registry.test/custom:1" || len(images.asked) != 0 {
		t.Errorf("image = %q, resolver asked %v", got, images.asked)
	}
}
