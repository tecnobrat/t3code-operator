# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub's
[private vulnerability reporting](https://github.com/tecnobrat/t3code-operator/security/advisories/new) for this
repository. Do not open a public issue, pull request or discussion for a suspected vulnerability.

Include what you found, how to reproduce it, and the release or commit you tested. You will get an acknowledgement,
and fixes are released as new versions with a published advisory.

## Scope

In scope: the operator, the environment admin sidecar, the web admin, the environment image built from this
repository, and the install manifests.

Out of scope: vulnerabilities in T3 Code itself, Claude Code, Codex, or other upstream software. Report those to their
maintainers. Misconfiguration of the authentication layer in front of the gateway is also out of scope; see the
[security model](docs/security.md).

## Supported versions

Only the latest release receives fixes.
