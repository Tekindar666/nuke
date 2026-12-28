# memory

Notes shared by Ed's coding agents on all his machines, served by dash at `/api/memory`. Agents read the index at the start of a task and open a note only when its line looks relevant. There is no web page: Ed doesn't read the notes, but agents save, change or delete one only after he has seen it and agreed. That rule is in the guide, the server can't check it.

## Design

- `Register(mux, store)` adds the routes. The package never imports dash's `main`.
- SQLite via `modernc.org/sqlite`, its own file. One `notes` table, created on startup. One open connection, so writes never hit "database is locked".
- A note has a name, a one-line description that says when it's useful, a `confirmed` date (when the content was last known to be true) and the text.
- A note is read and written as one plain markdown document: a header between `---` lines with `description` and `confirmed`, then the text. So an agent can GET it, edit it and PUT it back, or write one from a heredoc without JSON escaping. The header looks like YAML but isn't: each value is the rest of the line, taken literally. The text is kept byte for byte, including `---` lines.
- Bad input is rejected with a 400 that says what's wrong, never converted: unknown header fields, a future `confirmed`, names outside `a-z`, `0-9` and single `-`. `guide` is reserved, since `/api/memory/guide` is the guide.
- `confirmed` defaults to today in `TZ`, and "not in the future" uses the same day.
- Search (`?q=`) reads every note and matches in Go: SQLite's `LIKE` ignores case only for ASCII and gives `%` and `_` a special meaning. Fine for a small set of short notes.
- No history, no conflict handling: last write wins. Delete is a real delete.
- No login: it's tailnet only, like the projects API.
- `GET /api/memory/guide` returns a plain-text usage guide for agents (source: `api.txt`). Keep it complete and short; agents learn the API and the rules from it.

## Files

- `store.go`: schema, name rules, all queries, search
- `document.go`: reading and writing the note document, header rules
- `api.go`, `api.txt`: `Register`, handlers, the index and the agent guide
