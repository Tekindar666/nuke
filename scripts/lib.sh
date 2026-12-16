ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

compose_files() {
  ls "$ROOT"/services/*/compose.yaml "$ROOT"/apps/*/compose.yaml 2>/dev/null
}

# Prints "<volume name> <compose volume key> <project>" for each volume worth backing up.
backup_volumes() {
  docker compose -f "$1" config --format json | jq -r '
    .name as $p
    | (.volumes // {}) | to_entries[]
    | select(.value.labels["nuke.backup"] != "false")
    | "\(.value.name) \(.key) \($p)"'
}
