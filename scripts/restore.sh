#!/usr/bin/env bash
# Usage: scripts/restore.sh <backup-dir>
# For a fresh machine. Only fills volumes that don't exist yet; it never overwrites data.
# Put each service's .env in place first, and run this before starting the services.
set -euo pipefail
source "$(dirname "$0")/lib.sh"

src=${1:?usage: restore.sh <backup-dir>}

for f in $(compose_files); do
  if ! vols=$(backup_volumes "$f" 2>/dev/null); then
    echo "skip $f: compose config failed (missing .env?)" >&2
    continue
  fi

  while read -r name key project; do
    [ -z "$name" ] && continue
    archive="$src/$name.tar.gz"
    if [ ! -f "$archive" ]; then
      echo "skip $name: no archive in $src" >&2
      continue
    fi
    if docker volume inspect "$name" >/dev/null 2>&1; then
      echo "skip $name: volume already exists, not overwriting" >&2
      continue
    fi
    echo "restoring $name"
    docker volume create \
      --label com.docker.compose.project="$project" \
      --label com.docker.compose.volume="$key" \
      "$name" >/dev/null
    docker run --rm -v "$name":/dst -v "$(cd "$src" && pwd)":/in:ro alpine \
      tar xzf "/in/$name.tar.gz" -C /dst
  done <<<"$vols"
done
