package controller

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/tecnobrat/t3code-operator/internal/environment"
)

var (
	k8sClient  client.Client
	restConfig *rest.Config
	testCfg    = environment.Config{
		DefaultImage:          "registry.test/environment:latest",
		NightlyImage:          "registry.test/environment-nightly:latest",
		HostnameSuffix:        "-t3.test",
		GatewayName:           "gateway-internal",
		GatewayNamespace:      "traefik",
		ImagePullSecret:       "registry-pull",
		TraefikForwardAuthURL: "http://auth.test/forward",
		UserHeader:            "X-Auth-User",
		GroupsHeader:          "X-Auth-Groups",
		RouteAnnotations:      map[string]string{"example.com/health": "url: {url}/_admin/healthz"},
	}
)

func TestMain(m *testing.M) {
	os.Exit(runSuite(m))
}

func runSuite(m *testing.M) int {
	gatewayDir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "sigs.k8s.io/gateway-api").Output()
	if err != nil {
		fmt.Fprintf(os.Stderr, "locate gateway-api module: %v\n", err)
		return 1
	}

	testEnv := &envtest.Environment{
		CRDDirectoryPaths: []string{
			filepath.Join("..", "..", "deploy", "crd"),
			filepath.Join("..", "..", "test", "crds"),
			filepath.Join(strings.TrimSpace(string(gatewayDir)), "config", "crd", "standard"),
		},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := testEnv.Start()
	if err != nil {
		fmt.Fprintf(os.Stderr, "start envtest (is KUBEBUILDER_ASSETS set? use `mise run test`): %v\n", err)
		return 1
	}
	defer func() { _ = testEnv.Stop() }()
	restConfig = cfg

	scheme := NewScheme()
	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		fmt.Fprintf(os.Stderr, "create client: %v\n", err)
		return 1
	}

	mgr, err := ctrl.NewManager(cfg, ctrl.Options{Scheme: scheme, Metrics: metricsserver.Options{BindAddress: "0"}})
	if err != nil {
		fmt.Fprintf(os.Stderr, "create manager: %v\n", err)
		return 1
	}
	reconciler := &T3EnvironmentReconciler{Client: mgr.GetClient(), Scheme: scheme, Config: testCfg}
	if err := reconciler.SetupWithManager(mgr); err != nil {
		fmt.Fprintf(os.Stderr, "setup reconciler: %v\n", err)
		return 1
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		if err := mgr.Start(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "manager stopped: %v\n", err)
		}
	}()

	return m.Run()
}

func eventually(t *testing.T, check func() error) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		err := check()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not met within 20s: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
