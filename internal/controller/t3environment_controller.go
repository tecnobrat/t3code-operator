package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
	"github.com/tecnobrat/t3code-operator/internal/environment"
)

const conditionReady = "Ready"

// ImageResolver pins an image tag to the digest it currently points to.
type ImageResolver interface {
	Resolve(ctx context.Context, image string) (string, error)
}

type T3EnvironmentReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	Config environment.Config

	// Images, when set, pins each channel or version tag to its digest, and every ImageRefresh the reconciler looks
	// again so environments roll when the tag moves to a new build. Nil runs the tags as they are.
	Images       ImageResolver
	ImageRefresh time.Duration
}

// +kubebuilder:rbac:groups=t3code.tecnobrat.com,resources=t3environments,verbs=get;list;watch
// +kubebuilder:rbac:groups=t3code.tecnobrat.com,resources=t3environments/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=t3code.tecnobrat.com,resources=t3environments/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=namespaces;persistentvolumeclaims;serviceaccounts;services,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=create
// +kubebuilder:rbac:groups="",resources=configmaps,resourceNames=t3code-policy,verbs=get;list;watch;update;delete
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=httproutes,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=traefik.io,resources=middlewares,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=traefik.io,resources=middlewares,resourceNames=t3code-auth,verbs=delete

func (r *T3EnvironmentReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	env := &t3codev1alpha1.T3Environment{}
	if err := r.Get(ctx, req.NamespacedName, env); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !env.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	var result ctrl.Result
	if r.Images != nil && env.Spec.Image == "" {
		result.RequeueAfter = r.ImageRefresh
	}

	deployment, err := r.reconcileObjects(ctx, env)
	// A conflict only means another writer got there first; the retry resolves it, so it is not a status-worthy error.
	if apierrors.IsConflict(err) {
		return ctrl.Result{}, err
	}
	if err != nil {
		statusErr := r.updateStatus(ctx, env, env.Status.Image, metav1.ConditionFalse, "ReconcileError", err.Error())
		return ctrl.Result{}, errors.Join(err, statusErr)
	}

	status, reason, message := readiness(env, deployment)
	return result, r.updateStatus(ctx, env, deployment.Spec.Template.Spec.Containers[0].Image, status, reason, message)
}

// image is the environment's image pinned to its current digest. When the registry cannot answer, the deployment
// keeps the digest it already runs for that tag rather than restarting onto the bare tag.
func (r *T3EnvironmentReconciler) image(ctx context.Context, env *t3codev1alpha1.T3Environment, deployment *appsv1.Deployment) string {
	image := environment.Image(env, r.Config)
	if r.Images == nil || env.Spec.Image != "" {
		return image
	}
	pinned, err := r.Images.Resolve(ctx, image)
	if err == nil {
		return pinned
	}
	ctrl.LoggerFrom(ctx).Error(err, "cannot resolve the environment image digest", "image", image)
	if containers := deployment.Spec.Template.Spec.Containers; len(containers) > 0 && strings.HasPrefix(containers[0].Image, image+"@") {
		return containers[0].Image
	}
	return image
}

func (r *T3EnvironmentReconciler) reconcileObjects(ctx context.Context, env *t3codev1alpha1.T3Environment) (*appsv1.Deployment, error) {
	ns := environment.NamespaceName(env)
	objectMeta := func(name string) metav1.ObjectMeta { return metav1.ObjectMeta{Namespace: ns, Name: name} }

	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}
	if err := r.ensure(ctx, namespace, func() error {
		environment.MutateNamespace(namespace, env)
		return nil
	}); err != nil {
		return nil, err
	}

	claim := &corev1.PersistentVolumeClaim{ObjectMeta: objectMeta(environment.HomeClaimName)}
	if err := r.ensure(ctx, claim, func() error {
		environment.MutateHomeClaim(claim, env)
		return nil
	}); err != nil {
		return nil, err
	}

	serviceAccount := &corev1.ServiceAccount{ObjectMeta: objectMeta(environment.WorkloadName)}
	if err := r.ensureOwned(ctx, env, serviceAccount, func() error {
		environment.MutateServiceAccount(serviceAccount, env)
		return nil
	}); err != nil {
		return nil, err
	}

	policyFiles, err := environment.PolicyFiles(env, r.Config)
	if err != nil {
		return nil, err
	}
	cm := &corev1.ConfigMap{ObjectMeta: objectMeta(environment.PolicyName)}
	if len(policyFiles) > 0 {
		if err := r.ensureOwned(ctx, env, cm, func() error {
			// SetControllerReference rejects other controllers but accepts a recreated environment
			// with the same name. Also protect existing ConfigMaps without a controller.
			if cm.UID != "" && metav1.GetControllerOf(cm) == nil {
				return fmt.Errorf("ConfigMap %s is not controlled by this environment", cm.Name)
			}
			environment.MutatePolicy(cm, env, policyFiles)
			return nil
		}); err != nil {
			return nil, err
		}
	}

	deployment := &appsv1.Deployment{ObjectMeta: objectMeta(environment.WorkloadName)}
	if err := r.ensureOwned(ctx, env, deployment, func() error {
		environment.MutateDeployment(deployment, env, r.Config, r.image(ctx, env, deployment))
		if len(policyFiles) > 0 {
			environment.MountPolicy(&deployment.Spec.Template.Spec, policyFiles)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if len(policyFiles) == 0 {
		if err := r.removeOwned(ctx, env, cm); err != nil {
			return nil, err
		}
	}

	service := &corev1.Service{ObjectMeta: objectMeta(environment.WorkloadName)}
	if err := r.ensureOwned(ctx, env, service, func() error {
		environment.MutateService(service, env, r.Config)
		return nil
	}); err != nil {
		return nil, err
	}

	policy := &networkingv1.NetworkPolicy{ObjectMeta: objectMeta(environment.WorkloadName)}
	if err := r.ensureOwned(ctx, env, policy, func() error {
		environment.MutateNetworkPolicy(policy, env, r.Config)
		return nil
	}); err != nil {
		return nil, err
	}

	if r.Config.TraefikForwardAuth() {
		middleware := environment.NewMiddleware(ns)
		if err := r.ensureOwned(ctx, env, middleware, func() error {
			return environment.MutateMiddleware(middleware, env, r.Config)
		}); err != nil {
			return nil, err
		}
	}

	route := &gatewayv1.HTTPRoute{ObjectMeta: objectMeta(environment.WorkloadName)}
	if err := r.ensureOwned(ctx, env, route, func() error {
		environment.MutateHTTPRoute(route, env, r.Config)
		return nil
	}); err != nil {
		return nil, err
	}
	if !r.Config.TraefikForwardAuth() {
		if err := r.removeOwned(ctx, env, environment.NewMiddleware(ns)); err != nil && !meta.IsNoMatchError(err) {
			return nil, fmt.Errorf("remove unused Middleware: %w", err)
		}
	}

	return deployment, nil
}

func (r *T3EnvironmentReconciler) removeOwned(ctx context.Context, env *t3codev1alpha1.T3Environment, obj client.Object) error {
	if err := r.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
		return client.IgnoreNotFound(err)
	}
	if !metav1.IsControlledBy(obj, env) {
		return nil
	}
	version := obj.GetResourceVersion()
	return client.IgnoreNotFound(r.Delete(ctx, obj, client.Preconditions{ResourceVersion: &version}))
}

func (r *T3EnvironmentReconciler) ensure(ctx context.Context, obj client.Object, mutate controllerutil.MutateFn) error {
	if _, err := controllerutil.CreateOrUpdate(ctx, r.Client, obj, mutate); err != nil {
		return fmt.Errorf("reconcile %T %s: %w", obj, client.ObjectKeyFromObject(obj), err)
	}
	return nil
}

func (r *T3EnvironmentReconciler) ensureOwned(ctx context.Context, env *t3codev1alpha1.T3Environment, obj client.Object, mutate controllerutil.MutateFn) error {
	return r.ensure(ctx, obj, func() error {
		if err := mutate(); err != nil {
			return err
		}
		return controllerutil.SetControllerReference(env, obj, r.Scheme)
	})
}

func readiness(env *t3codev1alpha1.T3Environment, deployment *appsv1.Deployment) (metav1.ConditionStatus, string, string) {
	switch {
	case env.Spec.Suspend:
		return metav1.ConditionFalse, "Suspended", "environment is suspended"
	case rolloutAvailable(deployment):
		return metav1.ConditionTrue, "Available", "environment is serving"
	default:
		return metav1.ConditionFalse, "Progressing", "waiting for the environment pod to become available"
	}
}

func rolloutAvailable(deployment *appsv1.Deployment) bool {
	if deployment.Spec.Replicas == nil || *deployment.Spec.Replicas < 1 {
		return false
	}
	return deployment.Status.ObservedGeneration >= deployment.Generation &&
		deployment.Status.AvailableReplicas >= *deployment.Spec.Replicas
}

func (r *T3EnvironmentReconciler) updateStatus(ctx context.Context, env *t3codev1alpha1.T3Environment, image string, status metav1.ConditionStatus, reason, message string) error {
	base := env.DeepCopy()
	env.Status.ObservedGeneration = env.Generation
	env.Status.URL = environment.URL(env, r.Config)
	env.Status.Image = image
	var conflicts []string
	for name := range env.Spec.MCPServers {
		if _, managed := r.Config.MCPServers[name]; managed {
			conflicts = append(conflicts, name)
		}
	}
	if len(conflicts) > 0 {
		slices.Sort(conflicts)
		meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
			Type: "MCPServerConflict", Status: metav1.ConditionTrue, Reason: "OperatorNameReserved",
			Message:            "Operator servers take precedence. Rename or remove these spec.mcpServers entries: " + strings.Join(conflicts, ", "),
			ObservedGeneration: env.Generation,
		})
	} else {
		meta.RemoveStatusCondition(&env.Status.Conditions, "MCPServerConflict")
	}
	meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
		Type:               conditionReady,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: env.Generation,
	})
	if equality.Semantic.DeepEqual(base.Status, env.Status) {
		return nil
	}
	return r.Status().Patch(ctx, env, client.MergeFrom(base))
}

func (r *T3EnvironmentReconciler) SetupWithManager(mgr ctrl.Manager) error {
	b := ctrl.NewControllerManagedBy(mgr).
		For(&t3codev1alpha1.T3Environment{}).
		Owns(&corev1.ConfigMap{}).
		Owns(&corev1.ServiceAccount{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Owns(&gatewayv1.HTTPRoute{})
	// Watching Middlewares needs the Traefik CRD, so clusters without Traefik only work when the option is off.
	if r.Config.TraefikForwardAuth() {
		b = b.Owns(environment.NewMiddleware(""))
	}
	return b.Named("t3environment").Complete(r)
}
