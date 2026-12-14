package webadmin

import (
	"fmt"
	"net/http"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	t3codev1alpha1 "github.com/tecnobrat/t3code-operator/api/v1alpha1"
)

type envForm struct {
	Name, Owner, Image        string
	DisplayName               string
	Channel                   t3codev1alpha1.Channel
	Version                   string
	Suspend                   bool
	Tailscale                 bool
	StorageSize, StorageClass string
	CPURequest, MemoryRequest string
	CPULimit, MemoryLimit     string
	ResourceVersion           string
}

func formFromRequest(r *http.Request) envForm {
	v := func(key string) string { return strings.TrimSpace(r.PostFormValue(key)) }
	return envForm{
		Name:            v("name"),
		Owner:           v("owner"),
		DisplayName:     v("displayName"),
		Image:           v("image"),
		Channel:         t3codev1alpha1.Channel(v("channel")),
		Version:         v("version"),
		Suspend:         v("suspend") == "on",
		Tailscale:       v("tailscale") == "on",
		StorageSize:     v("storageSize"),
		StorageClass:    v("storageClass"),
		CPURequest:      v("cpuRequest"),
		MemoryRequest:   v("memoryRequest"),
		CPULimit:        v("cpuLimit"),
		MemoryLimit:     v("memoryLimit"),
		ResourceVersion: v("resourceVersion"),
	}
}

func formFromEnv(env *t3codev1alpha1.T3Environment) envForm {
	quantity := func(list corev1.ResourceList, name corev1.ResourceName) string {
		if q, ok := list[name]; ok {
			return q.String()
		}
		return ""
	}
	f := envForm{
		Name:            env.Name,
		Owner:           env.Spec.Owner,
		DisplayName:     env.Spec.DisplayName,
		Image:           env.Spec.Image,
		Channel:         env.Spec.Channel,
		Version:         env.Spec.Version,
		Suspend:         env.Spec.Suspend,
		Tailscale:       env.Spec.Tailscale.Enabled,
		CPURequest:      quantity(env.Spec.Resources.Requests, corev1.ResourceCPU),
		MemoryRequest:   quantity(env.Spec.Resources.Requests, corev1.ResourceMemory),
		CPULimit:        quantity(env.Spec.Resources.Limits, corev1.ResourceCPU),
		MemoryLimit:     quantity(env.Spec.Resources.Limits, corev1.ResourceMemory),
		ResourceVersion: env.ResourceVersion,
	}
	if !env.Spec.Storage.Size.IsZero() {
		f.StorageSize = env.Spec.Storage.Size.String()
	}
	if env.Spec.Storage.StorageClassName != nil {
		f.StorageClass = *env.Spec.Storage.StorageClassName
	}
	return f
}

func (f envForm) applyCreate(env *t3codev1alpha1.T3Environment) error {
	if f.StorageSize != "" {
		size, err := resource.ParseQuantity(f.StorageSize)
		if err != nil {
			return fmt.Errorf("storage size: %w", err)
		}
		env.Spec.Storage.Size = size
	}
	if f.StorageClass != "" {
		env.Spec.Storage.StorageClassName = &f.StorageClass
	}
	return f.applyUpdate(env)
}

// applyUpdate sets the editable fields; rules on their values live in the CRD. Resource keys other than cpu and
// memory are left as they are.
func (f envForm) applyUpdate(env *t3codev1alpha1.T3Environment) error {
	env.Spec.Owner = f.Owner
	env.Spec.DisplayName = f.DisplayName
	env.Spec.Image = f.Image
	env.Spec.Channel = f.Channel
	env.Spec.Version = f.Version
	env.Spec.Suspend = f.Suspend
	env.Spec.Tailscale.Enabled = f.Tailscale
	for _, q := range []struct {
		list  *corev1.ResourceList
		name  corev1.ResourceName
		value string
		label string
	}{
		{&env.Spec.Resources.Requests, corev1.ResourceCPU, f.CPURequest, "CPU request"},
		{&env.Spec.Resources.Requests, corev1.ResourceMemory, f.MemoryRequest, "memory request"},
		{&env.Spec.Resources.Limits, corev1.ResourceCPU, f.CPULimit, "CPU limit"},
		{&env.Spec.Resources.Limits, corev1.ResourceMemory, f.MemoryLimit, "memory limit"},
	} {
		if q.value == "" {
			delete(*q.list, q.name)
			continue
		}
		parsed, err := resource.ParseQuantity(q.value)
		if err != nil {
			return fmt.Errorf("%s: %w", q.label, err)
		}
		if *q.list == nil {
			*q.list = corev1.ResourceList{}
		}
		(*q.list)[q.name] = parsed
	}
	return nil
}
