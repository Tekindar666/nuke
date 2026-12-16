#!/usr/bin/env bash
# Usage: scripts/backup.sh <destination-dir>
# Stops each service that has data, archives its volumes, then starts it again.
set -euo pipefail
source "$(dirname "$0")/lib.sh"

dest=${1:?usage: backup.sh <destination-dir>}
out="$dest/nuke-$(date +%Y%m%d-%H%M%S)"
mkdir -p "$out"
chmod 700 "$out"

stopped=""
trap '[ -n "$stopped" ] && docker compose -f "$stopped" start' EXIT

for f in $(compose_files); do
  vols=$(backup_volumes "$f")
  [ -z "$vols" ] && continue

  if [ -n "$(docker compose -f "$f" ps -q)" ]; then
    docker compose -f "$f" stop
    stopped=$f
  fi

  while read -r name _ _; do
    if ! docker volume inspect "$name" >/dev/null 2>&1; then
      echo "skip $name: volume does not exist" >&2
      continue
    fi
    echo "backing up $name"
    docker run --rm -v "$name":/src:ro -v "$out":/out alpine \
      sh -c "tar czf /out/$name.tar.gz -C /src . && chown $(id -u):$(id -g) /out/$name.tar.gz && chmod 600 /out/$name.tar.gz"
  done <<<"$vols"

  if [ -n "$stopped" ]; then
    docker compose -f "$f" start
    stopped=""
  fi
done

echo "backup written to $out"
ls -lh "$out"
