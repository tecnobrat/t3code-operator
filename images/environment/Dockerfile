ARG T3CODE_CHANNEL=latest

FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS admin-builder

WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY cmd/admin/ cmd/admin/
COPY internal/admin/ internal/admin/
COPY internal/ui/ internal/ui/
ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod \
  --mount=type=cache,target=/root/.cache/go-build \
  CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -ldflags="-s -w" -o /out/t3code-admin ./cmd/admin

FROM node:26.14.0-trixie-slim@sha256:0266f6c9d930c7e62881a56f737231ea23fc02b0e96703da0784a09032f71389 AS base

# renovate: datasource=npm depName=@anthropic-ai/claude-code
ARG CLAUDE_CODE_VERSION=2.1.337
# renovate: datasource=npm depName=@openai/codex
ARG CODEX_VERSION=0.174.0
# Agent CLIs are proprietary, so the image only pins them; the entrypoint installs them into the home volume.
ENV T3CODE_AGENT_PACKAGES="@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION} @openai/codex@${CODEX_VERSION}"
# renovate: datasource=github-releases depName=jdx/mise
ARG MISE_VERSION=2026.12.5
# renovate: datasource=github-releases depName=cli/cli
ARG GH_VERSION=2.106.1

RUN apt-get update \
  && apt-get install -y --no-install-recommends \
    build-essential ca-certificates curl git jq less openssh-client procps unzip vim-tiny xz-utils \
  && rm -rf /var/lib/apt/lists/*

ARG TARGETARCH
RUN set -eux; \
  archive="gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz"; \
  base="https://github.com/cli/cli/releases/download/v${GH_VERSION}"; \
  cd /tmp; \
  curl -fsSLO --retry 5 --retry-all-errors "${base}/${archive}"; \
  curl -fsSLO --retry 5 --retry-all-errors "${base}/gh_${GH_VERSION}_checksums.txt"; \
  grep " ${archive}\$" "gh_${GH_VERSION}_checksums.txt" | sha256sum -c -; \
  tar -xzf "${archive}" -C /usr/local --strip-components=1 "gh_${GH_VERSION}_linux_${TARGETARCH}/bin/gh"; \
  rm -f "${archive}" "gh_${GH_VERSION}_checksums.txt"; \
  gh --version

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
ARG T3CODE_LATEST_VERSION=0.1.15
ENV T3CODE_VERSION=${T3CODE_LATEST_VERSION}

FROM base AS channel-nightly
# renovate: datasource=github-releases depName=pingdotgg/t3code
ARG T3CODE_NIGHTLY_VERSION=0.1.16-nightly.20261208.5905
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

COPY --from=admin-builder /out/t3code-admin /usr/local/bin/t3code-admin

ENV HOME=/home/node \
  PATH=/home/node/.local/bin:/home/node/.local/share/t3code/agents/bin:/home/node/.local/share/mise/shims:$PATH

USER node
WORKDIR /home/node
EXPOSE 3773

ENTRYPOINT ["/usr/local/bin/t3code-entrypoint"]
