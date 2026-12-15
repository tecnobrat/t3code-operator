package environment

import (
	"errors"
	"fmt"
	"regexp"
)

type Config struct {
	OIDCURL            string
	DefaultImage       string
	NightlyImage       string
	HostnameSuffix     string
	GatewayName        string
	GatewayNamespace   string
	ImagePullSecret    string
	MCPServers         map[string]string
	PluginMarketplaces map[string]string
	Plugins            []string

	TailscaleRequiredTailnet string

	// UserHeader and GroupsHeader name the identity headers the auth layer in front of the gateway sets.
	UserHeader   string
	GroupsHeader string

	// TraefikForwardAuthURL, when set, makes the operator create a Traefik forwardAuth Middleware per environment
	// and attach it to the admin route. Empty leaves authentication entirely to the gateway or load balancer.
	TraefikForwardAuthURL string

	// RouteAnnotations are stamped onto every environment's HTTPRoute; "{url}" in a value expands to its URL.
	RouteAnnotations map[string]string

	// IngressNamespace and IngressCIDRs are the only sources the environment NetworkPolicy admits.
	IngressNamespace string
	IngressCIDRs     []string
}

// IngressSourceNamespace is the namespace admitted when no CIDR is configured: the override, else the gateway's.
func (c Config) IngressSourceNamespace() string {
	if c.IngressNamespace != "" {
		return c.IngressNamespace
	}
	if len(c.IngressCIDRs) > 0 {
		return ""
	}
	return c.GatewayNamespace
}

func (c Config) TraefikForwardAuth() bool { return c.TraefikForwardAuthURL != "" }

// A distinct Service port and target keep an unfiltered OIDC route from reaching
// header-trusting pods during a rolling change of authentication mode.
func (c Config) adminPort() int32 {
	if c.OIDCURL != "" {
		return 3775
	}
	return AdminPort
}

var tailnetID = regexp.MustCompile(`^T[[:alnum:]]+$`)

func (c Config) Validate() error {
	var errs []error
	if c.OIDCURL != "" && c.TraefikForwardAuth() {
		errs = append(errs, errors.New("OIDC cannot be combined with --traefik-forward-auth-url"))
	}
	if c.TailscaleRequiredTailnet != "" && !tailnetID.MatchString(c.TailscaleRequiredTailnet) {
		errs = append(errs, errors.New("--tailscale-required-tailnet must be a single tailnet ID such as T123456CNTRL"))
	}
	for _, required := range []struct{ flag, value string }{
		{"--environment-image", c.DefaultImage},
		{"--environment-nightly-image", c.NightlyImage},
		{"--hostname-suffix", c.HostnameSuffix},
		{"--gateway-name", c.GatewayName},
		{"--gateway-namespace", c.GatewayNamespace},
		{"--user-header", c.UserHeader},
	} {
		if required.value == "" {
			errs = append(errs, fmt.Errorf("%s is required", required.flag))
		}
	}
	return errors.Join(errs...)
}
