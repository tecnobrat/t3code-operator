# Contributing

Issues and pull requests are welcome. For anything larger than a small fix, open an issue first so the approach can be
agreed before you write code.

## Proposing additions to the environment image

We [keep the image lean](docs/architecture.md#why-the-environment-image-stays-lean) by design. We generally
decline requests to bundle tools that users can install themselves with mise. If you need a particular version
of Node.js, Ruby or Go, you can [set a personal default](docs/environments.md#install-development-tools)
even if your project doesn't use mise.

For additions to the shared image, explain which operator or T3 Code feature needs the package, or which common
development workflow needs a system dependency that users can't install themselves. For packages specific to
your organization, build a [custom image](docs/environments.md#choose-a-t3-code-version).

## Making a change

1. Install [mise](https://mise.jdx.dev), then run `mise install` in the repository.
2. Make your change, with tests for new behavior.
3. Run `mise run format`, then `mise run check`. `check` runs exactly what CI runs and must pass.
4. Open a pull request against `main`. Its title must follow [Conventional Commits](https://www.conventionalcommits.org/)
   (for example `feat: add …` or `fix(webadmin): …`), because the title becomes the changelog entry.

[AGENTS.md](AGENTS.md) holds the repository's working rules, including the allowed commit types and the comment style.

## Releases

Releases are automated with [release-please](https://github.com/googleapis/release-please). Merged pull requests
accumulate in a release pull request, and merging that pull request tags the release, publishes the images and
attaches `install.yaml`.

## Security issues

Do not report vulnerabilities in public issues. See [SECURITY.md](SECURITY.md).
