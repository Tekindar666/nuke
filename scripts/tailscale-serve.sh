#!/usr/bin/env bash
# Maps tailnet HTTPS ports to the local service ports. Keep in sync with each compose.yaml.
set -euo pipefail

sudo tailscale serve --bg --https=443 http://127.0.0.1:8080   # vaultwarden
sudo tailscale serve --bg --https=8443 http://127.0.0.1:8090  # opengym
sudo tailscale serve --bg --https=10000 http://127.0.0.1:8100 # dash
sudo tailscale serve --bg --https=10001 http://127.0.0.1:8110 # linkding
tailscale serve status
