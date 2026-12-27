# Project Instructions (t3code-operator)

Audience: AI coding agents working on this repo. Keep changes lean and forward-only.

## What this is

A Kubernetes operator that provisions per-user T3 Code environments. A cluster-scoped `T3Environment`
(`t3code.tecnobrat.com/v1alpha1`) named after a user reconciles into namespace `t3code-env-<name>`: a retained home
PVC, a single-replica Deployment, a Service, a NetworkPolicy admitting only the configured ingress sources, and a
Gateway API HTTPRoute at `<name><hostname-suffix>`. The pod runs the environment image twice: `t3 serve`, reached at
`/` and gated only by T3 Code's own pairing auth, and the `t3code-admin` sidecar (`cmd/admin`, `internal/admin`),
reached at `/_admin` (except `GET /_admin/healthz`, which stays unauthenticated for health checks). The sidecar
shares the home volume and drives `t3 auth` to mint pairing links and revoke sessions for the owner (`spec.owner`,
defaulting to the resource name).

Admin authentication defaults to trusted identity headers from an external authenticator. With `--auth-mode=oidc`
the operator web admin authenticates both UIs, and the owner sidecar redeems a single-use code over HTTPS. Keep
OAuth credentials and the operator session key out of environment pods. Optional integrations
stay opt-in flags: `--traefik-forward-auth-url` makes the operator create a Traefik forwardAuth Middleware per
environment (only then does it need the Traefik CRD), and `--route-annotation` stamps annotations onto every
environment route.

Layout: `api/v1alpha1` (types; markers drive generated CRD/RBAC), `internal/environment` (pure object builders),
`internal/controller` (reconciler + envtest suite), `cmd/operator`, `internal/webadmin` (operator web admin and OIDC login,
with public `GET /healthz`), `cmd/admin` + `internal/admin` (admin sidecar),
`internal/ui` (stylesheet and template helpers both admin UIs embed), `deploy/` (the generic kustomize install base),
`examples/` (install overlays and `T3Environment` manifests the docs link to; CI renders the overlays and
validates the manifests against the CRD), `docs/` (user documentation; the README keeps only a quick start),
`images/environment` (the per-user environment image, built once per `spec.channel`: `environment` from the stable
T3 Code pin, `environment-nightly` with `T3CODE_CHANNEL=nightly` from the nightly pin), `internal/registry` (resolves
image tags to digests). The image bundles no agent CLIs; users install and sign in to them from T3 Code's provider
settings.

The web admin edits only T3Environments labelled `app.kubernetes.io/managed-by: t3code-admin` (it stamps that label on
the ones it creates); everything else, such as GitOps-managed environments, is read-only there.

Generated files (`zz_generated.deepcopy.go`, `deploy/crd/`, `deploy/rbac/role.yaml`) come from `mise run format`;
never edit them by hand. Envtest needs `KUBEBUILDER_ASSETS`; `mise run test` sets it.

## MANDATORY QUALITY WORKFLOW

**CRITICAL: the complete quality workflow is NOT OPTIONAL. Always run it after ANY change, including code, tests,
docs, configs, manifests, and workflows.**

```bash
mise run format
mise run check
```

`format` regenerates and formats sources; `check` runs exactly what CI runs.

### RULES

- Do not skip the check because a change looks "small" or "obvious".
- Do not substitute individual verbs or pieces for the complete `mise run check` gate.
- If it fails, fix the issue and rerun until it passes cleanly. The work is not done until it does.

## Toolchain & environment

- Tool and runtime versions are managed by **mise**; `mise.toml` is the toolchain source of truth (updated by
  Renovate), and `tasks.toml` defines the canonical task graph. Never hardcode versions in docs or code; read
  `mise.toml`.
- mise provisions the toolchain; if a tool is missing, run `mise install`. Install Go modules with `mise run deps`;
  every task that runs Go depends on it, and it skips itself while `go.mod` and `go.sum` are unchanged.
- Task names are verbs (`deps`, `format`, `lint`, `test`, `build`, `scan`, `check`) with one-level `<verb>:<thing>`
  pieces (`lint:tasks`, `lint:modules`, `lint:generated`, `lint:go`, `lint:yaml`, `lint:actions`, `lint:shell`,
  `lint:kustomize`, `lint:kubernetes`, `scan:deps-config`, `scan:secrets`, `release:manifest`,
  `release:environment-inputs`) and the `test:coverage` variant. A verb runs all of its pieces; `check` runs `lint`, `test:coverage`, `build` and `scan`.
- `mise.lock` references uv lock sidecars under `.mise/locks/` for uvx-backed tools (yamllint). They are part of
  the lockfile: commit them alongside `mise.lock`, and regenerate both with `mise lock`. CI's
  `mise install --locked` fails without them.
- All tools are mise-provisioned. Never hand-install a linter or runtime with a curl script, package manager, or ad
  hoc binary download.

### CI trigger contract

CI (`.github/workflows/ci.yaml`) runs on GitHub-hosted runners for every pull request and every push to `main`. It
uses `pull_request`, never `pull_request_target`, so fork pull requests run with a read-only token and no secrets;
keep every job's `permissions` least-privilege. `check` is split across two parallel jobs: `Lint, scan, build` runs
`mise run --skip-tools lint ::: scan ::: build` and `Test` runs `mise run --skip-tools test:coverage`. Each installs its
complete tool boundary through `install_args` so task execution cannot silently install anything else, and keeps its
own Go cache. Pass `--skip-tools` explicitly in every CI invocation. Task definitions live in `tasks.toml`; change commands
there rather than duplicating bare invocations in workflows or documentation. Every workflow, not only `ci.yaml`, runs
repository commands only as `mise run --skip-tools <task>`, and new logic a workflow needs becomes a task first. Never
call a mise-managed tool from a workflow directly, through `mise exec` or `mise which`, or in an inline script; list the
tools the job needs in its `jdx/mise-action` `install_args` instead. The mise and Go caches restore for both
event types and save only from `main`. The `lint` and `test` Go caches restore only on an exact `go.sum` and `mise.toml`
match; don't add `restore-keys`, which would carry old module versions into every new cache. Concurrency is job-level,
and every job's group includes a key unique to that job, so stale runs are cancelled per job and jobs never cancel each
other.

Only pull requests validate all three images in parallel `Build (image: …)` jobs. On `main`, only the publishing
workflows build images, for changed environment inputs or an operator release. Publishers write each image's
`:buildcache` tag on GHCR and save Go cache mounts with buildkit-cache-dance. PRs only restore caches. Operator
builds can reuse environment Go caches from `main` because PRs cannot read caches saved under release tags.
Branch protection requires the `Check` job, the CI version of `mise run check`. It requires lint and test to succeed
and the image matrix to succeed on PRs or be skipped on pushes. Keep its name and include new jobs in both its
`needs` and result checks. On PRs, `Check` appears only after `Lint, scan, build`, `Test` and the `Build (image: …)` jobs
finish, so tools that list a PR's required checks may not show it yet and can report "all required checks passed"
from `Lint PR title` alone. A PR isn't green, or ready to hand back, until `Check` itself has passed.

### Releases

`.github/workflows/release-please.yaml` runs release-please on every push to `main`. It uses the
`RELEASE_GITHUB_TOKEN` secret so its events trigger workflows: the release PR it opens runs CI, and the release it
creates when that PR merges starts `.github/workflows/release.yaml` (`release: published`). That workflow checks the
tag against `.release-please-manifest.json`, publishes the operator image to `ghcr.io/<owner>/t3code-operator/` for
amd64 and arm64 (tagged with the version, `<major>.<minor>` and `latest`, with provenance attestations), and attaches
`dist/install.yaml` from `mise run release:manifest`. release-please also bumps the operator image tag in
`deploy/kustomization.yaml` (the `x-release-please-version` marker). Running `release.yaml` by hand with an existing
tag publishes that release again. Never merge the release PR on someone else's behalf; a human merges it.

Environment images are versioned by T3 Code, never by operator releases. Renovate bumps the stable and nightly T3 Code
pins in `images/environment/Dockerfile`, and `.github/workflows/environment-images.yaml` publishes
`environment:<T3 Code version>` and `environment-nightly:<T3 Code version>` from `main`, moving each image's `latest`.
The operator defaults to those `latest` tags, resolves them to digests every `--image-refresh-interval`, and rolls
environments when a tag moves; `spec.version` pins one T3 Code version instead.

## Commands

- Install dependencies: `mise run deps`
- Regenerate and format sources: `mise run format`
- Complete local gate: `mise run check`
- Focused work: a verb such as `mise run lint` or `mise run test`, or a piece such as `mise run lint:go`
- List every verb and piece: `mise tasks`

## Conventional Commits (CI)

Pull request titles are validated by `.github/workflows/pr-title.yaml` (`Lint PR title`)
([semantic-pull-request](https://github.com/amannn/action-semantic-pull-request)). Use
[Conventional Commits](https://www.conventionalcommits.org/) so the check passes.

**Required shape:** `type: description` or `type(scope): description` (scope is optional).

**Allowed `type` values** (must be lowercase, match CI exactly):

- `feat` — new behavior or user-facing capability
- `fix` — bug fix
- `perf` — performance improvement
- `refactor` — internal change without intended behavior change
- `docs` — documentation only
- `chore` — maintenance, tooling, deps, config not tied to a user feature
- `changelog` — changelog-oriented updates
- `ci` — CI workflow or automation

**Commits:** use the same convention for individual commit messages so history stays consistent; the CI job
validates the **PR title**, not each commit.

## Git & pull requests

- Branch off freshly-fetched `origin/main`, use Conventional Commits, keep commits scoped to a single logical change,
  and leave the merge to a human.
- Never force-push `main`, rewrite shared history, commit secrets, or change git/signing config.
- Superpowers plan and spec documents are local implementation aids; `docs/superpowers/` is gitignored and must not be
  committed.

## Comments

Comments are reserved for things that are genuinely complex or confusing — non-obvious constraints, invariants,
concurrency rules, upstream behavior, or workarounds for specific bugs. If removing the comment wouldn't confuse a
future reader, don't write it. Keep them to 1-3 lines; if understanding the code requires a long comment, refactor
the code instead.

- **No narration comments.** Don't restate what the code or config does.
- **No tombstone comments.** Don't leave notes about removed/renamed/replaced functionality. Git history is the
  record.
- **No reminder comments.** Don't write `// note that…` or `# remember to…` — encode the constraint in types,
  validation, or tests instead.
- **No PR-context comments.** Don't reference the current task, reviewer, or requester. Those belong in the PR
  description and rot fast.
- **No commented-out code.** Delete it.
- **No TODO comments** for bugs or cleanup; use issues or commits. TODOs are acceptable only for genuinely
  unimplemented features.

## Forbidden

- Introducing Helm, pre-commit hooks, or docker-compose.
- Logging or persisting credentials.
- Rewriting history unless explicitly instructed: no force-push, no amend, no rebasing away user work.
