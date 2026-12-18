# dash

Self-hosted personal dashboard backend in Go. Shows activity heatmaps (GitHub, LeetCode, OpenGym), later service monitors. Progress is tracked in `roadmap.md`.

## Principles

- Lightweight: standard library first, no extra services (no Redis, no DB server).
- One binary serves both the API and the UI (htmx + `html/template`, no frontend build).
- Keep it in `package main`, split by feature into files.

## Design

- Every source returns the same shape: `Heatmap{Daily []Daily, Source, LastSync}`, `Daily{Date "YYYY-MM-DD", Activity int}`.
- Fetchers translate the source's API shape into `Heatmap`. Source-specific types stay in the fetcher's file.
- Fetchers may return sparse data (only active days, e.g. LeetCode). The renderer owns the date range and fills missing days with 0.
- Activity per source: GitHub contributions, LeetCode submissions, OpenGym minutes trained (workouts without times count as 1).
- `main` reads config from env and registers fetchers as closures in `map[string]func() (Heatmap, error)`.
- One route, `GET /heatmap/{source}`, looks up the fetcher. Unknown source → 404, fetch error → 502 (log details, generic message to client).
- Renderer turns counts into color levels. Fetchers and cache store raw counts only.
- Cache (planned): lazy. Data stays in memory and is backed up to a JSON file. Refetch when stale. If the fetch fails, serve the stale data.

## Files

- `main.go`: env, fetchers map, routes, server
- `heatmap.go`: shared types + `handleHeatmap`
- `graphql.go`: generic GraphQL request/response types (shared by GitHub and LeetCode)
- `github.go`: GitHub GraphQL fetcher
- `leetcode.go`: LeetCode GraphQL fetcher (unofficial API, no auth)
- `opengym.go`: OpenGym REST fetcher (`GET /api/token/data`, scoped `ogt_` token with `workouts: view`)

## Run

```bash
go run .                                # from apps/dash, so .env is found
curl localhost:8080/heatmap/github
```

Env (`.env` / `.env.local`, gitignored): `GITHUB_TOKEN`, `GITHUB_NAME`, `LEETCODE_NAME`, `OPENGYM_URL`, `OPENGYM_TOKEN`, optional `PORT` (default 8080).
