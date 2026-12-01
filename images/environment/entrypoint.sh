#!/bin/sh
set -eu

if [ ! -e "$HOME/.bashrc" ]; then
  for f in .bashrc .profile; do
    [ -e "$HOME/$f" ] || cp "/etc/skel/$f" "$HOME/$f"
  done
  cat >>"$HOME/.bashrc" <<'EOF'
eval "$(mise activate bash)"
EOF
fi

# Installs T3CODE_AGENT_PACKAGES (npm specs) into the home volume once per distinct list, so restarts reuse them and
# a new pin in the image upgrades them. It runs in the background so a slow registry never delays T3 Code, and a
# failed install retries on the next start.
install_agents() {
  [ -n "${T3CODE_AGENT_PACKAGES:-}" ] || return 0
  prefix="$HOME/.local/share/t3code/agents"
  stamp="$prefix/.installed"
  if [ -f "$stamp" ] && [ "$(cat "$stamp")" = "$T3CODE_AGENT_PACKAGES" ]; then
    return 0
  fi
  echo "installing agent CLIs: $T3CODE_AGENT_PACKAGES" >&2
  # shellcheck disable=SC2086 # the list is intentionally split into separate package specs
  if npm install --global --prefix "$prefix" --no-fund --no-audit --no-update-notifier --loglevel=error $T3CODE_AGENT_PACKAGES; then
    printf '%s' "$T3CODE_AGENT_PACKAGES" >"$stamp"
  else
    echo "warning: agent CLI install failed; retrying on next start" >&2
  fi
}
install_agents &

exec t3 serve --mode web --host 0.0.0.0 --port 3773 --no-browser --base-dir "$HOME/.t3"
