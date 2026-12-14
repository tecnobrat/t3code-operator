#!/bin/sh
set -eu

if [ -f /run/t3code-git/token ] || [ "${T3CODE_GIT_AUTH:-}" = token ]; then
  GH_TOKEN="$(cat /run/t3code-git/token)"
  if [ -z "$GH_TOKEN" ]; then
    echo "The mounted GitHub token is empty" >&2
    exit 1
  fi
  export GH_TOKEN
fi
exec /usr/local/lib/gh "$@"
