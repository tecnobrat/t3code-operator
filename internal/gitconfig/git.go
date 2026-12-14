package gitconfig

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"
)

type GitAuth string

const (
	GitAuthNone        GitAuth = "none"
	GitAuthToken       GitAuth = "token"
	GitAuthGenerateSSH GitAuth = "generateSSH"
	GitAuthSSH         GitAuth = "ssh"
	GitAuthGH          GitAuth = "gh"
)

const (
	sshInsteadOfKey  = "url.git@github.com:.insteadOf"
	sshInsteadOf     = "https://github.com/"
	credentialKey    = "credential.https://github.com.helper" //nolint:gosec // a config key, not a credential
	ghCredentialHelp = "!gh auth git-credential"              //nolint:gosec // a helper command, not a credential

	// managedInclude is how the user's global config references the file T3 Code owns; git expands the ~.
	managedInclude = "~/.config/t3code/gitconfig"
)

var ErrSSHKeyExists = errors.New("an SSH key already exists")

type GitSettings struct {
	Name      string
	Email     string
	Auth      GitAuth
	PublicKey string
	// KeyInsecure means id_ed25519 is accessible by group or others, so OpenSSH refuses to use it.
	KeyInsecure bool
	// GitHubURL is what git actually turns an https://github.com/ remote into, after every rewrite the user has.
	GitHubURL string
}

// AuthOverridden reports that the user's own git config routes GitHub remotes differently from the chosen mode.
func (s GitSettings) AuthOverridden() bool {
	rewritten := !strings.HasPrefix(s.GitHubURL, sshInsteadOf)
	return ((s.Auth == GitAuthSSH || s.Auth == GitAuthGenerateSSH) && !rewritten) ||
		((s.Auth == GitAuthGH || s.Auth == GitAuthToken) && rewritten)
}

type GitHome struct {
	Binary       string
	Home         string
	KeyComment   string
	IdentityFile string
}

func (g *GitHome) managedPath() string {
	return filepath.Join(g.Home, ".config", "t3code", "gitconfig")
}

func (g *GitHome) sshDir() string         { return filepath.Join(g.Home, ".ssh") }
func (g *GitHome) privateKeyPath() string { return filepath.Join(g.sshDir(), "id_ed25519") }
func (g *GitHome) publicKeyPath() string  { return g.privateKeyPath() + ".pub" }

func (g *GitHome) Settings(ctx context.Context) (GitSettings, error) {
	var s GitSettings
	var err error
	if s.Name, err = g.get(ctx, "user.name", "--global"); err != nil {
		return s, err
	}
	if s.Email, err = g.get(ctx, "user.email", "--global"); err != nil {
		return s, err
	}
	if s.Auth, err = g.managedAuth(ctx, g.managedPath()); err != nil {
		return s, err
	}
	if s.GitHubURL, err = g.resolveGitHubURL(ctx); err != nil {
		return s, err
	}
	if s.Auth == GitAuthSSH {
		s.PublicKey, err = g.get(ctx, "t3code.publicKey", "--file", g.managedPath())
		return s, err
	}
	if s.Auth != GitAuthGenerateSSH {
		return s, nil
	}
	if s.PublicKey, err = g.publicKey(); err != nil || s.PublicKey == "" {
		return s, err
	}
	info, err := os.Stat(g.privateKeyPath())
	if err != nil {
		return s, err
	}
	s.KeyInsecure = info.Mode().Perm()&0o077 != 0
	return s, nil
}

func (g *GitHome) resolveGitHubURL(ctx context.Context) (string, error) {
	var stdout, stderr bytes.Buffer
	//nolint:gosec // fixed binary and arguments; no shell is involved
	cmd := exec.CommandContext(ctx, g.Binary, "ls-remote", "--get-url", sshInsteadOf+"owner/repo.git")
	cmd.Dir = g.Home
	cmd.Env = append(os.Environ(), "HOME="+g.Home)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git ls-remote --get-url: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (g *GitHome) managedAuth(ctx context.Context, file string) (GitAuth, error) {
	auth, err := g.get(ctx, "t3code.auth", "--file", file)
	if err != nil || auth != "" {
		return GitAuth(auth), err
	}
	// Homes configured by the original admin page have no auth marker.
	insteadOf, err := g.get(ctx, sshInsteadOfKey, "--file", file)
	if err != nil || insteadOf == sshInsteadOf {
		return GitAuthGenerateSSH, err
	}
	helper, err := g.get(ctx, credentialKey, "--file", file)
	if err != nil || helper == ghCredentialHelp {
		return GitAuthGH, err
	}
	return GitAuthNone, nil
}

// publicKey derives the key from id_ed25519, so a missing or stale .pub file never misreports what ssh will use.
func (g *GitHome) publicKey() (string, error) {
	priv, err := os.ReadFile(g.privateKeyPath())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	derived, err := sshPublicKey(priv)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", g.privateKeyPath(), err)
	}
	if pub, err := os.ReadFile(g.publicKeyPath()); err == nil {
		if k, comment, _, _, err := ssh.ParseAuthorizedKey(pub); err == nil && bytes.Equal(k.Marshal(), derived.Marshal()) {
			return authorizedKey(k, comment), nil
		}
	}
	return authorizedKey(derived, ""), nil
}

func authorizedKey(k ssh.PublicKey, comment string) string {
	return strings.TrimSpace(strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " " + comment)
}

func sshPublicKey(pemBytes []byte) (ssh.PublicKey, error) {
	signer, err := ssh.ParsePrivateKey(pemBytes)
	if err == nil {
		return signer.PublicKey(), nil
	}
	var encrypted *ssh.PassphraseMissingError
	if errors.As(err, &encrypted) && encrypted.PublicKey != nil {
		return encrypted.PublicKey, nil
	}
	return nil, err
}

func (g *GitHome) Configure(ctx context.Context, name, email string, auth GitAuth) error {
	if auth == GitAuthGenerateSSH {
		if err := g.GenerateSSHKey(ctx); err != nil && !errors.Is(err, ErrSSHKeyExists) {
			return err
		}
	}
	return g.update(ctx, func(file string) error {
		if err := g.setIdentity(ctx, file, "name", name); err != nil {
			return err
		}
		if err := g.setIdentity(ctx, file, "email", email); err != nil {
			return err
		}
		if auth == "" {
			mode, err := g.defaultAuth(ctx)
			if err != nil || mode == "" {
				return err
			}
			if err := g.setAuth(ctx, file, mode); err != nil {
				return err
			}
			return g.unset(ctx, file, "t3code.auth")
		}
		return g.setAuth(ctx, file, auth)
	})
}

// Preserve each legacy identity field until the spec first takes ownership of it.
func (g *GitHome) setIdentity(ctx context.Context, file, field, value string) error {
	key, marker := "user."+field, "t3code."+field
	if value = strings.TrimSpace(value); value == "" {
		owned, err := g.get(ctx, marker, "--file", file)
		if err != nil || owned == "" {
			return err
		}
		return g.unset(ctx, file, key)
	}
	if err := g.run(ctx, 0, "--file", file, "--replace-all", marker, "true"); err != nil {
		return err
	}
	return g.run(ctx, 0, "--file", file, "--replace-all", key, value)
}

func (g *GitHome) defaultAuth(ctx context.Context) (GitAuth, error) {
	if _, err := os.Stat(g.managedPath()); err == nil {
		mode, err := g.get(ctx, "t3code.auth", "--file", g.managedPath())
		if err != nil || mode == "" {
			return "", err
		}
	}
	helper, err := g.output(ctx, exitKeyMissing, "--global", "--includes", "--get-urlmatch", "credential.helper", sshInsteadOf)
	if err != nil || (helper != "" && strings.TrimSpace(helper) != ghCredentialHelp) {
		return GitAuthNone, err
	}
	return GitAuthGH, nil
}

func (g *GitHome) setAuth(ctx context.Context, file string, auth GitAuth) error {
	for _, key := range []string{sshInsteadOfKey, credentialKey, "t3code.publicKey"} {
		if err := g.unset(ctx, file, key); err != nil {
			return err
		}
	}
	if err := g.run(ctx, 0, "--file", file, "--replace-all", "t3code.auth", string(auth)); err != nil {
		return err
	}
	switch auth {
	case GitAuthSSH, GitAuthGenerateSSH:
		if auth == GitAuthSSH {
			priv, err := os.ReadFile(g.IdentityFile)
			if err != nil {
				return err
			}
			key, err := sshPublicKey(priv)
			if err != nil {
				return err
			}
			if err := g.run(ctx, 0, "--file", file, "--replace-all", "t3code.publicKey", authorizedKey(key, "")); err != nil {
				return err
			}
		}
		return g.run(ctx, 0, "--file", file, "--add", sshInsteadOfKey, sshInsteadOf)
	case GitAuthGH, GitAuthToken:
		// Matches gh auth setup-git: an empty helper clears inherited helpers.
		if err := g.run(ctx, 0, "--file", file, "--add", credentialKey, ""); err != nil {
			return err
		}
		return g.run(ctx, 0, "--file", file, "--add", credentialKey, ghCredentialHelp)
	case GitAuthNone:
		return nil
	default:
		return fmt.Errorf("unknown git auth mode %q", auth)
	}
}

// update stages an edited copy of the managed file, adds the include to the user's global config, then renames the
// copy into place. A failure before the rename leaves at most an include of the previous file, or of a missing file,
// which git ignores.
func (g *GitHome) update(ctx context.Context, edit func(file string) error) error {
	path := g.managedPath()
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gitconfig.*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(current)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := edit(tmp.Name()); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	if err := g.ensureIncluded(ctx); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (g *GitHome) ensureIncluded(ctx context.Context) error {
	includes, err := g.output(ctx, exitKeyMissing, "--global", "--get-all", "include.path")
	if err != nil {
		return err
	}
	if slices.Contains(strings.Split(strings.TrimSpace(includes), "\n"), managedInclude) {
		return nil
	}
	return g.run(ctx, 0, "--global", "--add", "include.path", managedInclude)
}

func (g *GitHome) GenerateSSHKey(context.Context) error {
	if _, err := os.Lstat(g.privateKeyPath()); err == nil {
		return ErrSSHKeyExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	block, err := ssh.MarshalPrivateKey(priv, g.KeyComment)
	if err != nil {
		return err
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return err
	}
	authorized := authorizedKey(sshPub, g.KeyComment) + "\n"
	if err := os.MkdirAll(g.sshDir(), 0o700); err != nil {
		return err
	}
	if err := writeNew(g.privateKeyPath(), pem.EncodeToMemory(block), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(g.publicKeyPath(), []byte(authorized), 0o644); err != nil { //nolint:gosec // public key
		_ = os.Remove(g.privateKeyPath())
		return err
	}
	return nil
}

// get returns the effective value in scope (--global or --file <path>), following includes the way git itself does.
func (g *GitHome) get(ctx context.Context, key string, scope ...string) (string, error) {
	out, err := g.output(ctx, exitKeyMissing, append(scope, "--includes", "--get", key)...)
	return strings.TrimSpace(out), err
}

func (g *GitHome) unset(ctx context.Context, file, key string) error {
	return g.run(ctx, exitUnsetMissing, "--file", file, "--unset-all", key)
}

func (g *GitHome) run(ctx context.Context, missingKey int, args ...string) error {
	_, err := g.output(ctx, missingKey, args...)
	return err
}

// git config reports a missing key with a non-zero status, which differs between reads and unsets.
const (
	exitKeyMissing   = 1
	exitUnsetMissing = 5
)

// output runs `git config` with HOME pointed at the shared home, so --global picks ~/.gitconfig or the XDG location
// exactly as the user's shell would. The exit status missingKey is treated as an empty result.
func (g *GitHome) output(ctx context.Context, missingKey int, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	//nolint:gosec // fixed binary and subcommand; no shell is involved
	cmd := exec.CommandContext(ctx, g.Binary, append([]string{"config"}, args...)...)
	cmd.Env = append(os.Environ(), "HOME="+g.Home)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if missingKey != 0 && errors.As(err, &exit) && exit.ExitCode() == missingKey {
			return "", nil
		}
		return "", fmt.Errorf("git config %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func writeNew(path string, data []byte, perm fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return ErrSSHKeyExists
		}
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
