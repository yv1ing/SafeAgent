#!/bin/bash
# Debian bookworm ships fd 8.6, which rejects the --no-require-git flag used by Pi's find tool. The
# flag only changes .gitignore handling outside a git repository; the lab workspace is not a git
# checkout, so dropping it preserves the behavior the tool needs here.
args=()
for arg in "$@"; do
  [[ $arg == --no-require-git ]] || args+=("$arg")
done
exec /usr/bin/fdfind "${args[@]}"
