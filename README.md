# nuke

Everything that runs on the homelab machine.

```
apps/        my own code (source + Dockerfile + compose.yaml)
  bothoven/  Discord music bot
  dash/      personal dashboard   https://tekindar.tail14cac9.ts.net:10000
services/    other people's software, config only
  vaultwarden/  password manager   https://tekindar.tail14cac9.ts.net
  opengym/      gym tracker         https://tekindar.tail14cac9.ts.net:8443
  linkding/     bookmarks           https://tekindar.tail14cac9.ts.net:10001
  rex/          terminal server (host service, not Docker)
scripts/     backup, restore, tailscale
```

## Day to day

Each service is managed from its own folder:

```bash
cd services/vaultwarden
docker compose up -d        # start / apply changes
docker compose logs -f
docker compose pull && docker compose up -d   # update image
```

bothoven and dash are built locally:

```bash
cd apps/bothoven            # or apps/dash
docker compose up -d --build
```

dash joins openGym's Docker network, so start openGym first.

yt-dlp breaks when YouTube changes. To update it:
`uv lock --upgrade-package yt-dlp`, then rebuild.

Every container uses `restart: unless-stopped`, so they come back after a reboot or power outage.

## Secrets

`.env` files are gitignored. The real values are stored in Vaultwarden.
Each service with a `.env` has a `.env.example` listing the keys.

## Backup

Plug in the USB drive, then:

```bash
scripts/backup.sh /run/media/$USER/<drive>
```

Each service is stopped for a few seconds while its volumes are archived.
Volumes labelled `nuke.backup: "false"` are skipped (caches, re-downloadable data).
Archives contain secrets (vault keys, openGym session secret). Keep the drive safe.

## New machine

1. Install Arch, then `docker`, `docker-compose`, `tailscale`, `jq`, `git`.
   `sudo systemctl enable --now docker tailscaled`, add yourself to the `docker` group, `sudo tailscale up`.
   Name the machine `tekindar` in Tailscale (remove the old one first). Vaultwarden's `DOMAIN`
   and openGym's passkeys are tied to `tekindar.tail14cac9.ts.net`; a new name breaks passkey login.
2. Set up rex: see `services/rex/README.md`.
3. Clone this repo.
4. Put each `.env` back from Vaultwarden (use the Bitwarden app's offline copy; the server isn't up yet).
5. `scripts/restore.sh /run/media/$USER/<drive>/nuke-<date>`
   It only fills volumes that don't exist yet. It never overwrites.
6. Start each service: `docker compose up -d` in each folder (vaultwarden first, openGym before dash).
7. `scripts/tailscale-serve.sh`
