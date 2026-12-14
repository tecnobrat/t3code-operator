package environment

import (
	"strings"
	"testing"
)

func validConfig() Config {
	return Config{
		DefaultImage:          "registry.example/env:latest",
		NightlyImage:          "registry.example/env-nightly:latest",
		HostnameSuffix:        "-t3.example.dev",
		GatewayName:           "gw",
		GatewayNamespace:      "gw-system",
		ImagePullSecret:       "pull",
		UserHeader:            "X-Auth-User",
		GroupsHeader:          "X-Auth-Groups",
		RouteAnnotations:      map[string]string{"example.com/health": "url: {url}/_admin/healthz"},
		TraefikForwardAuthURL: "http://auth.example/forward",
	}
}

func TestConfigValidateAcceptsCompleteConfig(t *testing.T) {
	if err := validConfig().Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

func TestConfigValidatePullSecretIsOptional(t *testing.T) {
	cfg := validConfig()
	cfg.ImagePullSecret = ""
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

func TestConfigValidateReportsEveryMissingFlag(t *testing.T) {
	err := Config{}.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want error")
	}
	for _, flag := range []string{"--environment-image", "--environment-nightly-image", "--hostname-suffix", "--gateway-name", "--gateway-namespace", "--user-header"} {
		if !strings.Contains(err.Error(), flag) {
			t.Errorf("error %q does not mention %s", err, flag)
		}
	}
}

func TestOIDCRejectsForwardAuth(t *testing.T) {
	cfg := validConfig()
	cfg.OIDCURL = "https://operator.example.org"
	if err := cfg.Validate(); err == nil {
		t.Error("accepted OIDC with forwardAuth")
	}
	cfg.TraefikForwardAuthURL = ""
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}
