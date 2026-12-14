package gitconfig

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func imageFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "images", "environment", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTokenHelperReadsEachProjection(t *testing.T) {
	g := newGitHome(t)
	if err := g.Configure(t.Context(), "", "", GitAuthToken); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("T3CODE_GIT_AUTH", "token")
	t.Setenv("HOME", g.Home)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	wrapper := strings.NewReplacer("/run/t3code-git", dir, "/usr/local/lib/gh", dir+"/fake-gh").Replace(imageFile(t, "gh.sh"))
	for name, contents := range map[string]string{"gh": wrapper, "fake-gh": `#!/bin/sh
[ "$GH_TOKEN" = "$EXPECTED" ] || exit 1
case "$*" in
  "auth git-credential get") printf 'username=alice\npassword=fixture\n' ;;
  "api user") exit 0 ;;
  *) exit 1 ;;
esac
`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o700); err != nil { //nolint:gosec // executable test stub
			t.Fatal(err)
		}
	}
	for _, value := range []string{"first", "rotated"} {
		t.Setenv("EXPECTED", value)
		if err := os.WriteFile(filepath.Join(dir, "token"), []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := exec.CommandContext(t.Context(), "gh", "api", "user").Run(); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "git", "credential", "fill")
		cmd.Dir = g.Home
		cmd.Stdin = strings.NewReader("url=https://github.com/acme/repo.git\n\n")
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "token"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXPECTED", "")
	if err := exec.CommandContext(t.Context(), "gh", "api", "user").Run(); err == nil {
		t.Fatal("empty projection ignored")
	}
}

func TestSSHIdentityIsGitHubOnly(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("OpenSSH unavailable")
	}
	dir := t.TempDir()
	conf := filepath.Join(dir, "config")
	key := filepath.Join(dir, "identity")
	if err := os.WriteFile(conf, []byte(strings.ReplaceAll(imageFile(t, "github.conf"), "/run/t3code-git/identity", key)), 0o600); err != nil {
		t.Fatal(err)
	}
	check := func(host, want string) {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "ssh", "-G", "-F", conf, host).Output()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "identitiesonly yes") != (want != "") || (want != "" && !strings.Contains(string(out), "identityfile "+want+"\n")) || (want == "" && strings.Contains(string(out), key)) {
			t.Errorf("wrong identity for %s", host)
		}
	}
	t.Setenv("T3CODE_GIT_AUTH", "generateSSH")
	check("github.com", "~/.ssh/id_ed25519")
	check("example.com", "")
	t.Setenv("T3CODE_GIT_AUTH", "ssh")
	if err := os.WriteFile(key, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	check("github.com", key)
	check("example.com", "")
}
