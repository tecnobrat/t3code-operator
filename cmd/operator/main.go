package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/fields"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/tecnobrat/t3code-operator/internal/controller"
	"github.com/tecnobrat/t3code-operator/internal/environment"
	"github.com/tecnobrat/t3code-operator/internal/registry"
	"github.com/tecnobrat/t3code-operator/internal/webadmin"
)

const imageRepository = "ghcr.io/tecnobrat/t3code-operator/"

type options struct {
	oidc            *webadmin.OIDC
	env             environment.Config
	imageRefresh    time.Duration
	metricsAddr     string
	probeAddr       string
	webAddr         string
	adminGroup      string
	groupsSeparator string
	zap             zap.Options
}

type annotationsFlag map[string]string

func (a annotationsFlag) String() string { return fmt.Sprint(map[string]string(a)) }

func (a annotationsFlag) Set(v string) error {
	key, value, ok := strings.Cut(v, "=")
	if !ok || key == "" {
		return fmt.Errorf("want key=value, got %q", v)
	}
	a[key] = value
	return nil
}

type cidrsFlag []string

func (c *cidrsFlag) String() string { return strings.Join(*c, ",") }

func (c *cidrsFlag) Set(v string) error {
	prefix, err := netip.ParsePrefix(v)
	if err != nil {
		return err
	}
	*c = append(*c, prefix.String())
	return nil
}

var mcpName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)

func parseMCPServers(values []string) (map[string]string, error) {
	servers := make(map[string]string, len(values))
	for _, v := range values {
		name, endpoint, ok := strings.Cut(v, "=")
		if !ok || !mcpName.MatchString(name) || name == "t3-code" || name == "t3-code-direct" {
			return nil, errors.New("--mcp-server expects name=https://host/path with an unreserved T3 Code server name")
		}
		if _, exists := servers[name]; exists {
			return nil, fmt.Errorf("duplicate --mcp-server name %q", name)
		}
		u, err := url.ParseRequestURI(endpoint)
		if err != nil || !strings.HasPrefix(endpoint, "https://") || u.Hostname() == "" || u.User != nil ||
			strings.ContainsAny(endpoint, " #{}\\") || utf8.RuneCountInString(endpoint) > 2048 {
			return nil, fmt.Errorf("--mcp-server %q requires a valid HTTPS URL without credentials or fragments", name)
		}
		if port := u.Port(); port != "" {
			if _, err := strconv.ParseUint(port, 10, 16); err != nil {
				return nil, fmt.Errorf("invalid port for --mcp-server %q", name)
			}
		}
		servers[name] = endpoint
	}
	return servers, nil
}

func parseOptions(args []string, getenv func(string) string) (options, error) {
	o := options{env: environment.Config{RouteAnnotations: map[string]string{}}}
	fs := flag.NewFlagSet("t3code-operator", flag.ContinueOnError)
	// Validate after parsing so flag errors never echo a URL containing credentials.
	var servers []string
	var authMode, scopes string
	var oidc webadmin.OIDCConfig
	fs.StringVar(&authMode, "auth-mode", "headers", "Admin authentication: headers or oidc")
	fs.StringVar(&oidc.Issuer, "oidc-issuer", "", "OIDC discovery issuer")
	fs.StringVar(&oidc.ClientID, "oidc-client-id", "", "Confidential OIDC client ID (set OIDC_CLIENT_SECRET and SESSION_KEY)")
	fs.StringVar(&oidc.RedirectURL, "oidc-redirect-url", "", "Registered operator callback URL ending in /oauth/callback")
	fs.StringVar(&oidc.UsernameClaim, "oidc-username-claim", "preferred_username", "ID token claim matching environment owners")
	fs.StringVar(&oidc.GroupsClaim, "oidc-groups-claim", "groups", "ID token string array containing group names")
	fs.StringVar(&scopes, "oidc-scopes", "profile email", "Space-separated scopes in addition to openid")
	fs.DurationVar(&oidc.Duration, "session-duration", 15*time.Minute, "Maximum OIDC session duration")
	fs.Func("mcp-server", "name=https://host/path MCP server managed in every environment, repeatable", func(v string) error {
		servers = append(servers, v)
		return nil
	})
	fs.StringVar(&o.env.DefaultImage, "environment-image", imageRepository+"environment:latest", "Environment image for the latest channel; spec.version replaces its tag")
	fs.StringVar(&o.env.NightlyImage, "environment-nightly-image", imageRepository+"environment-nightly:latest", "Environment image for the nightly channel; spec.version replaces its tag")
	fs.StringVar(&o.env.HostnameSuffix, "hostname-suffix", "", "Appended to the environment name to form its hostname, e.g. .t3.example.com")
	fs.StringVar(&o.env.GatewayName, "gateway-name", "", "Gateway that environment HTTPRoutes attach to")
	fs.StringVar(&o.env.GatewayNamespace, "gateway-namespace", "", "Namespace of that Gateway")
	fs.StringVar(&o.env.UserHeader, "user-header", "X-Forwarded-User", "Request header carrying the authenticated username, set by the auth layer in front of the gateway")
	fs.StringVar(&o.env.GroupsHeader, "groups-header", "X-Forwarded-Groups", "Request header carrying the authenticated user's groups")
	fs.StringVar(&o.groupsSeparator, "groups-separator", ",", "Separator between groups in --groups-header")
	fs.StringVar(&o.env.TraefikForwardAuthURL, "traefik-forward-auth-url", "", "Create a Traefik forwardAuth Middleware per environment that calls this address; empty leaves auth to the gateway")
	fs.Var(annotationsFlag(o.env.RouteAnnotations), "route-annotation", "key=value annotation for every environment HTTPRoute, repeatable; {url} expands to the environment URL")
	fs.StringVar(&o.env.IngressNamespace, "ingress-namespace", "", "Namespace allowed to reach environment pods (default --gateway-namespace unless --ingress-cidr is set)")
	fs.Var((*cidrsFlag)(&o.env.IngressCIDRs), "ingress-cidr", "CIDR allowed to reach environment pods, such as a load balancer subnet, repeatable")
	fs.StringVar(&o.env.ImagePullSecret, "image-pull-secret", "", "Optional pull secret name for environment pods")
	fs.StringVar(&o.env.TailscaleRequiredTailnet, "tailscale-required-tailnet", "", "Tailnet ID required for registration in Tailscale-enabled environments")
	fs.DurationVar(&o.imageRefresh, "image-refresh-interval", 5*time.Minute, "How often to look up the digest behind each environment image tag and roll environments onto a new build; 0 runs tags as they are")
	fs.StringVar(&o.metricsAddr, "metrics-bind-address", ":8080", "Metrics endpoint address")
	fs.StringVar(&o.probeAddr, "health-probe-bind-address", ":8081", "Health probe endpoint address")
	fs.StringVar(&o.webAddr, "web-bind-address", ":8082", "Web admin address")
	fs.StringVar(&o.adminGroup, "admin-group", getenv("ADMIN_GROUP"), "Group allowed into the web admin (env ADMIN_GROUP)")
	o.zap.BindFlags(fs)
	if err := fs.Parse(args); err != nil {
		return o, err
	}

	var err error
	o.env.MCPServers, err = parseMCPServers(servers)
	errs := []error{err}
	switch authMode {
	case "headers":
		fs.Visit(func(f *flag.Flag) {
			if strings.HasPrefix(f.Name, "oidc-") || f.Name == "session-duration" {
				errs = append(errs, fmt.Errorf("--%s requires --auth-mode=oidc", f.Name))
			}
		})
	case "oidc":
		oidc.ClientSecret = getenv("OIDC_CLIENT_SECRET")
		oidc.SessionKey = getenv("SESSION_KEY")
		oidc.Scopes = strings.Fields(scopes)
		o.oidc, err = webadmin.NewOIDC(oidc, o.env.HostnameSuffix, o.adminGroup)
		if err != nil {
			errs = append(errs, err)
		} else {
			o.env.OIDCURL = o.oidc.Origin()
		}
	default:
		errs = append(errs, errors.New("--auth-mode must be headers or oidc"))
	}
	errs = append(errs, o.env.Validate())
	if o.adminGroup == "" {
		errs = append(errs, errors.New("--admin-group or ADMIN_GROUP is required"))
	}
	if o.imageRefresh < 0 {
		errs = append(errs, errors.New("--image-refresh-interval must not be negative"))
	}
	if o.env.GroupsHeader == "" || o.groupsSeparator == "" {
		errs = append(errs, errors.New("--groups-header and --groups-separator are required for the web admin"))
	}
	return o, errors.Join(errs...)
}

func setup(mgr manager.Manager, o options) error {
	reconciler := &controller.T3EnvironmentReconciler{Client: mgr.GetClient(), Scheme: mgr.GetScheme(), Config: o.env}
	if o.imageRefresh > 0 {
		reconciler.Images = &registry.Resolver{TTL: o.imageRefresh}
		reconciler.ImageRefresh = o.imageRefresh
	}
	if err := reconciler.SetupWithManager(mgr); err != nil {
		return err
	}
	// Uncached so the page a write redirects to already shows that write.
	apiClient, err := client.New(mgr.GetConfig(), client.Options{Scheme: mgr.GetScheme(), Mapper: mgr.GetRESTMapper()})
	if err != nil {
		return err
	}
	if err := mgr.Add(&webadmin.Server{
		OIDC:            o.oidc,
		Addr:            o.webAddr,
		Client:          apiClient,
		AdminGroup:      o.adminGroup,
		UserHeader:      o.env.UserHeader,
		GroupsHeader:    o.env.GroupsHeader,
		GroupsSeparator: o.groupsSeparator,
		Log:             slog.New(logr.ToSlogHandler(ctrl.Log.WithName("webadmin"))),
	}); err != nil {
		return err
	}
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return err
	}
	return mgr.AddReadyzCheck("readyz", healthz.Ping)
}

func main() {
	o, err := parseOptions(os.Args[1:], os.Getenv)
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&o.zap)))
	log := ctrl.Log.WithName("setup")
	if err != nil {
		log.Error(err, "invalid configuration")
		os.Exit(1)
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Cache: cache.Options{ByObject: map[client.Object]cache.ByObject{
			&corev1.ConfigMap{}: {Field: fields.OneTermEqualSelector("metadata.name", environment.PolicyName)},
		}},
		Scheme:                 controller.NewScheme(),
		Metrics:                metricsserver.Options{BindAddress: o.metricsAddr},
		HealthProbeBindAddress: o.probeAddr,
	})
	if err != nil {
		log.Error(err, "unable to create manager")
		os.Exit(1)
	}
	if err := setup(mgr, o); err != nil {
		log.Error(err, "unable to set up manager")
		os.Exit(1)
	}
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		log.Error(err, "manager exited")
		os.Exit(1)
	}
}
