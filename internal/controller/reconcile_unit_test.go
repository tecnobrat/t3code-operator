package controller

import (
	"context"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
	"github.com/tecnobrat/t3code-operator/internal/environment"
)

func TestReconcileWithoutTraefikCreatesNoMiddleware(t *testing.T) {
	ctx := context.Background()
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "bob"}}
	c := fake.NewClientBuilder().WithScheme(NewScheme()).WithObjects(env).
		WithStatusSubresource(&t3codev1alpha1.T3Environment{}).Build()
	cfg := testCfg
	cfg.TraefikForwardAuthURL = ""
	r := &T3EnvironmentReconciler{Client: c, Scheme: c.Scheme(), Config: cfg}
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key("", "bob")}); err != nil {
		t.Fatal(err)
	}

	ns := environment.NamespaceName(env)
	if err := c.Get(ctx, key(ns, environment.WorkloadName), &appsv1.Deployment{}); err != nil {
		t.Fatalf("deployment not reconciled: %v", err)
	}
	route := &gatewayv1.HTTPRoute{}
	if err := c.Get(ctx, key(ns, environment.WorkloadName), route); err != nil {
		t.Fatal(err)
	}
	for _, rule := range route.Spec.Rules {
		for _, filter := range rule.Filters {
			if filter.Type == gatewayv1.HTTPRouteFilterExtensionRef {
				t.Errorf("rule %+v references auth filters", rule)
			}
		}
	}
	middlewares := &unstructured.UnstructuredList{}
	middlewares.SetGroupVersionKind(environment.MiddlewareGVK.GroupVersion().WithKind("MiddlewareList"))
	if err := c.List(ctx, middlewares, client.InNamespace(ns)); err != nil {
		t.Fatal(err)
	}
	if len(middlewares.Items) != 0 {
		t.Errorf("middlewares = %d, want none", len(middlewares.Items))
	}
}

func TestReconcileConflictIsRetriedWithoutErrorStatus(t *testing.T) {
	ctx := context.Background()
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "carol"}}
	conflict := apierrors.NewConflict(schema.GroupResource{Group: "apps", Resource: "deployments"}, "t3code", nil)
	c := fake.NewClientBuilder().WithScheme(NewScheme()).WithObjects(env).
		WithStatusSubresource(&t3codev1alpha1.T3Environment{}).
		WithInterceptorFuncs(interceptor.Funcs{
			Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				if _, ok := obj.(*appsv1.Deployment); ok {
					return conflict
				}
				return c.Create(ctx, obj, opts...)
			},
		}).Build()
	r := &T3EnvironmentReconciler{Client: c, Scheme: c.Scheme(), Config: testCfg}
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key("", "carol")}); !apierrors.IsConflict(err) {
		t.Fatalf("err = %v, want the conflict returned for a retry", err)
	}
	got := &t3codev1alpha1.T3Environment{}
	if err := c.Get(ctx, key("", "carol"), got); err != nil {
		t.Fatal(err)
	}
	if cond := meta.FindStatusCondition(got.Status.Conditions, conditionReady); cond != nil {
		t.Errorf("Ready = %+v, want no status written for a conflict", cond)
	}
}
