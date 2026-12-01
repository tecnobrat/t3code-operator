# Changelog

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
