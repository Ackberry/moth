#!/bin/sh
# Start Moth on a Fly Sprite. Keep this next to the binary and moth.env.
set -eu
cd "$(dirname "$0")"
if [ -f ./moth.env ]; then
  set -a
  # shellcheck disable=SC1091
  . ./moth.env
  set +a
fi
exec ./moth
