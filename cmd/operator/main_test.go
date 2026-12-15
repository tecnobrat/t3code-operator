package main

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/tecnobrat/t3code-operator/internal/controller"
)

var requiredArgs = []string{
	"--hostname-suffix=.t3.test",
	"--gateway-name=gateway",
	"--gateway-namespace=gateway-system",
}

func env(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func TestParseOptionsReadsAdminGroupFromEnv(t *testing.T) {
	o, err := parseOptions(requiredArgs, env(map[string]string{"ADMIN_GROUP": "t3code-admins"}))
	if err != nil {
		t.Fatal(err)
	}
	if o.adminGroup != "t3code-admins" || o.webAddr != ":8082" || o.env.GatewayName != "gateway" {
		t.Errorf("options = %+v", o)
	}
}

func TestParseOptionsFlagOverridesEnv(t *testing.T) {
	o, err := parseOptions(append(requiredArgs, "--admin-group=ops"), env(map[string]string{"ADMIN_GROUP": "t3code-admins"}))
	if err != nil || o.adminGroup != "ops" {
		t.Fatalf("adminGroup = %q, err = %v", o.adminGroup, err)
	}
}

func TestParseOptionsReportsEveryMissingSetting(t *testing.T) {
	_, err := parseOptions(nil, env(nil))
	if err == nil {
		t.Fatal("parse succeeded without required settings")
	}
	for _, want := range []string{"--hostname-suffix", "--gateway-name", "--gateway-namespace", "ADMIN_GROUP"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

func TestParseOptionsDefaults(t *testing.T) {
	o, err := parseOptions(requiredArgs, env(map[string]string{"ADMIN_GROUP": "admins"}))
	if err != nil {
		t.Fatal(err)
	}
	if o.env.DefaultImage != "ghcr.io/tecnobrat/t3code-operator/environment:latest" ||
		o.env.NightlyImage != "ghcr.io/tecnobrat/t3code-operator/environment-nightly:latest" {
		t.Errorf("images = %q, %q", o.env.DefaultImage, o.env.NightlyImage)
	}
	if o.env.UserHeader != "X-Forwarded-User" || o.env.GroupsHeader != "X-Forwarded-Groups" || o.groupsSeparator != "," {
		t.Errorf("identity headers = %q, %q, %q", o.env.UserHeader, o.env.GroupsHeader, o.groupsSeparator)
	}
	if o.imageRefresh != 5*time.Minute {
		t.Errorf("image refresh = %v, want 5m", o.imageRefresh)
	}
	if o.env.TraefikForwardAuth() || o.env.ImagePullSecret != "" {
		t.Errorf("optional integrations enabled by default: %+v", o.env)
	}
}

func TestParseOptionsAuthAndRouting(t *testing.T) {
	o, err := parseOptions(append(requiredArgs,
		"--user-header=x-amzn-oidc-identity",
		"--traefik-forward-auth-url=http://auth.test/forward",
		"--route-annotation=example.com/a=1",
		"--route-annotation=example.com/b=url: {url}/x",
		"--ingress-cidr=10.0.0.0/16",
	), env(map[string]string{"ADMIN_GROUP": "admins"}))
	if err != nil {
		t.Fatal(err)
	}
	if o.env.UserHeader != "x-amzn-oidc-identity" || !o.env.TraefikForwardAuth() {
		t.Errorf("auth = %+v", o.env)
	}
	if len(o.env.RouteAnnotations) != 2 || o.env.RouteAnnotations["example.com/b"] != "url: {url}/x" {
		t.Errorf("route annotations = %v", o.env.RouteAnnotations)
	}
	if len(o.env.IngressCIDRs) != 1 || o.env.IngressCIDRs[0] != "10.0.0.0/16" {
		t.Errorf("ingress CIDRs = %v", o.env.IngressCIDRs)
	}
}

func TestTailscaleRequiredTailnet(t *testing.T) {
	for _, id := range []string{"", "T123456CNTRL", "o123456CNTRL", "example.ts.net", "T1,T2", "T1/..", "required:T1"} {
		o, err := parseOptions(append(requiredArgs, "--tailscale-required-tailnet="+id), env(map[string]string{"ADMIN_GROUP": "admins"}))
		if id == "" || id == "T123456CNTRL" {
			if err != nil || o.env.TailscaleRequiredTailnet != id {
				t.Errorf("tailnet = %q, want %q, err = %v", o.env.TailscaleRequiredTailnet, id, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "--tailscale-required-tailnet") {
			t.Errorf("invalid tailnet %q: %v", id, err)
		}
	}
}

func TestParseOptionsRejectsMalformedValues(t *testing.T) {
	for _, arg := range []string{"--image-refresh-interval=-1m", "--route-annotation=novalue", "--route-annotation==x", "--ingress-cidr=10.0.0.0", "--user-header="} {
		if _, err := parseOptions(append(requiredArgs, arg), env(map[string]string{"ADMIN_GROUP": "admins"})); err == nil {
			t.Errorf("%s accepted", arg)
		}
	}
}

func TestParseOptionsRejectsUnknownFlags(t *testing.T) {
	if _, err := parseOptions([]string{"--nope"}, env(nil)); err == nil {
		t.Fatal("unknown flag accepted")
	}
}

func TestSetupRegistersControllerAndWebAdmin(t *testing.T) {
	o, err := parseOptions(requiredArgs, env(map[string]string{"ADMIN_GROUP": "t3code-admins"}))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := ctrl.NewManager(&rest.Config{Host: "http://127.0.0.1:1"}, ctrl.Options{
		Scheme:  controller.NewScheme(),
		Metrics: metricsserver.Options{BindAddress: "0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := setup(mgr, o); err != nil {
		t.Fatal(err)
	}
}

func TestMCPServerFlags(t *testing.T) {
	args := slices.Concat(requiredArgs, []string{
		"--admin-group=ops",
		"--mcp-server=company=https://company.test/mcp",
		"--mcp-server=team_1=https://mcp.test:8443/team?scope=tools",
	})
	o, err := parseOptions(args, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.env.MCPServers) != 2 || o.env.MCPServers["company"] != "https://company.test/mcp" || o.env.MCPServers["team_1"] != "https://mcp.test:8443/team?scope=tools" {
		t.Fatalf("servers = %v", o.env.MCPServers)
	}
	for _, value := range []string{
		"company=https://other.test", "missing", "Bad=https://mcp.test", "t3-code=https://mcp.test",
		"t3-code-direct=https://mcp.test", strings.Repeat("x", 49) + "=https://mcp.test",
		"x=http://mcp.test", "x=https:///mcp", "x=https://user:private@mcp.test",
		"x=https://mcp.test:65536", "x=https://mcp.test/#tools", "x=https://mcp.test/${HOME}",
	} {
		_, err := parseOptions(append(args, "--mcp-server="+value), env(nil))
		if err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("invalid MCP flag %q returned %v", value, err)
		}
	}
}

func TestParseOIDC(t *testing.T) {
	vars := map[string]string{"ADMIN_GROUP": "admins", "OIDC_CLIENT_SECRET": "example", "SESSION_KEY": base64.StdEncoding.EncodeToString(make([]byte, 32))}
	args := append(slices.Clone(requiredArgs), "--auth-mode=oidc", "--oidc-client-id=t3", "--oidc-issuer=https://login.example.org/", "--oidc-redirect-url=https://t3.test/oauth/callback")
	opts, err := parseOptions(args, env(vars))
	if err != nil || opts.oidc == nil || opts.env.OIDCURL != "https://t3.test" {
		t.Fatalf("missing OIDC settings: %v", err)
	}
	for _, bad := range []string{"--auth-mode=headers", "--auth-mode=other", "--oidc-issuer=http://login.test", "--oidc-redirect-url=https://t3.test/bad", "--oidc-redirect-url=http://t3.test/oauth/callback", "--session-duration=0", "--traefik-forward-auth-url=https://login.test"} {
		if _, err := parseOptions(append(args, bad), env(vars)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	for _, key := range []string{"SESSION_KEY", "OIDC_CLIENT_SECRET"} {
		old := vars[key]
		delete(vars, key)
		if _, err := parseOptions(args, env(vars)); err == nil {
			t.Errorf("accepted missing %s", key)
		}
		vars[key] = old
	}
}

func TestPluginFlags(t *testing.T) {
	args := slices.Concat(requiredArgs, []string{
		"--admin-group=ops",
		"--plugin-marketplace=company=https://git.test/company.git",
		"--plugin-marketplace=team=https://git.test/team.git",
		"--plugin=review@company", "--plugin=dev-tools@team",
	})
	o, err := parseOptions(args, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.env.PluginMarketplaces) != 2 || o.env.PluginMarketplaces["company"] != "https://git.test/company.git" ||
		o.env.PluginMarketplaces["team"] != "https://git.test/team.git" || !slices.Equal(o.env.Plugins, []string{"review@company", "dev-tools@team"}) {
		t.Fatalf("marketplaces = %v, plugins = %v", o.env.PluginMarketplaces, o.env.Plugins)
	}
	for _, arg := range []string{
		"--plugin-marketplace=company=https://git.test/other.git", "--plugin-marketplace=bad.name=https://git.test/repo",
		"--plugin-marketplace=custom=http://git.test/repo", "--plugin-marketplace=custom=https://git.test",
		"--plugin-marketplace=custom=https://user:private@git.test/repo", "--plugin-marketplace=custom=https://git.test/repo?token=private",
		"--plugin=missing", "--plugin=@team", "--plugin=dev@", "--plugin=too@many@names", "--plugin=../dev@team",
	} {
		if _, err := parseOptions(append(args, arg), env(nil)); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("invalid flag %q returned %v", arg, err)
		}
	}
}
