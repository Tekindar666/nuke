package screentime

import (
	"bytes"
	"cmp"
	"embed"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"slices"
	"time"
)

//go:embed templates/*.html
var templateFS embed.FS

const (
	maxDetails = 5
	// The collector sends every 5 minutes, so this is three missed runs.
	staleAfter = 15 * time.Minute
)

// Register adds the page (GET /screentime) and the collectors' API (PUT /api/screentime/{device}/{day}).
// layout must define "top" (called with the page title) and "bottom"; it is cloned, not changed.
func Register(mux *http.ServeMux, st *Store, layout *template.Template) {
	t := template.Must(layout.Clone())
	t = template.Must(t.ParseFS(templateFS, "templates/*.html"))
	h := &web{st: st, tmpl: t}
	mux.HandleFunc("GET /screentime", h.page)
	mux.HandleFunc("PUT /api/screentime/{device}/{day}", h.put)
}

type web struct {
	st   *Store
	tmpl *template.Template
}

type pageView struct {
	Ranges  []pill
	Filters []pill
	Devices []deviceView
	Period  string
	Total   string
	Days    []barView
	Apps    []appView
}

type pill struct {
	Label  string
	URL    string
	Active bool
}

type deviceView struct {
	Name, Ago, Time string
	Stale           bool
}

// barView is a labelled duration. Percent is its length relative to the longest one in the list.
type barView struct {
	Label, Duration string
	Percent         float64
}

type appView struct {
	barView
	Details []barView
}

func (h *web) page(w http.ResponseWriter, r *http.Request) {
	rng, device := r.URL.Query().Get("range"), r.URL.Query().Get("device")
	devices, err := h.st.devices()
	if err != nil {
		h.fail(w, err)
		return
	}
	numDays, period := 1, "today"
	switch rng {
	case "":
	case "7d":
		numDays, period = 7, "in the last 7 days"
	default:
		http.Error(w, "range must be 7d or left out", http.StatusBadRequest)
		return
	}
	if device != "" && !slices.ContainsFunc(devices, func(d Device) bool { return d.Name == device }) {
		http.Error(w, "unknown device", http.StatusNotFound)
		return
	}

	now := h.st.now()
	days := lastDays(now, numDays)
	rows, err := h.st.usage(days[0].Format(time.DateOnly), days[numDays-1].Format(time.DateOnly), device)
	if err != nil {
		h.fail(w, err)
		return
	}

	v := pageView{Period: period, Apps: apps(rows)}
	v.Ranges = []pill{
		{"today", pageURL("", device), rng == ""},
		{"7 days", pageURL("7d", device), rng == "7d"},
	}
	v.Filters = []pill{{"all devices", pageURL(rng, ""), device == ""}}
	for _, d := range devices {
		v.Filters = append(v.Filters, pill{d.Name, pageURL(rng, d.Name), device == d.Name})
		v.Devices = append(v.Devices, deviceView{
			Name:  d.Name,
			Ago:   ago(now.Sub(d.SentAt)),
			Time:  d.SentAt.Format("2006-01-02 15:04"),
			Stale: now.Sub(d.SentAt) > staleAfter,
		})
	}
	total := 0.0
	for _, r := range rows {
		total += r.Seconds
	}
	v.Total = duration(total)
	if numDays > 1 {
		v.Days = perDay(days, rows)
	}

	name := "page"
	// htmx filter clicks only need the fragment; history restores need the whole page.
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true" {
		name = "screentime"
	}
	w.Header().Set("Vary", "HX-Request")
	h.render(w, name, v)
}

func pageURL(rng, device string) string {
	q := url.Values{}
	if rng != "" {
		q.Set("range", rng)
	}
	if device != "" {
		q.Set("device", device)
	}
	if len(q) == 0 {
		return "/screentime"
	}
	return "/screentime?" + q.Encode()
}

// lastDays returns the n calendar days up to and including now's, oldest first, as UTC midnights.
func lastDays(now time.Time, n int) []time.Time {
	y, m, d := now.Date()
	days := make([]time.Time, n)
	for i := range days {
		days[i] = time.Date(y, m, d-n+1+i, 0, 0, 0, 0, time.UTC)
	}
	return days
}

func perDay(days []time.Time, rows []dayRow) []barView {
	totals := map[string]float64{}
	longest := 0.0
	for _, r := range rows {
		totals[r.Day] += r.Seconds
		longest = max(longest, totals[r.Day])
	}
	bars := make([]barView, len(days))
	for i, d := range days {
		bars[i] = bar(d.Format("Mon, Jan 2"), totals[d.Format(time.DateOnly)], longest)
	}
	return bars
}

// apps sums rows per app, longest first, each with its longest details. Whatever isn't listed by
// name, including time without a detail, is summed as "other", so the details add up to the app.
func apps(rows []dayRow) []appView {
	type item struct {
		name    string
		seconds float64
	}
	longestFirst := func(a, b item) int {
		return cmp.Or(cmp.Compare(b.seconds, a.seconds), cmp.Compare(a.name, b.name))
	}
	totals := map[string]float64{}
	details := map[string]map[string]float64{}
	for _, r := range rows {
		totals[r.App] += r.Seconds
		if r.Detail == "" {
			continue
		}
		if details[r.App] == nil {
			details[r.App] = map[string]float64{}
		}
		details[r.App][r.Detail] += r.Seconds
	}
	sorted := func(m map[string]float64) []item {
		var items []item
		for name, seconds := range m {
			items = append(items, item{name, seconds})
		}
		slices.SortFunc(items, longestFirst)
		return items
	}

	var views []appView
	list := sorted(totals)
	for _, app := range list {
		v := appView{barView: bar(app.name, app.seconds, list[0].seconds)}
		other := app.seconds
		top := sorted(details[app.name])
		for _, d := range top[:min(len(top), maxDetails)] {
			v.Details = append(v.Details, bar(d.name, d.seconds, app.seconds))
			other -= d.seconds
		}
		if len(top) > 0 && other >= 1 {
			v.Details = append(v.Details, bar("other", other, app.seconds))
		}
		views = append(views, v)
	}
	return views
}

func bar(label string, seconds, longest float64) barView {
	v := barView{Label: label, Duration: duration(seconds)}
	if longest > 0 {
		v.Percent = 100 * seconds / longest
	}
	return v
}

func duration(seconds float64) string {
	m := int(seconds / 60)
	switch {
	case seconds <= 0:
		return "0m"
	case m == 0:
		return "<1m"
	case m < 60:
		return fmt.Sprintf("%dm", m)
	default:
		return fmt.Sprintf("%dh %dm", m/60, m%60)
	}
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

func (h *web) fail(w http.ResponseWriter, err error) {
	log.Printf("screentime: %v", err)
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
