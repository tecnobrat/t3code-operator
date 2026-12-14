#!/bin/bash
set -eu

if [ ! -e "$HOME/.bashrc" ]; then
  for f in .bashrc .profile; do
    [ -e "$HOME/$f" ] || cp "/etc/skel/$f" "$HOME/$f"
  done
  cat >>"$HOME/.bashrc" <<'EOF'
eval "$(mise activate bash)"
EOF
fi

/usr/local/bin/git-setup

set -- t3 serve --mode web --host 0.0.0.0 --port 3773 --no-browser --base-dir "$HOME/.t3"
if [[ ${T3CODE_TAILSCALE_SERVE:-} != true ]]; then
  exec "$@"
fi

# Registration policy applies to new logins. Never reuse a profile from a different policy.
tailnet=${T3CODE_TAILSCALE_REQUIRED_TAILNET:-}
state="$HOME/.local/share/tailscale/${tailnet:-unrestricted}"
(umask 077 && mkdir -p "$state")
tailscaled --tun=userspace-networking --statedir="$state" --no-logs-no-support \
  --outbound-http-proxy-listen=127.0.0.1:1055 &
daemon=$!
server=

shutdown() {
  if [[ -n ${server:-} ]]; then
    kill "$server" 2>/dev/null || true
    wait "$server" || true
  fi
  kill "$daemon" 2>/dev/null || true
  wait "$daemon" || true
}
trap shutdown EXIT
trap 'exit 0' TERM INT

# Wait for the local API and verify any required policy before offering a terminal for login.
for ((i=0; i<100; i++)); do
  kill -0 "$daemon"
  [[ -S /var/run/tailscale/tailscaled.sock ]] && break
  sleep 0.1
done
policy=$(tailscale syspolicy list --json)
if [[ -n $tailnet ]] && ! jq -e --arg id "required:$tailnet" '.Settings.Tailnet.Value == $id' <<<"$policy" >/dev/null; then
  echo "Tailscale did not load the required tailnet policy" >&2
  exit 1
fi

# Node needs the userspace proxy for outbound links to other T3 environments.
export HTTPS_PROXY=http://127.0.0.1:1055 NODE_USE_ENV_PROXY=1
export NO_PROXY="localhost,127.0.0.1,::1,.svc,.cluster.local${NO_PROXY:+,$NO_PROXY}"
"$@" &
server=$!
wait -n "$daemon" "$server"
