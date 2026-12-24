ARG T3CODE_CHANNEL=latest

FROM tailscale/tailscale:v1.106.6@sha256:b6f00ab1c0a8423591e587847c58ac21f64c043fc644a161a7f85791dbd94f45 AS tailscale

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS admin-builder

WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY cmd/git-setup/ cmd/git-setup/
COPY internal/gitconfig/ internal/gitconfig/
COPY cmd/admin/ cmd/admin/
COPY internal/admin/ internal/admin/
COPY internal/ui/ internal/ui/
ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod \
  --mount=type=cache,target=/root/.cache/go-build \
  CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -ldflags="-s -w" -o /out/t3code-admin ./cmd/admin \
  && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -ldflags="-s -w" -o /out/git-setup ./cmd/git-setup

FROM node:26.15.1-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS base

# renovate: datasource=github-releases depName=jdx/mise
ARG MISE_VERSION=2026.12.16
# renovate: datasource=github-releases depName=cli/cli
ARG GH_VERSION=2.108.0

RUN apt-get update \
  && apt-get install -y --no-install-recommends \
    build-essential ca-certificates curl git jq less openssh-client procps unzip vim-tiny xz-utils \
  && rm -rf /var/lib/apt/lists/*

COPY --chmod=0644 images/environment/github.conf /etc/ssh/ssh_config.d/10-t3code.conf
ARG TARGETARCH
RUN set -eux; \
  archive="gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz"; \
  base="https://github.com/cli/cli/releases/download/v${GH_VERSION}"; \
  cd /tmp; \
  curl -fsSLO --retry 5 --retry-all-errors "${base}/${archive}"; \
  curl -fsSLO --retry 5 --retry-all-errors "${base}/gh_${GH_VERSION}_checksums.txt"; \
  grep " ${archive}\$" "gh_${GH_VERSION}_checksums.txt" | sha256sum -c -; \
  tar -xzf "${archive}" -C /usr/local/lib --strip-components=2 "gh_${GH_VERSION}_linux_${TARGETARCH}/bin/gh"; \
  rm -f "${archive}" "gh_${GH_VERSION}_checksums.txt"

COPY --chmod=0755 images/environment/gh.sh /usr/local/bin/gh
RUN /usr/local/bin/gh --version

RUN curl -fsSL --retry 5 --retry-all-errors -o /tmp/mise-install.sh https://mise.run \
  && MISE_VERSION="v${MISE_VERSION}" MISE_INSTALL_PATH=/usr/local/bin/mise sh /tmp/mise-install.sh \
  && rm /tmp/mise-install.sh \
  && mise --version

# GitHub's published host keys (https://api.github.com/meta), trusted system-wide so git over SSH needs no prompt.
COPY --chmod=0644 images/environment/ssh_known_hosts /etc/ssh/ssh_known_hosts
COPY --chmod=0755 images/environment/entrypoint.sh /usr/local/bin/t3code-entrypoint

# Each channel pins its own release in its own stage, so bumping one leaves the other image's layers untouched.
FROM base AS channel-latest
# renovate: datasource=github-releases depName=pingdotgg/t3code
ARG T3CODE_LATEST_VERSION=0.1.17
ENV T3CODE_VERSION=${T3CODE_LATEST_VERSION}

FROM base AS channel-nightly
# renovate: datasource=github-releases depName=pingdotgg/t3code
ARG T3CODE_NIGHTLY_VERSION=0.1.18-nightly.20261224.6733
ENV T3CODE_VERSION=${T3CODE_NIGHTLY_VERSION}

FROM channel-${T3CODE_CHANNEL}
ARG TARGETARCH

# The T3 runtime lives outside $HOME so the home volume mount cannot shadow it. Its release archive omits the MIT
# license, which redistribution must carry.
RUN set -eux; \
  case "$TARGETARCH" in amd64) arch=x64 ;; arm64) arch=arm64 ;; *) echo "unsupported arch $TARGETARCH" >&2; exit 1 ;; esac; \
  archive="t3-${T3CODE_VERSION}-linux-${arch}.tar.gz"; \
  base="https://github.com/pingdotgg/t3code/releases/download/v${T3CODE_VERSION}"; \
  cd /tmp; \
  curl -fsSLO --retry 5 --retry-all-errors "${base}/${archive}"; \
  curl -fsSLO --retry 5 --retry-all-errors "${base}/SHA256SUMS"; \
  grep " \*\{0,1\}${archive}\$" SHA256SUMS | sha256sum -c -; \
  mkdir -p /opt/t3; \
  tar -xzf "${archive}" -C /opt/t3 --strip-components=1; \
  ln -s /opt/t3/t3 /usr/local/bin/t3; \
  rm -f "${archive}" SHA256SUMS; \
  curl -fsSL --retry 5 --retry-all-errors "https://raw.githubusercontent.com/pingdotgg/t3code/v${T3CODE_VERSION}/LICENSE" -o /opt/t3/LICENSE; \
  t3 --version

COPY --from=admin-builder /out/ /usr/local/bin/
COPY --from=tailscale /usr/local/bin/tailscale /usr/local/bin/tailscaled /usr/local/bin/
RUN install -d -m 0700 -o node -g node /run/tailscale \
  && tailscaled --version \
  && curl -fsSL --retry 5 --retry-all-errors --create-dirs \
    "https://raw.githubusercontent.com/tailscale/tailscale/v$(tailscale version | head -n 1)/LICENSE" \
    -o /usr/local/share/doc/tailscale/LICENSE

ENV HOME=/home/node \
  PATH=/home/node/.local/bin:/home/node/.local/share/mise/shims:$PATH

USER node
WORKDIR /home/node
EXPOSE 3773

ENTRYPOINT ["/usr/local/bin/t3code-entrypoint"]
