package environment

import (
	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
)

const (
	NamespacePrefix = "t3code-env-"
	WorkloadName    = "t3code"
	HomeClaimName   = "home"
	MiddlewareName  = "t3code-auth"
	ServerPort      = 3773
	HomeDir         = "/home/node"
	T3BaseDir       = HomeDir + "/.t3"
	UserID          = 1000

	AdminContainerName = "admin"
	AdminCommand       = "t3code-admin"
	AdminPort          = 3774
	AdminPathPrefix    = "/_admin"
	AdminHealthzPath   = AdminPathPrefix + "/healthz"

	NameLabel        = "app.kubernetes.io/name"
	ManagedByLabel   = "app.kubernetes.io/managed-by"
	ManagedByValue   = "t3code-operator"
	EnvironmentLabel = "t3code.tecnobrat.com/environment"
)

func NamespaceName(env *t3codev1alpha1.T3Environment) string {
	return NamespacePrefix + env.Name
}

func Hostname(env *t3codev1alpha1.T3Environment, cfg Config) string {
	return env.Name + cfg.HostnameSuffix
}

func URL(env *t3codev1alpha1.T3Environment, cfg Config) string {
	return "https://" + Hostname(env, cfg)
}

func Owner(env *t3codev1alpha1.T3Environment) string {
	if env.Spec.Owner != "" {
		return env.Spec.Owner
	}
	return env.Name
}

func DisplayName(env *t3codev1alpha1.T3Environment, cfg Config) string {
	if env.Spec.DisplayName != "" {
		return env.Spec.DisplayName
	}
	return Hostname(env, cfg)
}

func Labels(env *t3codev1alpha1.T3Environment) map[string]string {
	return map[string]string{
		NameLabel:        WorkloadName,
		ManagedByLabel:   ManagedByValue,
		EnvironmentLabel: env.Name,
	}
}
