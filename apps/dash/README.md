# dash

Self-hosted personal dashboard backend in Go. Six pages: activity shows heatmaps (GitHub, LeetCode, OpenGym), server shows the host's resources, network, Docker containers and listening ports, projects is a backlog of Ed's project ideas with an API for agents (see `projects/README.md`), tree is Ed's learning roadmap drawn as a garden of ASCII trees, one per goal, with a checklist of its topics (see `tree/README.md`), screen time shows where Ed's time goes on his Mac and PC (see `screentime/README.md`, which also has the setup steps), and feed lists new items from YouTube, bilibili, Hacker News and blogs (see `feed/README.md`, which also explains how to add sources). It also serves an API without a page: memory, notes shared by Ed's coding agents (see `memory/README.md`). Progress is tracked in `roadmap.md`.

## Principles

- Lightweight: standard library first, no extra services (no Redis, no DB server).
- One binary serves the whole UI (htmx + `html/template`, no frontend build). Templates and static files are embedded with `go:embed`.
- Keep it in `package main`, split by feature into files. Exceptions: `projects/`, `tree/`, `screentime/`, `feed/` and `memory/` are their own agent-built packages.

## Design

- Every source returns the same shape: `Heatmap{Daily []Daily, Source, LastSync}`, `Daily{Date "YYYY-MM-DD", Activity int}`.
- Fetchers translate the source's API shape into `Heatmap`. Source-specific types stay in the fetcher's file.
- Fetchers may return sparse data (only active days, e.g. LeetCode). The renderer owns the date range and fills missing days with 0.
- Activity per source: GitHub contributions, LeetCode submissions, OpenGym minutes trained (workouts without times count as 1).
- `main` reads config from env and registers fetchers as closures in `map[string]func() (Heatmap, error)`.
- `GET /` renders the activity page (heatmaps only, centered). Each card loads itself with `hx-get` on load, so a slow source doesn't block the page.
- `GET /heatmap/{source}` and `POST /heatmap/{source}/refresh` return HTML fragments (no JSON API). They share one handler, configured with a max cache age (24h for GET, 10 min cooldown for refresh). Unknown source → 404, fetch error with no cache → 502 with an error fragment (htmx is configured to swap 4xx/5xx).
- Renderer builds the last 53 weeks (Sunday columns, ending today) and gives each day a level 0–4 by quartile of the active days (like GitHub), so one huge day doesn't wash out the rest. Each week starting a new month (by its Sunday) gets an abbreviated month label above it, skipped when fewer than 3 weeks are left before the next label or the end, so labels never overlap. CSS maps levels to colors per source. Fetchers and cache store raw counts only.
- Cache: lazy. Data stays in memory (mutex-guarded map) and is backed up to `cache.json` (gitignored). Refetch when older than max age. If the fetch fails, serve the stale data.
- Known gap: the cooldown uses `LastSync`, which only moves on success, so refreshes while a source is down still hit it.
- `GET /server` renders the server page: two columns on wide screens (Resources left; Network and Docker right), one column on narrow ones, then a full-width Listening ports table. Its fragments poll only while this page is open; the activity page doesn't poll.
- Docker card: `GET /docker` asks the Docker Engine API over the unix socket `/var/run/docker.sock` (`GET /containers/json?all=1`, standard library `net/http` with a unix dialer, no SDK) and returns a fragment: one row per container, name + status dot. It loads with `hx-get` on load and re-polls every 30s. No cache. Docker unreachable → 502 with a "Docker unavailable" fragment.
- Server status: `GET /server/usage` polls every 5s (CPU, GPU, RAM) and `GET /server/temps` every 5s (CPU, GPU and RAM temperatures, shown below disk), `GET /server/disk`, `GET /server/network` (internet, Tailscale IPv6 address) and `GET /server/ports` every 30s. CPU, GPU, RAM and disk rows have a thin usage bar (decorative, `aria-hidden`; the text value is the source of truth, and the GPU row keeps its "GPU awake" label on Intel). No history, no background loop: CPU and GPU keep only the previous counter reading to compute a percentage since the last poll (or over 250ms when that's older than a minute). Each row that can't be read shows "unavailable" with the reason in its tooltip; the fragment still returns 200.
- Server status sources (all passive reads of host data, no port scanning):
  - CPU: `/proc/stat`, RAM: `/proc/meminfo` (used = total − available; unavailable if either field is missing). Both are host-wide even inside a container.
  - GPU: amdgpu `gpu_busy_percent` (row "GPU"). Intel i915 has no utilization counter, so its row is labeled "GPU awake": the share of time outside the RC6 sleep state (`/sys/class/drm/card*/gt/gt0/rc6_residency_ms`), not how busy the GPU is. NVIDIA and others show unavailable.
  - Temperatures: hwmon sensors in `/sys/class/hwmon/hwmon*/`, matched by driver `name` and `temp*_label`. tekindar only (Intel MacBook): CPU is `coretemp` "Package id 0"; GPU is the Mac SMC's (`macsmc_hwmon`) `TCGC`, the graphics cores inside the CPU package, since i915 reports no temperature; RAM is the SMC's `TM0P`, a sensor near the memory, not the chips. Other machines show unavailable. No usage bar.
  - Disk: `statfs` on `DISK_PATH` (default `/`). In the container `/` is the overlay, so it reports the filesystem holding Docker's data root (the host root on tekindar).
  - Internet: TCP connect to `1.1.1.1:443`, then `8.8.8.8:443`; the connect time is the latency. Offline only if both fail.
  - Tailscale IPv6: an address indicator only, not a connection state. "assigned" when an interface named `tailscale*` has an address in `fd7a:115c:a1e0::/48` (from `if_inet6`), otherwise "none". It says nothing about reaching peers or the control server, and shows "none" on hosts with IPv6 off. No Tailscale socket or CLI.
  - Ports: listening TCP and unconnected UDP sockets from `tcp`, `udp`, `tcp6`, `udp6`, one row per port, protocol and binding, sorted by port number (UDP rows are tagged). Binding is Local (loopback only) or Network (any other address); its tooltip lists the bind addresses. Bound doesn't mean reachable: firewalls and NAT still apply.
  - Port services: from the Docker container list's published host bindings (`Ports` with a `PublicPort`). A row gets a container name only when every address it's bound on is published by that one container for the same port and protocol; no match or more than one container shows "—". Never guessed from well-known port numbers. If Docker is unreachable, every service is "—" with a note.
  - Ports table state: All/Local/Network filter pills with counts, the first 6 rows unless expanded ("Show all N" / "Show less"). The state is in the fragment's query (`?filter=local&expanded=1`), and the fragment swaps itself (`outerHTML`) and polls its own URL, so it survives refreshes without extra JS. `hx-sync` drops a poll while a click is in flight and lets a click replace a poll in flight.
  - Tailscale and ports read the host's network tables from `HOST_NET` (default `/proc/net`). A container has its own network namespace, so the image sets `HOST_NET=/host/net`, and the Tailscale row and ports table stay unavailable unless the host's tables are mounted there (see Deploy).
- Layout: `templates/layout.html` defines the page shell (`top`, `bottom`) with the header nav pills `activity | server | projects | tree | screen time | feed`, centered so they sit in the same spot on every page. `newLayout(section)` parses it with the active pill; dash parses its templates twice (`dashTemplates("activity")` for the activity page and all fragments, `dashTemplates("server")` for the server page), and `projects.Register` gets `newLayout("projects")`, `tree.Register` `newLayout("tree")`, `screentime.Register` `newLayout("screentime")` and `feed.Register` `newLayout("feed")`; each adds its own pages on top.
- Projects: `/projects` (list, `?status=` filter), `/projects/new`, `/projects/{slug}`, and the agent API under `/api` (`GET /api` is the guide). Data is SQLite at `DB_PATH`.
- Tree: `/tree` (the garden) and `POST /tree/{goal}/{topic}` (toggle a topic, returns that goal's fragment). Data is the git-tracked JSON file at `TREE_PATH`, read on every request and edited by hand; there's no UI to edit the plan.
- Screen time: `/screentime` (`?range=7d`, `?device=`) and `PUT /api/screentime/{device}/{day}`, which a collector on each machine calls every 5 minutes. Data is SQLite at `SCREENTIME_DB_PATH`.
- Feed: `/feed` (unread items, or read ones with `?view=read`; `?kind=`, `?after=`), `POST /feed/{id}/read` and `POST /feed/{id}/unread`. A background loop fetches the sources in the hand-edited JSON file at `FEED_SOURCES_PATH` every 30 minutes. Data is SQLite at `FEED_DB_PATH`.
- Memory: `/api/memory` (index, `?q=` search), `/api/memory/{name}` (read, save, delete a note) and `GET /api/memory/guide` (the guide). For agents only: no page, no nav pill. Data is SQLite at `MEMORY_DB_PATH`.
- `http.CrossOriginProtection` wraps the whole mux: there's no login, so it rejects cross-site browser writes. curl passes.
- Style: dark only, follows Ed's portfolio (`#111` background, `#292929` lines and pills). Activity uses an 880px column for the heatmaps, server 1040px; projects, screen time and feed pages keep 640px, tree uses the full width.
- Dot colors: green = running and healthy or no health check; yellow = restarting, paused, unhealthy, or health check starting; red = everything else (exited, dead, created). Health comes from the `Health` field in the container list, added in Engine API v1.52 (Docker 29). On older engines, unhealthy containers show green.

## Files

- `main.go`: env, fetchers map, routes, server
- `heatmap.go`: shared types + `handleHeatmap`
- `render.go`: templates, layout, grid building, levels, index page, embedded files
- `docker.go`: Docker socket client, container list, status colors, published port bindings, `handleDocker`
- `server.go`: server page, status readers (CPU, GPU, RAM, temperatures, disk, internet, Tailscale, ports), port filter and service matching, and their handlers
- `templates/`: `layout.html` (page shell + header), `index.html` (activity page), `heatmap.html` (card fragment + error), `docker.html` (container list fragment + error), `server.html` (server page + status and ports fragments)
- `static/`: `style.css`, `favicon.svg`, `htmx.min.js` (htmx 2.0.11, vendored)
- `cache.go`: in-memory cache with JSON file backup
- `graphql.go`: generic GraphQL request/response types (shared by GitHub and LeetCode)
- `github.go`: GitHub GraphQL fetcher
- `leetcode.go`: LeetCode GraphQL fetcher (unofficial API, no auth)
- `opengym.go`: OpenGym REST fetcher (`GET /api/token/data`, scoped `ogt_` token with `workouts: view`)
- `projects/`: projects page and agent API (own package, own templates and tests)
- `tree/`: tree page, its renderer and `tree.json`, the learning plan (own package, own templates and tests)
- `screentime/`: screen time page and API, plus the collector that runs on the Mac and PC (own package, own templates and tests)
- `feed/`: feed page, fetching, `config/` (the list of sources: `sources.json`, gitignored, and `sources.example.json`) and the YouTube import (own package, own templates and tests)
- `memory/`: shared notes API for agents (own package and tests, no templates)
- `Dockerfile`, `compose.yaml`: homelab deploy (see below)

## Run

```bash
go run .                                # from apps/dash, so .env is found
open http://localhost:8080
```

Env (`.env` / `.env.local`, gitignored): `GITHUB_TOKEN`, `GITHUB_NAME`, `LEETCODE_NAME`, `OPENGYM_URL`, `OPENGYM_TOKEN`, optional `PORT` (default 8080), optional `CACHE_PATH` (default `cache.json`), optional `DB_PATH` (projects SQLite, default `backlogger.db`, gitignored), optional `SCREENTIME_DB_PATH` (screen time SQLite, default `screentime.db`, gitignored), optional `FEED_DB_PATH` (feed SQLite, default `feed.db`, gitignored), optional `FEED_SOURCES_PATH` (feed sources, default `feed/config/sources.json`, gitignored), optional `MEMORY_DB_PATH` (memory SQLite, default `memory.db`, gitignored), optional `BILIBILI_SESSDATA` (bilibili login cookie, a secret, see `feed/README.md`), optional `TZ` (progress entry headings, and which day is today on the screen time page and for memory notes), optional `HOST_NET` (host `/proc/net` view, default `/proc/net`), optional `DISK_PATH` (default `/`), optional `TREE_PATH` (learning plan, default `tree/tree.json`), `DOCKER_GID`, `DASH_UID` and `DASH_GID` (compose only, see below). Locally the Docker card and port services use `/var/run/docker.sock` directly, so your user needs access to it (e.g. be in the `docker` group).

## Deploy (homelab)

```bash
docker compose up -d --build            # openGym must be running first
```

- Image: multi-stage build, static Go binary on `distroless/static` (nonroot, has CA certs and tzdata).
- Listens on `127.0.0.1:8100`. Reached only over Tailscale: `https://tekindar.tail14cac9.ts.net:10000` (`scripts/tailscale-serve.sh`).
- Cache lives in the `cache` volume at `/data/cache.json`, skipped by backups.
- The projects, screen time, feed and memory DBs live in the `db` volume at `/db/backlogger.db`, `/db/screentime.db`, `/db/feed.db` and `/db/memory.db`, backed up by `scripts/backup.sh`.
- Tree: `compose.yaml` bind-mounts the host folder `./tree` (this repo's `apps/dash/tree`) at `/tree` and sets `TREE_PATH=/tree/tree.json`. It mounts the directory, not the file: editors and git replace the file by rename, and a single-file mount would keep showing the old one. Toggles rewrite the file in the repo, so they show up as uncommitted changes on the homelab; Ed commits them by hand. The container can write the whole folder (the package's Go source too), but only ever writes `tree.json` and its temp file.
- Feed sources: `compose.yaml` bind-mounts `./feed/config` read-only at `/feed` and sets `FEED_SOURCES_PATH=/feed/sources.json`. The directory, not the file, for the same reason as the tree. The repo is public, so `sources.json` isn't in git: create it once with `cp feed/config/sources.example.json feed/config/sources.json`.
- User: the container runs as Ed's host user (`user: ${DASH_UID}:${DASH_GID}`), so it can replace `tree.json` and the file stays Ed's, editable in place by him and agents. Set both in `.env` (`id -u`, `id -g`; 1000 on tekindar); compose refuses to start without them. The same values are build args: the image creates `/data` and `/db` owned by that user, so new volumes are writable. Without the args the image keeps distroless nonroot (65532).
  - Existing volumes keep their old owner (65532 before the tree page). Before the first `up` with the new user, change their owner once, or the projects DB and cache become read-only: `docker run --rm -v dash_cache:/data -v dash_db:/db busybox chown -R 1000:1000 /data /db` (back up `dash_db` first).
- Agent API base URL: `http://127.0.0.1:8100` on the homelab machine, `https://tekindar.tail14cac9.ts.net:10000` elsewhere on the tailnet.
- Docker card and port services: `compose.yaml` mounts `/var/run/docker.sock` and adds the container to the host's docker group with `group_add: ${DOCKER_GID}`. The image is distroless nonroot, so it needs the numeric gid; it differs per machine (`getent group docker | cut -d: -f3`, 961 on tekindar). Set `DOCKER_GID` in `.env`; compose refuses to start without it.
- Security: access to the Docker socket is close to root on the host (anyone who can talk to it can start a privileged container). dash only reads the container list (names, states and published ports), and it's only reachable over Tailscale, never the public internet. Keep it that way.
- Server status: CPU, GPU, RAM, disk and internet work in the container without extra mounts (default bridge network, nonroot). Tailscale and ports need the host's network tables, so `compose.yaml` mounts PID 1's network directory read-only: `/proc/1/net:/host/net:ro` (the image sets `HOST_NET=/host/net`).
  - It gives no control (no sockets, no privileges, no host networking or PID namespace), but it exposes all of the host's network tables read-only: every socket with its addresses (including established connections), unix socket paths, routes and ARP. dash only reads `tcp`, `udp`, `tcp6`, `udp6` and `if_inet6`. Binding just those files fails: runc refuses per-file binds from `/proc/1/net` (`no such file or directory`).
  - The mount pins the host's network namespace when the container starts. Remove the line and recreate the container to turn it off; the Tailscale row and ports table then show unavailable.
- Server status portability: built and checked on a Linux host (tekindar, Docker 29, runc).
  - Every source is a Linux `/proc` or `/sys` file. On another OS (e.g. `go run` on macOS) they show unavailable; disk (`statfs`) and internet still work.
  - `/proc/1/net` must be the real host's PID 1. On Docker Desktop (macOS/Windows) it's the Linux VM's, so ports and the Tailscale address would describe the VM, not the computer, and CPU/RAM/disk would be the VM's too. Rootless Docker or user-namespace remapping may not be able to bind it; then `compose up` fails until the line is removed.
  - Socket addresses are decoded as little-endian (x86, arm64). On a big-endian host they'd be wrong.
  - The GPU row covers amdgpu and Intel i915 only. The temperature rows cover tekindar's sensors only.
- `compose.yaml` overrides `OPENGYM_URL` to `http://web` (openGym's nginx on the shared `opengym_default` network). Workaround until TEK-44.
