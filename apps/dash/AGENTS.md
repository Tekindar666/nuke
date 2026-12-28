# dash agent notes

Read `README.md` for what this is and how it's designed, and `roadmap.md` for progress.

## How to work here

- Ed is learning Go. Default: Ed writes the code; explain, hint, and review.
- Only implement when asked. The LeetCode fetcher is delegated to the agent.
- Exception: `projects/`, `tree/`, `screentime/`, `feed/` and `memory/` are agent-built. Agents may implement there directly when asked. Read that folder's `README.md` first. Changes outside them (wiring in `main.go`, `templates/layout.html`, `static/style.css`) follow the rule above.
- Follow the principles and design in `README.md`. Ask before adding dependencies or new packages/folders.
- No `types/`, `utils/`, `models/` folders. Group by feature.
- Update `README.md` when a design decision changes.

## projects/

- `package projects`, one file per feature. It must not import dash's `main` package and serves no static files.
- Dependencies: standard library, `modernc.org/sqlite`, `github.com/yuin/goldmark`. Ask before adding more.
- No JS besides htmx, no CSS framework. Styles live in dash's `static/style.css` (projects section).
- The progress doc never appears in the web UI.
- When an endpoint changes, update `projects/api.txt` (the `GET /api` guide) and the tests.

## tree/

- `package tree`, same rules as `projects/`: no import of dash's `main`, no static files, no JS besides htmx, styles in dash's `static/style.css` (tree section). Standard library only.
- `tree.json` is Ed's real plan, tracked in git. Don't toggle it for testing; copy it to a temp dir and point `TREE_PATH` there.

## screentime/

- `package screentime`, same rules as `projects/`: no import of dash's `main`, no static files, no JS besides htmx, styles in dash's `static/style.css` (screen time section). Dependencies: standard library, `modernc.org/sqlite`.
- `collector/` is a separate program for the Mac and PC: standard library only, must build with CGO off for darwin and windows. Window titles, full URLs and paths must never be sent or logged.

## feed/

- `package feed`, same rules as `projects/`: no import of dash's `main`, no static files, no JS besides htmx, styles in dash's `static/style.css` (feed section). Dependencies: standard library, `modernc.org/sqlite`, `github.com/mmcdole/gofeed`, `golang.org/x/net/html`.
- `BILIBILI_SESSDATA` is a login secret: never log, show or store it, or put it in an error. Send it only to `https://api.bilibili.com`, without following redirects.
- `config/sources.json` is Ed's real list. The repo is public, so it's gitignored: never commit it or copy its entries into the example, docs or tests. For testing, copy `config/sources.example.json` to a temp dir and point `FEED_SOURCES_PATH` there.

## memory/

- `package memory`, no import of dash's `main`. An API for agents only: no web page, nav pill, CSS or JS. Dependencies: standard library, `modernc.org/sqlite`.
- Notes live only in the database, never in git.
- When an endpoint or a rule changes, update `memory/api.txt` (the `GET /api/memory/guide` guide) and the tests.

## Checks

```bash
gofmt -l . && go vet ./... && go test ./...
docker build -t dash:test .   # remove the image afterwards
```

Run the server from `apps/dash` so `.env` is found. Fetching from GitHub can take ~25s. Use throwaway DBs, a throwaway tree and throwaway feed sources for manual runs: `T=$(mktemp -d); cp tree/tree.json $T/; cp feed/config/sources.example.json $T/sources.json; PORT=18100 DB_PATH=$T/t.db SCREENTIME_DB_PATH=$T/s.db FEED_DB_PATH=$T/f.db MEMORY_DB_PATH=$T/m.db FEED_SOURCES_PATH=$T/sources.json TREE_PATH=$T/tree.json go run .`
