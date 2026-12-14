package gitconfig

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func newGitHome(t *testing.T) *GitHome {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	if err := os.Unsetenv("GIT_CONFIG_GLOBAL"); err != nil {
		t.Fatal(err)
	}
	return &GitHome{Binary: "git", Home: t.TempDir(), KeyComment: "alice@alice.t3.example.dev"}
}

// failingGit returns a GitHome on the same home whose git fails any invocation containing failOn.
func failingGit(t *testing.T, g *GitHome, failOn string) *GitHome {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	script := "#!/bin/sh\nfor a in \"$@\"; do [ \"$a\" = \"" + failOn + "\" ] && { echo boom >&2; exit 2; }; done\nexec " + gitPath + " \"$@\"\n"
	bin := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { //nolint:gosec // test stub must be executable
		t.Fatal(err)
	}
	return &GitHome{Binary: bin, Home: g.Home, KeyComment: g.KeyComment}
}

func writeHomeFile(t *testing.T, g *GitHome, rel, content string) string {
	t.Helper()
	path := filepath.Join(g.Home, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readHomeFile(t *testing.T, g *GitHome, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(g.Home, rel))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
}

func settings(t *testing.T, g *GitHome) GitSettings {
	t.Helper()
	s, err := g.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestGitSettingsEmptyHome(t *testing.T) {
	if s := settings(t, newGitHome(t)); s != (GitSettings{Auth: GitAuthNone, GitHubURL: "https://github.com/owner/repo.git"}) || s.AuthOverridden() {
		t.Errorf("settings = %+v", s)
	}
}

func TestGitReportsUserOverrides(t *testing.T) {
	ctx := context.Background()
	g := newGitHome(t)
	if err := g.Configure(ctx, "", "", GitAuthGenerateSSH); err != nil {
		t.Fatal(err)
	}
	if s := settings(t, g); s.GitHubURL != "git@github.com:owner/repo.git" || s.AuthOverridden() {
		t.Errorf("ssh mode: %+v", s)
	}
	writeHomeFile(t, g, ".gitconfig", "[url \"ssh://git@github.com/\"]\n\tinsteadOf = https://github.com/\n"+readHomeFile(t, g, ".gitconfig"))
	if err := g.Configure(ctx, "", "", GitAuthGH); err != nil {
		t.Fatal(err)
	}
	if s := settings(t, g); s.GitHubURL != "ssh://git@github.com/owner/repo.git" || !s.AuthOverridden() {
		t.Errorf("https mode under a user ssh:// rewrite: %+v", s)
	}
}

func TestGitResolveFailureIsAnError(t *testing.T) {
	if _, err := failingGit(t, newGitHome(t), "--get-url").Settings(context.Background()); err == nil {
		t.Error("expected error")
	}
}

func TestGitSetIdentityWritesManagedInclude(t *testing.T) {
	ctx := context.Background()
	g := newGitHome(t)
	user := "[user]\n\tname = Old\n[alias]\n\tco = checkout\n"
	writeHomeFile(t, g, ".gitconfig", user)
	if err := g.Configure(ctx, " Alice Smith ", "alice@example.dev", GitAuthNone); err != nil {
		t.Fatal(err)
	}
	if s := settings(t, g); s.Name != "Alice Smith" || s.Email != "alice@example.dev" {
		t.Errorf("settings = %+v", s)
	}
	if got, want := readHomeFile(t, g, ".gitconfig"), user+"[include]\n\tpath = "+managedInclude+"\n"; got != want {
		t.Errorf("global config =\n%s\nwant\n%s", got, want)
	}
	if err := g.Configure(ctx, "", "alice@example.dev", GitAuthNone); err != nil {
		t.Fatal(err)
	}
	if s := settings(t, g); s.Name != "Old" {
		t.Errorf("clearing the managed name should fall back to the user's own, got %q", s.Name)
	}
	if strings.Count(readHomeFile(t, g, ".gitconfig"), managedInclude) != 1 {
		t.Errorf("include added twice:\n%s", readHomeFile(t, g, ".gitconfig"))
	}
}

func TestGitIncludeUsesXDGConfigWhenPresent(t *testing.T) {
	g := newGitHome(t)
	writeHomeFile(t, g, ".config/git/config", "[user]\n\temail = old@example.dev\n")
	if err := g.Configure(context.Background(), "Alice", "", GitAuthNone); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readHomeFile(t, g, ".config/git/config"), managedInclude) {
		t.Errorf("XDG config not updated:\n%s", readHomeFile(t, g, ".config/git/config"))
	}
	if _, err := os.Stat(filepath.Join(g.Home, ".gitconfig")); !errors.Is(err, os.ErrNotExist) {
		t.Error("~/.gitconfig created alongside the XDG config")
	}
	if s := settings(t, g); s.Name != "Alice" || s.Email != "old@example.dev" {
		t.Errorf("settings = %+v", s)
	}
}

func TestGitSetAuthSwitchesModesWithoutTouchingUserConfig(t *testing.T) {
	ctx := context.Background()
	g := newGitHome(t)
	user := "[credential \"https://github.com\"]\n\thelper = manager\n[url \"git@github.com:\"]\n\tinsteadOf = git://github.com/\n"
	writeHomeFile(t, g, ".gitconfig", user)
	for _, auth := range []GitAuth{GitAuthGenerateSSH, GitAuthGH, GitAuthGenerateSSH, GitAuthNone, GitAuthToken, GitAuthGH} {
		if err := g.Configure(ctx, "", "", auth); err != nil {
			t.Fatalf("Configure(%q): %v", auth, err)
		}
		if s := settings(t, g); s.Auth != auth {
			t.Errorf("after Configure(%q) auth = %q", auth, s.Auth)
		}
	}
	if got := readHomeFile(t, g, ".gitconfig"); got != user+"[include]\n\tpath = "+managedInclude+"\n" {
		t.Errorf("user config changed:\n%s", got)
	}
	out, err := g.output(ctx, 0, "--file", g.managedPath(), "--get-all", credentialKey)
	if err != nil {
		t.Fatal(err)
	}
	if out != "\n"+ghCredentialHelp+"\n" {
		t.Errorf("helpers = %q, want the gh auth setup-git layout", out)
	}
}

func TestGitSSHModeRewritesGitHubURLs(t *testing.T) {
	ctx := context.Background()
	g := newGitHome(t)
	if err := g.Configure(ctx, "", "", GitAuthGenerateSSH); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "git", "ls-remote", "--get-url", "https://github.com/acme/repo.git")
	cmd.Env = append(os.Environ(), "HOME="+g.Home)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "git@github.com:acme/repo.git" {
		t.Errorf("url = %q", got)
	}
}

func TestGitSetAuthRejectsUnknownMode(t *testing.T) {
	if err := newGitHome(t).Configure(context.Background(), "", "", "gitlab"); err == nil {
		t.Error("expected error")
	}
}

func TestGitFailedEditChangesNothing(t *testing.T) {
	ctx := context.Background()
	g := newGitHome(t)
	if err := g.Configure(ctx, "", "", GitAuthGenerateSSH); err != nil {
		t.Fatal(err)
	}
	global, managed := readHomeFile(t, g, ".gitconfig"), readHomeFile(t, g, ".config/t3code/gitconfig")
	if err := failingGit(t, g, "--add").Configure(ctx, "", "", GitAuthGH); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want the --add failure", err)
	}
	if readHomeFile(t, g, ".gitconfig") != global || readHomeFile(t, g, ".config/t3code/gitconfig") != managed {
		t.Error("a failed edit changed the config")
	}
	if entries, err := os.ReadDir(filepath.Dir(g.managedPath())); err != nil || len(entries) != 1 {
		t.Errorf("temporary files left behind: %v %v", entries, err)
	}
}

func TestGitCommandFailuresAreErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := failingGit(t, newGitHome(t), "--includes").Settings(ctx); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("Settings err = %v", err)
	}
	if err := failingGit(t, newGitHome(t), "include.path").Configure(ctx, "Alice", "", GitAuthNone); err == nil {
		t.Error("SetIdentity: expected the include failure")
	}
	for failOn, name := range map[string]string{"--replace-all": "Alice", "--unset-all": ""} {
		if err := failingGit(t, newGitHome(t), failOn).Configure(ctx, name, "", GitAuthNone); err == nil {
			t.Errorf("SetIdentity with %s failing: expected error", failOn)
		}
	}
	if err := failingGit(t, newGitHome(t), "--unset-all").Configure(ctx, "", "", GitAuthNone); err == nil {
		t.Error("SetAuth: expected error")
	}
}

func TestGitManagedFileErrors(t *testing.T) {
	ctx := context.Background()
	g := newGitHome(t)
	writeHomeFile(t, g, ".config/t3code", "not a directory")
	if err := g.Configure(ctx, "Alice", "", GitAuthNone); err == nil {
		t.Error("SetIdentity: expected error")
	}
}

func TestGitRejectsNonRegularManagedFile(t *testing.T) {
	ctx := context.Background()
	for name, setup := range map[string]func(g *GitHome) error{
		"directory": func(g *GitHome) error { return os.MkdirAll(g.managedPath(), 0o700) },
		"dangling symlink": func(g *GitHome) error {
			if err := os.MkdirAll(filepath.Dir(g.managedPath()), 0o700); err != nil {
				return err
			}
			return os.Symlink(filepath.Join(g.Home, "missing"), g.managedPath())
		},
	} {
		g := newGitHome(t)
		if err := setup(g); err != nil {
			t.Fatal(err)
		}
		if err := g.Configure(ctx, "", "", GitAuthGenerateSSH); err == nil {
			t.Errorf("%s: expected error", name)
		}
		if got := readHomeFile(t, g, ".gitconfig"); got != "" {
			t.Errorf("%s: global config changed:\n%s", name, got)
		}
		if info, err := os.Lstat(g.managedPath()); err != nil || info.Mode().IsRegular() {
			t.Errorf("%s: managed path replaced: %v %v", name, info, err)
		}
	}
}

func TestGitFlagsInsecurePrivateKey(t *testing.T) {
	g := newGitHome(t)
	if err := g.Configure(context.Background(), "", "", GitAuthGenerateSSH); err != nil {
		t.Fatal(err)
	}
	if settings(t, g).KeyInsecure {
		t.Error("fresh key flagged insecure")
	}
	if err := os.Chmod(g.privateKeyPath(), 0o644); err != nil {
		t.Fatal(err)
	}
	if !settings(t, g).KeyInsecure {
		t.Error("0644 key not flagged")
	}
}

func TestSSHDirectoryErrors(t *testing.T) {
	g := newGitHome(t)
	writeHomeFile(t, g, ".config/t3code/gitconfig", "[t3code]\nauth = generateSSH\n")
	writeHomeFile(t, g, ".ssh", "not a directory")
	if err := g.GenerateSSHKey(context.Background()); err == nil {
		t.Error("GenerateSSHKey: expected error")
	}
	if _, err := g.Settings(context.Background()); err == nil {
		t.Error("Settings: expected error reading the key")
	}
}

func TestGenerateSSHKey(t *testing.T) {
	ctx := context.Background()
	g := newGitHome(t)
	if err := g.Configure(ctx, "", "", GitAuthGenerateSSH); err != nil {
		t.Fatal(err)
	}
	priv, err := os.ReadFile(g.privateKeyPath())
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	s, err := g.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pub, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(s.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	if pub.Type() != ssh.KeyAlgoED25519 || string(pub.Marshal()) != string(signer.PublicKey().Marshal()) || comment != "alice@alice.t3.example.dev" {
		t.Errorf("public key %q does not match the private key", s.PublicKey)
	}
	for path, want := range map[string]os.FileMode{g.sshDir(): 0o700 | os.ModeDir, g.privateKeyPath(): 0o600, g.publicKeyPath(): 0o644} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&(os.ModeDir|os.ModePerm) != want {
			t.Errorf("%s mode = %v, want %v", path, info.Mode(), want)
		}
	}
}

func TestGenerateSSHKeyNeverOverwritesPrivateKey(t *testing.T) {
	g := newGitHome(t)
	path := writeHomeFile(t, g, ".ssh/id_ed25519", "mine")
	if err := g.GenerateSSHKey(context.Background()); !errors.Is(err, ErrSSHKeyExists) {
		t.Errorf("err = %v, want ErrSSHKeyExists", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "mine" {
		t.Error("private key overwritten")
	}
}

func TestGenerateSSHKeyReplacesOrphanedPublicKey(t *testing.T) {
	ctx := context.Background()
	g := newGitHome(t)
	writeHomeFile(t, g, ".ssh/id_ed25519.pub", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl stale")
	if s, err := g.Settings(ctx); err != nil || s.PublicKey != "" {
		t.Fatalf("orphaned .pub reported as a key: %+v, %v", s, err)
	}
	if err := g.Configure(ctx, "", "", GitAuthGenerateSSH); err != nil {
		t.Fatal(err)
	}
	if s, _ := g.Settings(ctx); !strings.HasSuffix(s.PublicKey, " alice@alice.t3.example.dev") {
		t.Errorf("public key = %q", s.PublicKey)
	}
}

func TestPublicKeyDerivedFromPrivateKey(t *testing.T) {
	ctx := context.Background()
	g := newGitHome(t)
	if err := g.Configure(ctx, "", "", GitAuthGenerateSSH); err != nil {
		t.Fatal(err)
	}
	want, err := g.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	keyOnly := strings.Join(strings.Fields(want.PublicKey)[:2], " ")
	for name, pub := range map[string]*string{"missing": nil, "stale": ptrTo("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl other")} {
		if err := os.Remove(g.publicKeyPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if pub != nil {
			writeHomeFile(t, g, ".ssh/id_ed25519.pub", *pub)
		}
		s, err := g.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if s.PublicKey != keyOnly {
			t.Errorf("%s .pub: public key = %q, want %q", name, s.PublicKey, keyOnly)
		}
	}
}

func TestUnreadablePrivateKeyIsAnError(t *testing.T) {
	g := newGitHome(t)
	writeHomeFile(t, g, ".config/t3code/gitconfig", "[t3code]\nauth = generateSSH\n")
	writeHomeFile(t, g, ".ssh/id_ed25519", "not a key")
	if _, err := g.Settings(context.Background()); err == nil {
		t.Error("expected error")
	}
}

func ptrTo[T any](v T) *T { return &v }

func TestPublicKeyIgnoresExtraPubRecords(t *testing.T) {
	ctx := context.Background()
	g := newGitHome(t)
	if err := g.Configure(ctx, "", "", GitAuthGenerateSSH); err != nil {
		t.Fatal(err)
	}
	want, err := g.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	extra := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl other\n"
	if err := os.WriteFile(g.publicKeyPath(), []byte(want.PublicKey+"\n"+extra), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, _ := g.Settings(ctx); s.PublicKey != want.PublicKey {
		t.Errorf("public key = %q, want %q", s.PublicKey, want.PublicKey)
	}
}

func TestPublicKeyFromPassphraseProtectedKey(t *testing.T) {
	g := newGitHome(t)
	writeHomeFile(t, g, ".config/t3code/gitconfig", "[t3code]\nauth = generateSSH\n")
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	writeHomeFile(t, g, ".ssh/id_ed25519", string(pem.EncodeToMemory(block)))
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := g.Settings(context.Background()); err != nil || s.PublicKey != authorizedKey(sshPub, "") {
		t.Errorf("public key = %q, err = %v", s.PublicKey, err)
	}
}

func TestGenerateSSHKeyCleansUpWhenPublicKeyWriteFails(t *testing.T) {
	g := newGitHome(t)
	if err := os.MkdirAll(g.publicKeyPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := g.GenerateSSHKey(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	if _, err := os.Stat(g.privateKeyPath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("private key left behind: %v", err)
	}
}

func TestSetupDefaultsAndMigration(t *testing.T) {
	for _, tc := range []struct {
		name, global, managed string
		want                  GitAuth
	}{
		{"fresh", "", "", GitAuthGH},
		{"existing user helper", "[credential]\n helper = manager\n", "", GitAuthNone},
		{"legacy ssh", "", "[url \"git@github.com:\"]\n insteadOf = https://github.com/\n", GitAuthGenerateSSH},
		{"legacy HTTPS", "", "[credential \"https://github.com\"]\n helper = !gh auth git-credential\n", GitAuthGH},
		{"legacy opt-out", "", "[user]\n name = Alice\n", GitAuthNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGitHome(t)
			if tc.global != "" {
				writeHomeFile(t, g, ".gitconfig", tc.global)
			}
			if tc.managed != "" {
				writeHomeFile(t, g, ".config/t3code/gitconfig", tc.managed+"[user]\n email = legacy@example.com\n")
			}
			for range 2 {
				if err := g.Configure(t.Context(), "New", "", ""); err != nil {
					t.Fatal(err)
				}
				s := settings(t, g)
				if s.Auth != tc.want || s.Name != "New" || (tc.managed != "" && s.Email != "legacy@example.com") {
					t.Fatalf("unexpected settings: %+v", s)
				}
			}
			if err := g.Configure(t.Context(), "", "", GitAuthToken); err != nil {
				t.Fatal(err)
			}
			if s := settings(t, g); s.Name != "" || s.Auth != GitAuthToken || s.AuthOverridden() {
				t.Fatalf("explicit override: %+v", s)
			}
			if err := g.Configure(t.Context(), "", "", ""); err != nil {
				t.Fatal(err)
			}
			if s := settings(t, g); s.Auth == GitAuthToken {
				t.Fatal("token mode survived removal")
			}
		})
	}
}

func TestSSHSecret(t *testing.T) {
	source := newGitHome(t)
	if err := source.GenerateSSHKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	g := newGitHome(t)
	g.IdentityFile = source.privateKeyPath()
	if err := g.Configure(t.Context(), "", "", GitAuthSSH); err != nil {
		t.Fatal(err)
	}
	pub, err := source.publicKey()
	if err != nil {
		t.Fatal(err)
	}
	s := settings(t, g)
	if s.Auth != GitAuthSSH || s.AuthOverridden() || s.PublicKey != strings.TrimSuffix(pub, " "+source.KeyComment) {
		t.Errorf("settings = %+v", s)
	}
	if _, err := os.Stat(g.privateKeyPath()); !errors.Is(err, os.ErrNotExist) {
		t.Error("secret key copied to home")
	}
	if err := g.Configure(t.Context(), "", "", GitAuthGH); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readHomeFile(t, g, ".config/t3code/gitconfig"), "ssh-ed25519") {
		t.Error("stale public key")
	}
}

func TestGeneratedSSHKeySurvivesRestart(t *testing.T) {
	g := newGitHome(t)
	if err := g.Configure(t.Context(), "", "", GitAuthGenerateSSH); err != nil {
		t.Fatal(err)
	}
	want := settings(t, g).PublicKey
	if err := g.Configure(t.Context(), "", "", GitAuthGenerateSSH); err != nil {
		t.Fatal(err)
	}
	if got := settings(t, g).PublicKey; got == "" || got != want {
		t.Error("key changed on restart")
	}
}

func TestSSHSecretFailureLeavesPreviousConfigIntact(t *testing.T) {
	g := newGitHome(t)
	if err := g.Configure(t.Context(), "Alice", "", GitAuthGH); err != nil {
		t.Fatal(err)
	}
	before := settings(t, g)
	g.IdentityFile = filepath.Join(t.TempDir(), "key")
	for _, tc := range []string{"missing", "malformed"} {
		if tc == "malformed" {
			if err := os.WriteFile(g.IdentityFile, []byte("invalid"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := g.Configure(t.Context(), "Bob", "", GitAuthSSH); err == nil {
			t.Errorf("%s key accepted", tc)
		}
		if got := settings(t, g); got != before {
			t.Errorf("%s key left partial configuration", tc)
		}
	}
}
