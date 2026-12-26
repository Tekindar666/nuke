#!/usr/bin/env bash
# Usage: scripts/backup-meju.sh <destination-dir>
# Exports meju's production Convex data to a ZIP and keeps the newest 30 in the destination.
# Set MEJU_BACKEND if the meju-backend checkout is not in the default place.
set -euo pipefail

dest=${1:?usage: backup-meju.sh <destination-dir>}
backend=${MEJU_BACKEND:-$HOME/projects/tekindar/packages/meju-backend}
keep=30

# umask rather than chmod: it keeps files private and is harmless on FAT/exFAT.
umask 077
mkdir -p -- "$dest"
dest=$(realpath -- "$dest")

tmp=$(mktemp -d "$dest/partial-meju-XXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
zip="$tmp/export.zip"

(cd "$backend" && pnpm exec convex export --prod --path "$zip")

# unzip mistakes Convex's valid ZIPs for zip bombs ("overlapped components"). CRC checks still run.
export UNZIP_DISABLE_ZIPBOMB_DETECTION=TRUE
unzip -tq "$zip"
# grep -c reads all input; grep -q would stop early and fail unzip with SIGPIPE.
if ! unzip -p "$zip" recipes/documents.jsonl | grep -c '^{' >/dev/null; then
  echo "export has no recipes, not keeping it" >&2
  exit 1
fi

# Flush to disk before the file gets its final name, in case the drive is pulled out.
sync "$zip"
out="$dest/meju-$(date +%Y%m%d-%H%M%S).zip"
mv -T --update=none-fail -- "$zip" "$out"

find "$dest" -maxdepth 1 -type f -regextype posix-extended \
  -regex '.*/meju-[0-9]{8}-[0-9]{6}\.zip' -print0 |
  sort -z | head -z -n "-$keep" | xargs -0r rm -f --

echo "backup written to $out"
ls -lh "$out"
