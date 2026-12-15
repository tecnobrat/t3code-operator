# Changelog

## [0.1.8](https://github.com/tecnobrat/t3code-operator/compare/v0.1.7...v0.1.8) (2026-12-15)


### Features

* configure MCP servers and plugins natively for Claude Code and Codex ([#117](https://github.com/tecnobrat/t3code-operator/issues/117)) ([bcae561](https://github.com/tecnobrat/t3code-operator/commit/bcae5612f81c90c470580f7aef881d7db70b3679))

## [0.1.7](https://github.com/tecnobrat/t3code-operator/compare/v0.1.6...v0.1.7) (2026-12-15)


### Bug Fixes

* let the admin sidecar see the T3 server PID for session revocation ([#107](https://github.com/tecnobrat/t3code-operator/issues/107)) ([70379fc](https://github.com/tecnobrat/t3code-operator/commit/70379fcc4dc27b10194c07d0c1ad1eb25ddb2669))

## [0.1.6](https://github.com/tecnobrat/t3code-operator/compare/v0.1.5...v0.1.6) (2026-12-14)


### Bug Fixes

* **controller:** remove owned Traefik Middleware when forward auth is disabled ([#103](https://github.com/tecnobrat/t3code-operator/issues/103)) ([606f746](https://github.com/tecnobrat/t3code-operator/commit/606f74649956bf2d3ad67fee73575af26af84898))

## [0.1.5](https://github.com/tecnobrat/t3code-operator/compare/v0.1.4...v0.1.5) (2026-12-14)


### Features

* **auth:** add native OIDC sign-in for both admin interfaces ([#99](https://github.com/tecnobrat/t3code-operator/issues/99)) ([7fe9080](https://github.com/tecnobrat/t3code-operator/commit/7fe9080a8a240cba0d82d91c5fc520dc8382d7fd))
* make Claude and Codex cloud connectors opt-in per environment ([#96](https://github.com/tecnobrat/t3code-operator/issues/96)) ([d7aa618](https://github.com/tecnobrat/t3code-operator/commit/d7aa61836c9ad00aa4eaa56f23a4fefe26d33152))
* support user-managed Tailscale access in T3 environments ([#101](https://github.com/tecnobrat/t3code-operator/issues/101)) ([dcbda46](https://github.com/tecnobrat/t3code-operator/commit/dcbda4629cf71956c46d66918d7c30728bec2650))

## [0.1.4](https://github.com/tecnobrat/t3code-operator/compare/v0.1.3...v0.1.4) (2026-12-14)


### Features

* **admin:** pair named devices through the desktop app or a QR code ([#95](https://github.com/tecnobrat/t3code-operator/issues/95)) ([c6978ed](https://github.com/tecnobrat/t3code-operator/commit/c6978ed60be1497ba6c9c2e36aca9e904374db6a))
* configure Git identity and GitHub authentication through T3Environment ([#91](https://github.com/tecnobrat/t3code-operator/issues/91)) ([e36e2d1](https://github.com/tecnobrat/t3code-operator/commit/e36e2d10da608315825c506fe773bb6b66e79b66))
* manage shared and per-environment MCP servers through T3 Code policy ([#94](https://github.com/tecnobrat/t3code-operator/issues/94)) ([ba37fde](https://github.com/tecnobrat/t3code-operator/commit/ba37fde6b05143c32399c8a077c437f105979cb3))

## [0.1.3](https://github.com/tecnobrat/t3code-operator/compare/v0.1.2...v0.1.3) (2026-12-11)


### Features

* leave agent install and sign-in to T3 Code's provider settings ([#64](https://github.com/tecnobrat/t3code-operator/issues/64)) ([7a3ae3a](https://github.com/tecnobrat/t3code-operator/commit/7a3ae3a10879c5b5ef64bce1c5145aa22a25e908))
* name environments in T3 Code by route hostname or spec.displayName ([#67](https://github.com/tecnobrat/t3code-operator/issues/67)) ([f4f2d33](https://github.com/tecnobrat/t3code-operator/commit/f4f2d332efaceeeb3d61eba20a0512a6caaa97e7))

## [0.1.2](https://github.com/tecnobrat/t3code-operator/compare/v0.1.1...v0.1.2) (2026-12-01)


### Bug Fixes

* spell out API server defaults so unchanged environments send no updates ([#19](https://github.com/tecnobrat/t3code-operator/issues/19)) ([a6cd235](https://github.com/tecnobrat/t3code-operator/commit/a6cd235a89cc66052ad9f8c3583937aff2269175))

## [0.1.1](https://github.com/tecnobrat/t3code-operator/compare/v0.1.0...v0.1.1) (2026-12-01)


### Features

* **environment:** rely on T3 Code's built-in No project instead of seeding ~/src ([#11](https://github.com/tecnobrat/t3code-operator/issues/11)) ([613cde9](https://github.com/tecnobrat/t3code-operator/commit/613cde9c85259b56e1a18e9260cdfbbf7760d31b))
* version environment images by T3 Code, not by operator release ([#13](https://github.com/tecnobrat/t3code-operator/issues/13)) ([3235e74](https://github.com/tecnobrat/t3code-operator/commit/3235e740f5319694cb63e4a9659a7fc6c201c67e))


### Bug Fixes

* retry environment image downloads and ignore operator-only Go modules ([#17](https://github.com/tecnobrat/t3code-operator/issues/17)) ([612965c](https://github.com/tecnobrat/t3code-operator/commit/612965c283c7337f8fe2d10bb7860776a363b99a))
* set X-Forwarded-Proto: https on environment routes to T3 Code ([#10](https://github.com/tecnobrat/t3code-operator/issues/10)) ([dd493b9](https://github.com/tecnobrat/t3code-operator/commit/dd493b9c29fe54bb3e0dfbe5d8701df512810c35))

## 0.1.0 (2026-12-01)


### Features

* add the T3 Code environment operator ([28113a5](https://github.com/tecnobrat/t3code-operator/commit/28113a5f802cb4b1fd386df5cf0f6933a7f47831))
* configurable auth integration, generic install manifests, and runtime agent CLI install ([d86cb7e](https://github.com/tecnobrat/t3code-operator/commit/d86cb7edcb75f9ae526bb42b97a2d20ee8a211d8))
* **image:** install agent CLIs into the home volume at first start ([f24912d](https://github.com/tecnobrat/t3code-operator/commit/f24912d9d1de8a84a94e2d14ff84d1c07c6a73de))
* make identity headers, Traefik forwardAuth, route annotations and ingress sources configurable ([4d0d35f](https://github.com/tecnobrat/t3code-operator/commit/4d0d35f1099a12e4d2d32741e6b6ff6205546845))
* publish multi-arch images and install.yaml with release-please ([326a0d7](https://github.com/tecnobrat/t3code-operator/commit/326a0d7b5ce9281b5db7d1e285a349d2b4e25681))
* release with release-please, publish multi-arch images, and add project docs ([b8a07f5](https://github.com/tecnobrat/t3code-operator/commit/b8a07f5f3799eb9dae2ba82134bc97642838d98f))


### Bug Fixes

* **deploy:** keep the web admin route in the base and namespace the Traefik overlay ([268b2f8](https://github.com/tecnobrat/t3code-operator/commit/268b2f86b6a8e0d6d1b1856cb1a031df2c14744d))
* **image:** install agent CLIs in the background so T3 Code starts immediately ([d1302a4](https://github.com/tecnobrat/t3code-operator/commit/d1302a445e0ceeeb78b7b8a0ea8eaff8322d8437))
* restrict environment pods to the gateway and reject cross-origin admin posts ([902dc56](https://github.com/tecnobrat/t3code-operator/commit/902dc5644daa0cae78282da1c2660db68c2e9d09))
* retry reconcile conflicts without reporting an error status ([ed71b83](https://github.com/tecnobrat/t3code-operator/commit/ed71b83d83c8e3c2d3da1183df36d20db3c78a36))
