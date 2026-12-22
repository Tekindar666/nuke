# dash

Self-hosted personal dashboard backend in Go. Shows activity heatmaps (GitHub, LeetCode, OpenGym) and a sidebar with the status of every Docker container on the host. A second page, projects, is a backlog of Ed's project ideas with an API for agents (see `projects/README.md`). Progress is tracked in `roadmap.md`.

## Principles

- Lightweight: standard library first, no extra services (no Redis, no DB server).
- One binary serves the whole UI (htmx + `html/template`, no frontend build). Templates and static files are embedded with `go:embed`.
- Keep it in `package main`, split by feature into files. Exception: `projects/` is its own agent-built package.

## Design

- Every source returns the same shape: `Heatmap{Daily []Daily, Source, LastSync}`, `Daily{Date "YYYY-MM-DD", Activity int}`.
- Fetchers translate the source's API shape into `Heatmap`. Source-specific types stay in the fetcher's file.
- Fetchers may return sparse data (only active days, e.g. LeetCode). The renderer owns the date range and fills missing days with 0.
- Activity per source: GitHub contributions, LeetCode submissions, OpenGym minutes trained (workouts without times count as 1).
- `main` reads config from env and registers fetchers as closures in `map[string]func() (Heatmap, error)`.
- `GET /` renders the page shell. Each card loads itself with `hx-get` on load, so a slow source doesn't block the page.
- `GET /heatmap/{source}` and `POST /heatmap/{source}/refresh` return HTML fragments (no JSON API). They share one handler, configured with a max cache age (24h for GET, 10 min cooldown for refresh). Unknown source → 404, fetch error with no cache → 502 with an error fragment (htmx is configured to swap 4xx/5xx).
- Renderer builds the last 53 weeks (Sunday columns, ending today) and gives each day a level 0–4 by quartile of the active days (like GitHub), so one huge day doesn't wash out the rest. Each week starting a new month (by its Sunday) gets an abbreviated month label above it, skipped when fewer than 3 weeks are left before the next label or the end, so labels never overlap. CSS maps levels to colors per source. Fetchers and cache store raw counts only.
- Cache: lazy. Data stays in memory (mutex-guarded map) and is backed up to `cache.json` (gitignored). Refetch when older than max age. If the fetch fails, serve the stale data.
- Known gap: the cooldown uses `LastSync`, which only moves on success, so refreshes while a source is down still hit it.
- Docker sidebar: left of the cards (above them on narrow screens). `GET /docker` asks the Docker Engine API over the unix socket `/var/run/docker.sock` (`GET /containers/json?all=1`, standard library `net/http` with a unix dialer, no SDK) and returns a fragment: one row per container, name + status dot. It loads with `hx-get` on load and re-polls every 30s. No cache. Docker unreachable → 502 with a "Docker unavailable" fragment.
- Layout: `templates/layout.html` defines the page shell (`top`, `bottom`) with the header nav pills `dash | projects`, centered so they sit in the same spot on every page. `newLayout(section)` parses it with the active pill; dash's pages use `newLayout("dash")`, and `projects.Register` gets `newLayout("projects")` and adds its own pages on top.
- Projects: `/projects` (list, `?status=` filter), `/projects/new`, `/projects/{slug}`, and the agent API under `/api` (`GET /api` is the guide). Data is SQLite at `DB_PATH`.
- `http.CrossOriginProtection` wraps the whole mux: there's no login, so it rejects cross-site browser writes. curl passes.
- Style: dark only, follows Ed's portfolio (`#111` background, `#292929` lines and pills). Home uses a wider column for the heatmaps; projects pages keep 640px.
- Dot colors: green = running and healthy or no health check; yellow = restarting, paused, unhealthy, or health check starting; red = everything else (exited, dead, created). Health comes from the `Health` field in the container list, added in Engine API v1.52 (Docker 29). On older engines, unhealthy containers show green.

## Files

- `main.go`: env, fetchers map, routes, server
- `heatmap.go`: shared types + `handleHeatmap`
- `render.go`: templates, layout, grid building, levels, index page, embedded files
- `docker.go`: Docker socket client, container list, status colors, `handleDocker`
- `templates/`: `layout.html` (page shell + header), `index.html` (page), `heatmap.html` (card fragment + error), `docker.html` (sidebar fragment + error)
- `static/`: `style.css`, `favicon.svg`, `htmx.min.js` (htmx 2.0.11, vendored)
- `cache.go`: in-memory cache with JSON file backup
- `graphql.go`: generic GraphQL request/response types (shared by GitHub and LeetCode)
- `github.go`: GitHub GraphQL fetcher
- `leetcode.go`: LeetCode GraphQL fetcher (unofficial API, no auth)
- `opengym.go`: OpenGym REST fetcher (`GET /api/token/data`, scoped `ogt_` token with `workouts: view`)
- `projects/`: projects page and agent API (own package, own templates and tests)
- `Dockerfile`, `compose.yaml`: homelab deploy (see below)

## Run

```bash
go run .                                # from apps/dash, so .env is found
open http://localhost:8080
```

Env (`.env` / `.env.local`, gitignored): `GITHUB_TOKEN`, `GITHUB_NAME`, `LEETCODE_NAME`, `OPENGYM_URL`, `OPENGYM_TOKEN`, optional `PORT` (default 8080), optional `CACHE_PATH` (default `cache.json`), optional `DB_PATH` (projects SQLite, default `backlogger.db`, gitignored), optional `TZ` (progress entry headings), `DOCKER_GID` (compose only, see below). Locally the sidebar uses `/var/run/docker.sock` directly, so your user needs access to it (e.g. be in the `docker` group).

## Deploy (homelab)

```bash
docker compose up -d --build            # openGym must be running first
```

- Image: multi-stage build, static Go binary on `distroless/static` (nonroot, has CA certs and tzdata).
- Listens on `127.0.0.1:8100`. Reached only over Tailscale: `https://tekindar.tail14cac9.ts.net:10000` (`scripts/tailscale-serve.sh`).
- Cache lives in the `cache` volume at `/data/cache.json`, skipped by backups.
- Projects DB lives in the `db` volume at `/db/backlogger.db`, backed up by `scripts/backup.sh`.
- Agent API base URL: `http://127.0.0.1:8100` on the homelab machine, `https://tekindar.tail14cac9.ts.net:10000` elsewhere on the tailnet.
- Docker sidebar: `compose.yaml` mounts `/var/run/docker.sock` and adds the container to the host's docker group with `group_add: ${DOCKER_GID}`. The image is distroless nonroot, so it needs the numeric gid; it differs per machine (`getent group docker | cut -d: -f3`, 961 on tekindar). Set `DOCKER_GID` in `.env`; compose refuses to start without it.
- Security: access to the Docker socket is close to root on the host (anyone who can talk to it can start a privileged container). dash only reads the container list, and it's only reachable over Tailscale, never the public internet. Keep it that way.
- `compose.yaml` overrides `OPENGYM_URL` to `http://web` (openGym's nginx on the shared `opengym_default` network). Workaround until TEK-44.
