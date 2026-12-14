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

/usr/local/bin/git-setup

exec t3 serve --mode web --host 0.0.0.0 --port 3773 --no-browser --base-dir "$HOME/.t3"
