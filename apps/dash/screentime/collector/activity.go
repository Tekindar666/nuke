package main

import (
	"cmp"
	"math"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// maxGap is how long a hole between two events may be and still count for the first one.
// The window watcher polls every second, so each switch loses up to that much. Same limit as
// ActivityWatch's own "flood".
const maxGap = 5 * time.Second

// span is a half-open time range.
type span struct{ start, end time.Time }

func (s span) clip(o span) span {
	if o.start.After(s.start) {
		s.start = o.start
	}
	if o.end.Before(s.end) {
		s.end = o.end
	}
	return s
}

func (s span) length() time.Duration { return max(s.end.Sub(s.start), 0) }

// event is one ActivityWatch event. Which fields are set depends on the bucket type.
type event struct {
	span
	app     string
	program string // what runs in Rex's focused pane, "" if unknown or another app
	active  bool
	domain  string
	audible bool
}

type day struct {
	span
	name string
}

// lastDays returns the n local days up to and including now's, oldest first.
func lastDays(now time.Time, n int) []day {
	y, m, d := now.Date()
	days := make([]day, n)
	for i := range days {
		dd := d - n + 1 + i
		days[i] = day{
			span: span{dayStart(y, m, dd, now.Location()), dayStart(y, m, dd+1, now.Location())},
			name: time.Date(y, m, dd, 0, 0, 0, 0, time.UTC).Format(time.DateOnly),
		}
	}
	return days
}

// dayStart is local midnight. Where the clocks skip midnight, time.Date may return 23:00 the day
// before; an hour later is then the first moment of the day.
func dayStart(y int, m time.Month, d int, loc *time.Location) time.Time {
	t := time.Date(y, m, d, 0, 0, 0, 0, loc)
	if t.Day() != time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Day() {
		t = t.Add(time.Hour)
	}
	return t
}

func appName(s string) string {
	s = strings.TrimSpace(s)
	if n := len(s) - len(".exe"); n >= 0 && strings.EqualFold(s[n:], ".exe") {
		s = strings.TrimSpace(s[:n])
	}
	if s == "" {
		return "unknown"
	}
	return s
}

var (
	// "nvim · folder", set by Ed's zsh config.
	zshTitle = regexp.MustCompile(`^([A-Za-z0-9._+-]{1,32}) · `)
	// "π - folder" or "π - session - folder", set by pi. A status or spinner symbol may come first.
	piTitle = regexp.MustCompile(`^(?:[^\pL\pN\s]\pM*\s*)?π - `)
)

// rexProgram returns the program named in a Rex window title, or "" if the title has another form.
// Nothing else from the title may leave this function: it can hold folders, arguments and URLs.
func rexProgram(title string) string {
	if m := zshTitle.FindStringSubmatch(title); m != nil {
		return m[1]
	}
	if piTitle.MatchString(title) {
		return "pi"
	}
	return ""
}

// domain returns the host of an http(s) URL without "www.", or "" for anything else.
func domain(raw string) string {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || !(strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")) {
		return ""
	}
	// Cut the path off first: url.Parse rejects some paths browsers accept.
	if i := strings.IndexAny(rest, `/\?#`); i >= 0 {
		rest = rest[:i]
	}
	u, err := url.Parse("http://" + rest)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(u.Hostname()), "."), "www.")
}

// browsers maps app names to the web buckets their extension may write to, best first.
// Forks run the Chrome or Firefox extension, which often can't tell them apart.
var browsers = []struct {
	app     *regexp.Regexp
	buckets []string
}{
	{regexp.MustCompile(`(?i)^arc$`), []string{"arc", "chrome"}},
	{regexp.MustCompile(`(?i)^dia$`), []string{"dia", "chrome"}},
	{regexp.MustCompile(`(?i)^helium$`), []string{"helium", "chrome"}},
	{regexp.MustCompile(`(?i)vivaldi`), []string{"vivaldi", "chrome"}},
	{regexp.MustCompile(`(?i)brave`), []string{"brave"}},
	{regexp.MustCompile(`(?i)opera`), []string{"opera"}},
	{regexp.MustCompile(`(?i)^(microsoft[-_ ]?edge|msedge)`), []string{"edge"}},
	{regexp.MustCompile(`(?i)^safari`), []string{"safari"}},
	{regexp.MustCompile(`(?i)^zen([- ]browser)?$`), []string{"zen", "firefox"}},
	{regexp.MustCompile(`(?i)floorp`), []string{"floorp", "firefox"}},
	{regexp.MustCompile(`(?i)firefox|librewolf|waterfox|^nightly$`), []string{"firefox"}},
	{regexp.MustCompile(`(?i)^(google[-_ ]?chrome|chrome|chromium|ungoogled[-_ ]?chromium)`), []string{"chrome"}},
}

type activity struct {
	windows []event            // focused windows: sorted, no overlaps
	tabs    map[string][]event // current tab per browser: sorted, no overlaps
	active  []event            // not-afk periods: sorted, no overlaps
	afk     []event            // all afk watcher data, away or not: sorted, no overlaps
}

func newActivity(windows, afk []event, tabs map[string][]event) activity {
	a := activity{windows: flatten(fillGaps(windows)), tabs: map[string][]event{}, afk: flatten(afk)}
	for name, events := range tabs {
		a.tabs[name] = flatten(fillGaps(events))
	}
	var active []event
	for _, e := range afk {
		if e.active {
			active = append(active, e)
		}
	}
	a.active = flatten(active)
	return a
}

func sorted(events []event) []event {
	return slices.SortedFunc(slices.Values(events), func(a, b event) int {
		return cmp.Or(a.start.Compare(b.start), a.end.Compare(b.end))
	})
}

// fillGaps extends events over short holes up to the next one. Without it, an app seen by only
// one poll has no length at all.
func fillGaps(events []event) []event {
	events = sorted(events)
	for i := range len(events) - 1 {
		next := events[i+1].start
		if gap := next.Sub(events[i].end); gap > 0 && gap <= maxGap {
			events[i].end = next
		}
	}
	return events
}

// flatten cuts events so no two overlap, keeping the covered time the same. Where they overlap,
// the one that started last wins, and the earlier one resumes when it ends.
func flatten(events []event) []event {
	var out, open []event
	var at time.Time
	// emit outputs the open events from at until the given time, or to their ends if it's zero.
	emit := func(until time.Time) {
		for len(open) > 0 && (until.IsZero() || at.Before(until)) {
			top := open[len(open)-1]
			if !top.end.After(at) {
				open = open[:len(open)-1]
				continue
			}
			piece := top
			piece.start = at
			if !until.IsZero() && until.Before(piece.end) {
				piece.end = until
			}
			out = append(out, piece)
			at = piece.end
		}
	}
	for _, e := range sorted(events) {
		emit(e.start)
		at = e.start
		open = append(open, e)
	}
	emit(time.Time{})
	return out
}

// overlapping returns the events of a flattened list that overlap s.
func overlapping(events []event, s span) []event {
	from := sort.Search(len(events), func(i int) bool { return events[i].end.After(s.start) })
	to := sort.Search(len(events), func(i int) bool { return !events[i].start.Before(s.end) })
	return events[from:max(from, to)]
}

// recorded reports whether ActivityWatch has both window and afk data in s. Without afk data
// all time would look like away time.
func (a activity) recorded(s span) bool {
	return len(overlapping(a.windows, s)) > 0 && len(overlapping(a.afk, s)) > 0
}

type row struct {
	App     string  `json:"app"`
	Detail  string  `json:"detail"`
	Seconds float64 `json:"seconds"`
}

// rows totals the time in s per app and domain, or program for Rex. Time without a known one gets
// detail "".
func (a activity) rows(s span) []row {
	type key struct{ app, detail string }
	totals := map[key]time.Duration{}
	for _, w := range overlapping(a.windows, s) {
		focus := w.clip(s)
		at := focus.start
		for _, tab := range overlapping(a.browserTabs(w.app), focus) {
			t := tab.clip(focus)
			totals[key{w.app, ""}] += a.activeIn(span{at, t.start})
			if tab.audible {
				totals[key{w.app, tab.domain}] += t.length()
			} else {
				totals[key{w.app, tab.domain}] += a.activeIn(t)
			}
			at = t.end
		}
		totals[key{w.app, w.program}] += a.activeIn(span{at, focus.end})
	}
	var rows []row
	for k, d := range totals {
		if sec := math.Round(d.Seconds()*1000) / 1000; sec > 0 {
			rows = append(rows, row{k.app, k.detail, sec})
		}
	}
	slices.SortFunc(rows, func(a, b row) int {
		return cmp.Or(cmp.Compare(b.Seconds, a.Seconds), cmp.Compare(a.App, b.App), cmp.Compare(a.Detail, b.Detail))
	})
	return rows
}

// browserTabs returns the tabs of the browser called app, or nil if it isn't a browser.
func (a activity) browserTabs(app string) []event {
	for _, b := range browsers {
		if !b.app.MatchString(app) {
			continue
		}
		for _, name := range b.buckets {
			if tabs := a.tabs[name]; len(tabs) > 0 {
				return tabs
			}
		}
		return nil
	}
	return nil
}

// activeIn is how much of s the user was not away.
func (a activity) activeIn(s span) time.Duration {
	var d time.Duration
	for _, e := range overlapping(a.active, s) {
		d += e.clip(s).length()
	}
	return d
}
