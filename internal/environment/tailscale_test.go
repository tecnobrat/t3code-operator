package environment

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
)

func TestTailscaleOptIn(t *testing.T) {
	env, cfg := testEnv(), validConfig()
	cfg.OIDCURL = "https://admin.example.com"
	env.Spec.EnableCloudConnectors = true
	base := podSpec(env, cfg, "image")
	render := func() (corev1.PodSpec, []PolicyFile) {
		t.Helper()
		files, err := PolicyFiles(env, cfg)
		if err != nil {
			t.Fatal(err)
		}
		pod := podSpec(env, cfg, "image")
		if len(files) > 0 {
			MountPolicy(&pod, files)
		}
		if len(pod.Containers) != 2 || !reflect.DeepEqual(pod.Containers[1], base.Containers[1]) {
			t.Fatal("Tailscale changed the admin container or added a sidecar")
		}
		return pod, files
	}

	cfg.TailscaleRequiredTailnet = "T123456CNTRL"
	if pod, files := render(); len(files) != 0 || !reflect.DeepEqual(pod, base) {
		t.Fatal("operator policy enabled Tailscale without an environment opt-in")
	}

	env.Spec.Tailscale.Enabled = true
	pod, files := render()
	main := pod.Containers[0]
	serve := corev1.EnvVar{Name: "T3CODE_TAILSCALE_SERVE", Value: "true"}
	required := corev1.EnvVar{Name: "T3CODE_TAILSCALE_REQUIRED_TAILNET", Value: cfg.TailscaleRequiredTailnet}
	if !slices.Contains(main.Env, serve) || !slices.Contains(main.Env, required) {
		t.Fatalf("missing Tailscale settings: %v", main.Env)
	}
	want := PolicyFile{"/etc/tailscale/syspolicy.json", `{"Tailnet":"required:T123456CNTRL"}`}
	mount := corev1.VolumeMount{Name: PolicyName, MountPath: want.mountPath, SubPath: "syspolicy.json", ReadOnly: true}
	if !slices.Equal(files, []PolicyFile{want}) || !reflect.DeepEqual(main.VolumeMounts, append(base.Containers[0].VolumeMounts, mount)) {
		t.Fatalf("wrong registration policy or mount: %v, %v", files, main.VolumeMounts)
	}

	cfg.TailscaleRequiredTailnet = "T654321CNTRL"
	if _, changed := render(); len(changed) != 1 || changed[0].key() == want.key() {
		t.Fatal("changing the required tailnet should replace the policy key")
	}
	cfg.TailscaleRequiredTailnet = ""
	pod, files = render()
	if len(files) != 0 || !slices.Equal(pod.Containers[0].Env, append(base.Containers[0].Env, serve)) {
		t.Fatal("unrestricted Tailscale should only enable Serve")
	}
}

func TestTailscaleEntrypoint(t *testing.T) {
	script, err := os.ReadFile("../../images/environment/entrypoint.sh")
	if err != nil {
		t.Fatal(err)
	}
	entrypoint := strings.NewReplacer("/usr/local/bin/git-setup", "true", "-S /var/run/tailscale/tailscaled.sock", "-e $HOME/ready").Replace(string(script))
	for _, tc := range []struct {
		name, serve, required, state string
	}{
		{"disabled", "", "", ""},
		{"unrestricted", "true", "", "unrestricted"},
		{"required", "true", "T123456CNTRL", "T123456CNTRL"},
		{"wrong policy", "true", "T654321CNTRL", "T654321CNTRL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			for name, body := range map[string]string{
				".bashrc": "",
				"tailscaled": `#!/bin/sh
[ -z "$HTTPS_PROXY" ] || exit 1
echo "$*" > "$HOME/ready"
exec sleep 30
`,
				"tailscale": `#!/bin/sh
[ "$*" = "syspolicy list --json" ] || exit 1
echo '{"Settings":{"Tailnet":{"Value":"required:T123456CNTRL"}}}'
`,
				"t3": `#!/bin/sh
[ "$1" = serve ] || exit 1
echo "$NODE_USE_ENV_PROXY $HTTPS_PROXY $NO_PROXY" > "$HOME/started"
`,
			} {
				if err := os.WriteFile(filepath.Join(home, name), []byte(body), 0o700); err != nil { //nolint:gosec // executable test stub
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "bash")
			cmd.Env = []string{
				"HOME=" + home, "PATH=" + home + ":" + os.Getenv("PATH"), "NO_PROXY=example.org",
				"T3CODE_TAILSCALE_SERVE=" + tc.serve, "T3CODE_TAILSCALE_REQUIRED_TAILNET=" + tc.required,
			}
			cmd.Stdin = strings.NewReader(entrypoint)
			out, runErr := cmd.CombinedOutput()
			started, err := os.ReadFile(filepath.Join(home, "started"))
			if tc.name == "wrong policy" {
				if runErr == nil || !os.IsNotExist(err) || !strings.Contains(string(out), "did not load") {
					t.Fatalf("expected startup to fail on policy mismatch: %v, %s", runErr, out)
				}
				return
			}
			if runErr != nil || err != nil {
				t.Fatalf("startup: %v, %v, %s", runErr, err, out)
			}
			args, err := os.ReadFile(filepath.Join(home, "ready"))
			if tc.serve == "" {
				if !os.IsNotExist(err) || strings.TrimSpace(string(started)) != "example.org" {
					t.Fatal("disabled environment started the daemon or set proxy variables")
				}
				return
			}
			if err != nil || !strings.Contains(string(args), "--tun=userspace-networking") ||
				!strings.Contains(string(args), "--statedir="+home+"/.local/share/tailscale/"+tc.state) ||
				!strings.Contains(string(args), "--outbound-http-proxy-listen=127.0.0.1:1055") ||
				!strings.HasPrefix(string(started), "1 http://127.0.0.1:1055 localhost,127.0.0.1,") || !strings.Contains(string(started), ",example.org") {
				t.Fatalf("daemon args = %s, T3 proxy = %s", args, started)
			}
		})
	}
}
