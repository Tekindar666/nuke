# projects

Backlog of Ed's project ideas, served by dash at `/projects` (web UI) and `/api` (agent API). Each project has two markdown docs:

- **brief**: Ed's plan (description, features, roadmap, goals). Edited in the web UI. Agents can read and replace it through the API.
- **progress**: written by agents only, through the API. Not shown anywhere in the web UI.

Ed splits work between himself and agents in the brief's text. The app does no task tracking.

## Design

- `Register(mux, store, layout)` adds the routes. dash passes its page shell (`top` with the header, `bottom`); the package clones it and parses its own templates on top. It never imports dash's `main` and serves no static files (dash owns `/static/`, styles live in dash's `static/style.css`).
- SQLite via `modernc.org/sqlite` (pure Go, so the image builds with CGO off). One `projects` table, created on startup. One open connection, so writes never hit "database is locked".
- `slug` is the primary key, made from the name at creation (lowercase, runs of other characters become `-`). It never changes, even on rename. A duplicate slug is a 409. `new` is reserved (400), since `/projects/new` is the form.
- `updated_at` (unix ms) moves on every change, including agent progress writes. The list is sorted by it, newest first.
- No history, no conflict handling: last write wins. Delete is a real delete.
- Progress append is one `UPDATE` statement, so concurrent appends don't drop entries. The server adds a `## YYYY-MM-DD HH:MM` heading in `TZ`.
- Markdown is rendered with goldmark (GFM) on default settings, so raw HTML and `javascript:` links in a brief are not rendered.
- The UI swaps fragments with htmx: the status filter swaps `#projects`, the brief and the name/status/repo block each swap between view and edit forms. Saving either also updates `#updated` out of band.
- "all" in the UI means every status except `archived`. The API list without `?status=` returns everything.
- No login: it's tailnet only. dash wraps the whole mux in `http.CrossOriginProtection`, which rejects cross-site browser writes; curl sends no `Origin`/`Sec-Fetch-Site` headers and passes.
- `GET /api` returns a plain-text usage guide for agents (source: `api.txt`). Keep it complete and short; agents learn the API from it.

## Files

- `store.go`: schema, validation, slugs, all queries
- `api.go`, `api.txt`: JSON/markdown API and the agent guide
- `web.go`: `Register`, web UI handlers, markdown, template helpers
- `templates/`: `index.html` (list + filter), `new.html`, `project.html` (page + view/edit fragments)
