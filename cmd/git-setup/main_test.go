package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tecnobrat/t3code-operator/internal/gitconfig"
)

func TestStartup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("T3CODE_GIT_NAME", "Alice")
	t.Setenv("T3CODE_GIT_EMAIL", "alice@example.com")
	t.Setenv("T3CODE_GIT_KEY_COMMENT", "alice@t3")
	g := gitconfig.GitHome{Home: home, Binary: "git"}
	for _, auth := range []gitconfig.GitAuth{gitconfig.GitAuthGH, gitconfig.GitAuthGenerateSSH, gitconfig.GitAuthNone} {
		t.Setenv("T3CODE_GIT_AUTH", string(auth))
		if code := run(); code != 0 {
			t.Fatalf("%s: exit %d", auth, code)
		}
		s, err := g.Settings(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if s.Auth != auth || s.Name != "Alice" || s.Email != "alice@example.com" {
			t.Fatalf("%s: unexpected settings %+v", auth, s)
		}
		if auth == gitconfig.GitAuthGenerateSSH && !strings.HasSuffix(s.PublicKey, " alice@t3") {
			t.Error("missing key comment")
		}
	}
}

func TestStartupFailurePolicy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".config"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for auth, want := range map[string]int{"ssh": 1, "token": 1, "gh": 0, "": 0} {
		t.Setenv("T3CODE_GIT_AUTH", auth)
		if got := run(); got != want {
			t.Errorf("%q: exit %d, want %d", auth, got, want)
		}
	}
}
