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
		WithStatusSubresource(&t3codev1alpha1.T3Environment{}).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if obj.GetObjectKind().GroupVersionKind() == environment.MiddlewareGVK {
					return &meta.NoKindMatchError{GroupKind: environment.MiddlewareGVK.GroupKind()}
				}
				return c.Get(ctx, key, obj, opts...)
			},
		}).Build()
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

func TestReconcileWithoutForwardAuthRemovesOnlyControlledMiddleware(t *testing.T) {
	ctx := t.Context()
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "alice", UID: "current"}}
	previous := env.DeepCopy()
	previous.UID = "previous"
	kind := t3codev1alpha1.GroupVersion.WithKind("T3Environment")
	for _, tc := range []struct {
		name   string
		owner  *metav1.OwnerReference
		remove bool
	}{
		{"controlled", metav1.NewControllerRef(env, kind), true},
		{"previous environment", metav1.NewControllerRef(previous, kind), false},
		{"unowned", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newFakeClient(env.DeepCopy())
			r := &T3EnvironmentReconciler{Client: c, Scheme: c.Scheme(), Config: testCfg}
			r.Config.TraefikForwardAuthURL = ""
			req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(env)}
			if _, err := r.Reconcile(ctx, req); err != nil {
				t.Fatal(err)
			}

			// An earlier operator may already have removed the route filter.
			mw := environment.NewMiddleware(environment.NamespaceName(env))
			if tc.owner != nil {
				mw.SetOwnerReferences([]metav1.OwnerReference{*tc.owner})
			}
			if err := c.Create(ctx, mw); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Reconcile(ctx, req); err != nil {
				t.Fatal(err)
			}
			err := c.Get(ctx, client.ObjectKeyFromObject(mw), mw)
			if tc.remove && !apierrors.IsNotFound(err) {
				t.Fatalf("expected Middleware to be removed, got %v", err)
			}
			if !tc.remove && err != nil {
				t.Fatalf("expected Middleware to remain: %v", err)
			}
		})
	}
}

func TestReconcileRetriesFailedMiddlewareCleanup(t *testing.T) {
	ctx := t.Context()
	env := &t3codev1alpha1.T3Environment{ObjectMeta: metav1.ObjectMeta{Name: "alice", UID: "current"}}
	c := fake.NewClientBuilder().WithScheme(NewScheme()).WithObjects(env).
		WithStatusSubresource(&t3codev1alpha1.T3Environment{}).Build()
	r := &T3EnvironmentReconciler{Client: c, Scheme: c.Scheme(), Config: testCfg}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(env)}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}

	r.Config.TraefikForwardAuthURL = ""
	r.Client = interceptor.NewClient(c, interceptor.Funcs{
		Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			if obj.GetObjectKind().GroupVersionKind() == environment.MiddlewareGVK {
				return apierrors.NewForbidden(schema.GroupResource{Group: "traefik.io", Resource: "middlewares"}, obj.GetName(), nil)
			}
			return c.Delete(ctx, obj, opts...)
		},
	})
	if _, err := r.Reconcile(ctx, req); !apierrors.IsForbidden(err) {
		t.Fatalf("expected forbidden deletion to trigger a retry, got %v", err)
	}

	r.Client = c
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	mw := environment.NewMiddleware(environment.NamespaceName(env))
	if err := c.Get(ctx, client.ObjectKeyFromObject(mw), mw); !apierrors.IsNotFound(err) {
		t.Fatalf("expected retry to remove Middleware, got %v", err)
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
