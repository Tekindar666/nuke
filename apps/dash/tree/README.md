# tree

Ed's learning roadmap, served by dash at `/tree`: a garden of colored ASCII trees, one per goal, standing side by side on a shared ground line. Each tree has its goal's name, `done/total` and a checklist of its topics, which opens as a floating panel when you click the name. Ticking a topic saves it and regrows that tree.

## Design

- `Register(mux, store, layout)` adds `GET /tree` and `POST /tree/{goal}/{topic}`. dash passes its page shell (`top`, `bottom`); the package clones it and parses its own templates on top. It never imports dash's `main` and serves no static files (styles live in dash's `static/style.css`, tree section).
- Data: one JSON file, `tree.json` in this folder, tracked in git. Ed or an agent edits it by hand; there's no UI to add, edit or remove goals or topics. Shape: `{"goals": [{"name": "...", "topics": [{"name": "...", "done": false, "link": "https://..."}]}]}`. `link` is optional: when set, the page shows a `↗` next to the topic that opens it in a new tab; when empty, it's left out of the file. Arrays keep the order stable. Unknown fields are dropped on the next toggle.
- dash reads the file on every request, so hand edits show up on refresh. Path from `TREE_PATH` (default `tree/tree.json`, for `go run .` from `apps/dash`). A missing or broken file shows an error on the page.
- Toggle: `POST /tree/{goal}/{topic}` with the goal's and topic's indexes in the path and the topic's name in the `name` form field. It flips `done`, saves, and returns that goal's plot fragment, which htmx swaps in (`outerHTML` on `.plot`). If the name doesn't match the topic at those indexes, the file changed since the page loaded: 409 with `HX-Refresh`, so htmx reloads the page. A save error returns an error fragment in place of the plot.
- Save: pretty-printed JSON (2-space indent, `&` and `<` kept as is, trailing newline), written to a temp file in the same folder and renamed over, keeping the file's mode. The repo copy is already in this format (a test checks it), so a toggle's `git diff` shows only the flipped `done`. Hand edits in another format get normalized on the next toggle. A mutex orders this process's writes; nothing else: last write wins.
- Renderer: `Plant(done, total)` returns the tree as lines of text, 32 columns wide, deterministic. 0 done is a seed (`o`). Otherwise `total` sets the size of the finished tree (grows up to 8 topics, then stays the same), and `done/total` sets how far it has grown: its size, the leaf (`&`) density and the number of branch pairs (`\ /`). Leaves come from a fixed per-cell hash, so trees look organic but never change for the same input. Big trees get a double trunk and roots.
- Colors: `Runs` splits a line into runs of leaf, wood and seed characters; the template wraps each in a `<span>`. Topic and goal names only ever go through `html/template`.
- Layout: a CSS grid of 36ch columns, each plot spanning two rows with `subgrid`, so trees bottom-align on one ground line (each plant's bottom border) while names and counts start level below. The page uses the full width.
- Panels: each checklist is hidden in a `<details name="goals">` whose `<summary>` is the goal's heading, so clicking a name opens it and closes any other (no JS). `done/total` sits after the `<details>`, always visible. The open checklist is `position: absolute` under the count, as wide as the column, over the trees below, so opening it moves nothing. A tick swaps the whole plot, so the panel closes after each tick.

## Files

- `plant.go`: `Plant`, the canvas, the hash, `Runs`
- `store.go`: plan types, `Store` (load, toggle, atomic save)
- `web.go`: `Register`, page and toggle handlers
- `templates/tree.html`: page, `plot` fragment, `plot-error`
- `tree.json`: the plan
