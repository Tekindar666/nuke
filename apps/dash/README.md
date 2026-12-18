# dash

Self-hosted personal dashboard backend in Go. Shows activity heatmaps (GitHub, LeetCode, OpenGym), later service monitors. Progress is tracked in `roadmap.md`.

## Principles

- Lightweight: standard library first, no extra services (no Redis, no DB server).
- One binary serves the whole UI (htmx + `html/template`, no frontend build). Templates and static files are embedded with `go:embed`.
- Keep it in `package main`, split by feature into files.

## Design

- Every source returns the same shape: `Heatmap{Daily []Daily, Source, LastSync}`, `Daily{Date "YYYY-MM-DD", Activity int}`.
- Fetchers translate the source's API shape into `Heatmap`. Source-specific types stay in the fetcher's file.
- Fetchers may return sparse data (only active days, e.g. LeetCode). The renderer owns the date range and fills missing days with 0.
- Activity per source: GitHub contributions, LeetCode submissions, OpenGym minutes trained (workouts without times count as 1).
- `main` reads config from env and registers fetchers as closures in `map[string]func() (Heatmap, error)`.
- `GET /` renders the page shell. Each card loads itself with `hx-get` on load, so a slow source doesn't block the page.
- `GET /heatmap/{source}` and `POST /heatmap/{source}/refresh` return HTML fragments (no JSON API). They share one handler, configured with a max cache age (24h for GET, 10 min cooldown for refresh). Unknown source → 404, fetch error with no cache → 502 with an error fragment (htmx is configured to swap 4xx/5xx).
- Renderer builds the last 53 weeks (Sunday columns, ending today) and gives each day a level 0–4 by quartile of the active days (like GitHub), so one huge day doesn't wash out the rest. CSS maps levels to colors per source. Fetchers and cache store raw counts only.
- Cache: lazy. Data stays in memory (mutex-guarded map) and is backed up to `cache.json` (gitignored). Refetch when older than max age. If the fetch fails, serve the stale data.
- Known gap: the cooldown uses `LastSync`, which only moves on success, so refreshes while a source is down still hit it.

## Files

- `main.go`: env, fetchers map, routes, server
- `heatmap.go`: shared types + `handleHeatmap`
- `render.go`: templates, grid building, levels, index page, embedded files
- `templates/`: `index.html` (page), `heatmap.html` (card fragment + error)
- `static/`: `style.css`, `htmx.min.js` (htmx 2.0.11, vendored)
- `cache.go`: in-memory cache with JSON file backup
- `graphql.go`: generic GraphQL request/response types (shared by GitHub and LeetCode)
- `github.go`: GitHub GraphQL fetcher
- `leetcode.go`: LeetCode GraphQL fetcher (unofficial API, no auth)
- `opengym.go`: OpenGym REST fetcher (`GET /api/token/data`, scoped `ogt_` token with `workouts: view`)
- `Dockerfile`, `compose.yaml`: homelab deploy (see below)

## Run

```bash
go run .                                # from apps/dash, so .env is found
open http://localhost:8080
```

Env (`.env` / `.env.local`, gitignored): `GITHUB_TOKEN`, `GITHUB_NAME`, `LEETCODE_NAME`, `OPENGYM_URL`, `OPENGYM_TOKEN`, optional `PORT` (default 8080), optional `CACHE_PATH` (default `cache.json`).

## Deploy (homelab)

```bash
docker compose up -d --build            # openGym must be running first
```

- Image: multi-stage build, static Go binary on `distroless/static` (nonroot, has CA certs and tzdata).
- Listens on `127.0.0.1:8100`. Reached only over Tailscale: `https://tekindar.tail14cac9.ts.net:10000` (`scripts/tailscale-serve.sh`).
- Cache lives in the `cache` volume at `/data/cache.json`, skipped by backups.
- `compose.yaml` overrides `OPENGYM_URL` to `http://web` (openGym's nginx on the shared `opengym_default` network). Workaround until TEK-44.
