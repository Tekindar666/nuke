package feed

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

//go:embed templates/*.html
var templateFS embed.FS

const (
	pageSize = 50
	// With more failing sources than this, they're collapsed into one line.
	maxFailures = 2
)

var filters = []struct{ kind, label string }{
	{"", "all"},
	{kindYouTube, "youtube"},
	{kindBilibili, "bilibili"},
	{kindHackerNews, "hacker news"},
	{kindBlog, "blogs"},
}

// Register adds the page (GET /feed) and marking an item read or unread (POST /feed/{id}/read, /unread) to mux.
// layout must define "top" (called with the page title) and "bottom"; it is cloned, not changed.
func Register(mux *http.ServeMux, st *Store, layout *template.Template) {
	t := template.Must(layout.Clone())
	t = template.Must(t.ParseFS(templateFS, "templates/*.html"))
	h := &web{st: st, tmpl: t}
	mux.HandleFunc("GET /feed", h.page)
	mux.HandleFunc("POST /feed/{id}/read", h.mark(st.markRead))
	mux.HandleFunc("POST /feed/{id}/unread", h.mark(st.markUnread))
}

type web struct {
	st   *Store
	tmpl *template.Template
}

type pageView struct {
	Filters   []pill
	Views     []pill
	URL       string
	Refreshed *timeView
	FileError string
	// HasList is whether an earlier version of the sources file is in use.
	HasList  bool
	Failing  []failureView
	Collapse bool
	List     listView
	// Why the list is empty: "sources" (none of this kind), "waiting" (no refresh yet) or "items".
	Empty string
}

type pill struct {
	ID, Label, URL string
	Active         bool
}

type timeView struct {
	Ago, ISO, Local string
}

type failureView struct {
	Name, Reason string
	LastOK       *timeView
}

type listView struct {
	Read  bool
	Items []itemView
	// More is the URL of the next items, "" at the end.
	More string
}

type itemView struct {
	item
	Time timeView
	// CanPutBack is false once the item is too old for the unread view.
	CanPutBack bool
	// Focus is for the first item that "show more" adds, since the button that had the focus is gone.
	Focus bool
}

func (h *web) page(w http.ResponseWriter, r *http.Request) {
	kind, view := r.URL.Query().Get("kind"), r.URL.Query().Get("view")
	if view != "" && view != "read" {
		http.Error(w, "unknown view", http.StatusBadRequest)
		return
	}
	read := view == "read"
	v := pageView{
		URL: pageURL(kind, read, cursor{}),
		Views: []pill{
			{"feed-unread", "unread", pageURL(kind, false, cursor{}), !read},
			{"feed-read", "read", pageURL(kind, true, cursor{}), read},
		},
		List: listView{Read: read},
	}
	known := false
	for _, f := range filters {
		v.Filters = append(v.Filters, pill{"feed-" + f.kind, f.label, pageURL(f.kind, read, cursor{}), f.kind == kind})
		known = known || f.kind == kind
	}
	if !known {
		http.Error(w, "unknown kind", http.StatusBadRequest)
		return
	}
	after, ok := parseCursor(r.URL.Query().Get("after"))
	if !ok {
		http.Error(w, "invalid after", http.StatusBadRequest)
		return
	}

	now := h.st.now()
	items, err := h.st.items(kind, read, after, pageSize+1)
	if err != nil {
		h.fail(w, err)
		return
	}
	if len(items) > pageSize {
		items = items[:pageSize]
		last := items[pageSize-1]
		at := last.Published
		if read {
			at = last.ReadAt
		}
		v.List.More = pageURL(kind, read, cursor{at.Unix(), last.ID})
	}
	for _, it := range items {
		v.List.Items = append(v.List.Items, newItemView(it, now))
	}

	// htmx clicks only need a fragment; history restores need the whole page.
	fragment := r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true"
	// Going back must not show a stored page with items that have been read since.
	w.Header().Set("Cache-Control", "no-store")
	if fragment && after != (cursor{}) {
		if len(v.List.Items) > 0 {
			v.List.Items[0].Focus = true
		}
		h.render(w, "feed-items", v.List)
		return
	}

	sources, err := h.st.sources()
	if err != nil {
		h.fail(w, err)
		return
	}
	v.addSources(sources, kind, now)
	v.FileError = h.st.fileError()
	if fragment {
		h.render(w, "feed", v)
		return
	}
	h.render(w, "page", v)
}

func (v *pageView) addSources(sources []sourceStatus, kind string, now time.Time) {
	v.HasList = len(sources) > 0
	var refreshed time.Time
	num := 0
	for _, s := range sources {
		if s.CheckedAt.After(refreshed) {
			refreshed = s.CheckedAt
		}
		if kind != "" && s.Kind != kind {
			continue
		}
		num++
		if s.Error != "" {
			v.Failing = append(v.Failing, failureView{s.Name, s.Error, newTimeView(s.OKAt, now)})
		}
	}
	v.Refreshed = newTimeView(refreshed, now)
	v.Collapse = len(v.Failing) > maxFailures
	switch {
	case num == 0:
		v.Empty = "sources"
	case refreshed.IsZero():
		v.Empty = "waiting"
	default:
		v.Empty = "items"
	}
}

// mark answers with an out of band swap that takes the item off the page. A failed request swaps
// nothing, so the item stays.
func (h *web) mark(set func(id int64) (bool, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ok, err := set(id)
		if err != nil {
			h.fail(w, err)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		h.render(w, "feed-gone", id)
	}
}

func newItemView(it item, now time.Time) itemView {
	if strings.EqualFold(it.Author, it.Source) {
		it.Author = ""
	}
	return itemView{item: it, Time: *newTimeView(it.Published, now), CanPutBack: !it.Published.Before(now.Add(-keepItems))}
}

// newTimeView returns nil for a zero time.
func newTimeView(t, now time.Time) *timeView {
	if t.IsZero() {
		return nil
	}
	return &timeView{Ago: ago(now.Sub(t)), ISO: t.UTC().Format(time.RFC3339), Local: t.Local().Format("2006-01-02 15:04")}
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func pageURL(kind string, read bool, after cursor) string {
	q := url.Values{}
	if kind != "" {
		q.Set("kind", kind)
	}
	if read {
		q.Set("view", "read")
	}
	if after != (cursor{}) {
		q.Set("after", fmt.Sprintf("%d-%d", after.at, after.id))
	}
	if len(q) == 0 {
		return "/feed"
	}
	return "/feed?" + q.Encode()
}

func parseCursor(s string) (cursor, bool) {
	if s == "" {
		return cursor{}, true
	}
	at, id, _ := strings.Cut(s, "-")
	a, errA := strconv.ParseInt(at, 10, 64)
	i, errI := strconv.ParseInt(id, 10, 64)
	return cursor{a, i}, errA == nil && errI == nil && i > 0
}

func (h *web) fail(w http.ResponseWriter, err error) {
	log.Printf("feed: %v", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// render executes into a buffer first, so a template error can still become a 500.
func (h *web) render(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := h.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		h.fail(w, fmt.Errorf("render %s: %w", name, err))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}
