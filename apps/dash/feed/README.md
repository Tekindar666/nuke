# feed

New items from YouTube channels, bilibili, Hacker News and blogs in one list, at `/feed` in dash: title, author, source, age and a short summary. The list only has what's left to look at: clicking an item opens the original site in a new tab and takes it off the list, and ✕ takes it off without opening it, on every device.

The "read" view has the items opened or removed in the last 30 days, most recent first. "put back" makes one unread again.

- [Add a source](#add-a-source)
- [Import YouTube subscriptions](#import-youtube-subscriptions)
- [bilibili cookie](#bilibili-cookie)

## Add a source

The list is `config/sources.json`. The repo is public and the list shows what you follow, so it's gitignored. Create it once, from `apps/dash`:

```bash
cp feed/config/sources.example.json feed/config/sources.json
```

It's a JSON array with one entry per source, edited by hand. dash reads it at every refresh (every 30 minutes), so no restart is needed. To see a change right away, restart dash.

```json
[
  {"kind": "hackernews", "name": "Hacker News", "url": "https://hnrss.org/frontpage?points=100"},
  {"kind": "bilibili", "name": "bilibili"},
  {"kind": "youtube", "name": "Channel name", "url": "https://www.youtube.com/feeds/videos.xml?channel_id=ID"},
  {"kind": "blog", "name": "Blog name", "url": "https://example.com/feed.xml"}
]
```

- `youtube`: the channel ID starts with `UC`. On the channel's page: "...more" in the description, "Share channel", "Copy channel ID". For many channels, use the import below.
- `blog`: any RSS or Atom feed. If the blog doesn't link to it, search the page source for `application/rss+xml` or `application/atom+xml`.
- `hackernews`: a feed from [hnrss.org](https://hnrss.org). `points=100` is the minimum score.
- `bilibili`: no `url`, one entry at most. It covers everyone the account follows and needs the [cookie](#bilibili-cookie).

`name` is what the page shows and can be changed freely. A new `url` counts as a new source, so its items show up as unread. Items of a removed source are hidden.

If the file is invalid or missing, the page says so and the previous list stays in use, also after a restart: the last good list is also in `feed.db` (table `sources`), which is backed up. The file itself isn't.

## Import YouTube subscriptions

1. Open [takeout.google.com](https://takeout.google.com) with the account that has the subscriptions. Click "Deselect all", then tick "YouTube and YouTube Music".
2. Click "All YouTube data included", "Deselect all", tick only "subscriptions", then "OK".
3. "Next step", "Create export". Google emails a link to a zip; `subscriptions.csv` is in its subscriptions folder (names depend on the account's language).
4. From `apps/dash`:

   ```bash
   go run ./feed/import-youtube path/to/subscriptions.csv
   ```

   It prints how many channels it added. They're at the end of `feed/config/sources.json`, one per line.

Channels already in the file are skipped and the other entries stay as they are, so it can be run again later. It only adds: channels you unsubscribed from stay until you delete their line. `-sources` picks another file.

## bilibili cookie

dash reads the feed of followed accounts with your login cookie, `SESSDATA`. It works like a password for your bilibili account: don't share or commit it.

1. Log in on [bilibili.com](https://www.bilibili.com) in a browser.
2. Open the developer tools (F12): "Application" in Chrome, "Storage" in Firefox. Under "Cookies", pick `https://www.bilibili.com` and copy the value of `SESSDATA` as shown, with its `%2C` parts.
3. In `apps/dash/.env`, without quotes: `BILIBILI_SESSDATA=<value>`
4. Recreate the container: `docker compose up -d` (`docker compose restart` doesn't read `.env` again).

The cookie expires after some months, or when you log out in that browser. The page then says so: repeat the steps. "code -400" means the value isn't a complete cookie.

dash sends it only to `https://api.bilibili.com`, never follows a redirect with it, and never stores, logs or shows it.

## How it works

- `Refresh` fetches every source at start and every 30 minutes, 4 at a time, each with a 20 second timeout and a 5 MB limit. A 5xx is tried once more, since YouTube often sends one for a feed that works a moment later. A failing source keeps its items; the page shows the reason and when it last worked.
- SQLite in its own file at `FEED_DB_PATH`. `sources` is the last good list and each source's status, `items` the items, `seen` the IDs each feed has listed.
- An item is unique per source and feed ID (or link, without an ID). Seeing it again updates its text, but keeps its date and read state.
- Items are kept 30 days by date, and read ones also until 30 days after they were read. Without a date, or with one in the future, the time it was first seen counts. `seen` remembers IDs for a year after the feed stops listing them, so a deleted item doesn't come back as new.
- Feed content is untrusted: tags are stripped, entities decoded, lengths limited, and only http(s) links kept. An item without such a link is dropped.
- hnrss's "Article URL, Comments URL, Points" block is removed, so only text posts (Ask HN, Tell HN) have a summary.
- bilibili: one page of `x/polymer/web-dynamic/v1/feed/all?type=video` per refresh, an [unofficial API](https://github.com/pskdje/bilibili-API-collect/blob/main/docs/dynamic/all.md).
- Page: `GET /feed`, with `?kind=` for the source filter, `?view=read` for the read view and `?after=` for "show more" (50 at a time). `after` is the last item's date (or when it was read) and ID, so items that vanish in between don't shift the next page.
- `POST /feed/{id}/read` and `POST /feed/{id}/unread` answer with an out of band swap that deletes the item from the page. On a failure nothing is swapped and the item stays. For opening, the request sits on a wrapper around the link, so the link opens even when marking fails.
- Opened and removed are the same: `read_at` is set.
- When the last item on the page vanishes, CSS (`:only-child`) shows the empty text, or if there's more, an element that loads the next items.
- The page isn't kept in the browser's or htmx's history cache, so going back doesn't show items read since.

## Limitations

- More new bilibili videos than one page holds within 30 minutes, or while dash is off, are missed. The same goes for any feed.
- Shorts from `youtube` sources (`youtube.com/shorts/` links) are skipped. A channel's feed lists only its last 15 uploads, Shorts included, so many Shorts can push a video out before dash sees it.
- "Open in new tab" from the right-click menu doesn't mark an item read: the browser doesn't tell the page.
- An item published over 30 days ago has no "put back": the unread list doesn't go back that far.
- After an item vanishes nothing has the keyboard focus, but Tab continues with the next item.
- Text that looks like a tag is stripped from titles, e.g. `<int>` in "vector<int>", unless the feed encodes it as HTML text.
- The page doesn't update by itself; reload it.
- The bilibili API can change or block dash at any time.

## Files

- `sources.go`: the sources file; `import.go`, `import-youtube/`: the YouTube import
- `refresh.go`: the loop; `fetch.go`: RSS and Atom; `bilibili.go`: bilibili; `text.go`: plain text and links
- `store.go`: schema and queries
- `web.go`, `templates/feed.html`: `Register`, the page and its htmx fragments (styles are in dash's `static/style.css`, feed section)
