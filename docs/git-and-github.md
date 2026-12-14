# Git and GitHub

Set each environment's commit identity and how Git authenticates to GitHub.

## Quick start

Most users only need an identity and a GitHub CLI login:

```yaml
spec:
  git:
    name: Alice
    email: alice@example.com
```

Then run this once in a T3 Code terminal:

```sh
gh auth login --hostname github.com --git-protocol https --web
```

Git and `gh` share that login, and it persists on the home volume. Full manifest:
[`examples/environments/basic.yaml`](../examples/environments/basic.yaml).

## Choose an auth mode

Set `spec.git.github.auth`:

| Mode | Use when | Example |
|---|---|---|
| `gh` | Users sign in to the GitHub CLI themselves. The default on a fresh home volume. | [`basic.yaml`](../examples/environments/basic.yaml) |
| `token` | You issue each user a GitHub token from a secret manager | [`git-token.yaml`](../examples/environments/git-token.yaml) |
| `ssh` | You provision a dedicated SSH key | [`git-ssh.yaml`](../examples/environments/git-ssh.yaml) |
| `generateSSH` | Users register an environment-generated key with GitHub | [`git-generate-ssh.yaml`](../examples/environments/git-generate-ssh.yaml) |
| `none` | Users manage their own Git configuration | — |

If you omit `auth`:

- On a fresh home volume, it becomes `gh`, or `none` if the user's own Git config already sets another credential
  helper.
- If the spec has never set it, earlier settings made from the admin page are kept.
- If you remove a mode the spec previously set, it falls back to that same default.

Existing SSH remotes keep using SSH in every mode.

### `gh`: the GitHub CLI login

Git asks `gh` for credentials on GitHub HTTPS remotes. `/_admin` shows whether the user is signed in.

### `token`: a token from a Secret

```yaml
spec:
  git:
    github:
      auth: token
      tokenSecretRef:
        name: github
        key: token
```

Create the Secret in the environment's namespace:

```sh
kubectl -n t3code-env-alice create secret generic github --from-file=token=./github-token
```

Reading the token from a file keeps it out of your shell history. Better still, have your secret manager create the
Secret.

Git (over HTTPS) and the bundled `gh` CLI both use the token. The pod waits for the Secret before it starts. Updates to
the Secret take effect on the next Git or `gh` call, once Kubernetes refreshes the mounted volume.

### `ssh`: a key from a Secret

```yaml
spec:
  git:
    github:
      auth: ssh
      sshKeySecretRef:
        name: github
        key: ssh-privatekey
```

```sh
kubectl -n t3code-env-alice create secret generic github --from-file=ssh-privatekey=./id_ed25519
```

### `generateSSH`: an environment-generated key

The environment generates an Ed25519 key on first start, or reuses `~/.ssh/id_ed25519` if it exists.

### SSH modes and `gh`

In both SSH modes, copy the public key from `/_admin` and [add it to GitHub](https://github.com/settings/ssh/new).
Both rewrite `https://github.com/` remotes to SSH. They don't sign in to `gh`; run `gh auth login` separately for API
access.

## Rotate credentials

| Mode | How |
|---|---|
| `token` | Update the Secret. No restart needed. |
| `ssh` | Point `sshKeySecretRef` at a new Secret, or restart the pod, so the private key and the public key shown on `/_admin` change together. |
| `generateSSH` | Move `~/.ssh/id_ed25519` and `~/.ssh/id_ed25519.pub` aside and restart the pod. Register the new public key, then delete the old key from GitHub and the environment. |

## How it works

At startup the environment writes `~/.config/t3code/gitconfig` and includes it from the user's Git config. Only the
main container mounts the referenced Secret.

- Changing `spec.git` restarts the pod.
- Omitted identity fields leave earlier settings alone. Removing a field you previously set falls back to the user's
  own config.
- Switching modes leaves existing keys and logins on the home volume.
- Git settings on `/_admin` are read-only.

If a `token` or `ssh` credential can't be configured, the environment refuses to start rather than fall back to an
older login. Pinned and custom images need an environment image that includes the Git setup command.

See also: [`T3Environment` reference](reference/t3environment.md#specgit) · [Security model](security.md)
