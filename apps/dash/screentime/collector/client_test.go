package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPick(t *testing.T) {
	buckets := map[string]bucket{
		"aw-watcher-window_mac.local":                       {"currentwindow", "mac.local"},
		"some-other-window-watcher":                         {"currentwindow", "MAC.lan"},
		"aw-watcher-window_pc":                              {"currentwindow", "pc"},
		"aw-watcher-window_mac-synced-from-pc":              {"currentwindow", "mac"},
		"aw-watcher-afk_mac.local":                          {"afkstatus", "mac.local"},
		"aw-watcher-afk_pc":                                 {"afkstatus", "pc"},
		"aw-watcher-web-chrome_mac.local":                   {"web.tab.current", "mac.local"},
		"aw-watcher-web-chrome":                             {"web.tab.current", "unknown"},
		"aw-watcher-web-firefox_pc":                         {"web.tab.current", "pc"},
		"aw-watcher-web-edge_unknown-synced-from-something": {"web.tab.current", "unknown"},
		"aw-stopwatch":                                      {"general.stopwatch", "mac.local"},
	}
	p, err := pick(buckets, "mac")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(p.window)
	slices.Sort(p.web["chrome"])
	want := picked{
		window: []string{"aw-watcher-window_mac.local", "some-other-window-watcher"},
		afk:    []string{"aw-watcher-afk_mac.local"},
		web:    map[string][]string{"chrome": {"aw-watcher-web-chrome", "aw-watcher-web-chrome_mac.local"}},
	}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("got  %v\nwant %v", p, want)
	}

	if _, err := pick(buckets, "laptop"); err == nil || !strings.Contains(err.Error(), `"pc"`) {
		t.Errorf("an unknown host should list the ones there are: %v", err)
	}
	delete(buckets, "aw-watcher-afk_mac.local")
	if _, err := pick(buckets, "mac"); err == nil {
		t.Error("no afk bucket should be an error, not zero time")
	}
}

type rawEvent map[string]any

func raw(start time.Time, d time.Duration, data map[string]any) rawEvent {
	return rawEvent{"id": 1, "timestamp": start.Format(time.RFC3339Nano), "duration": d.Seconds(), "data": data}
}

// newTestCollector returns a collector reading from a fake ActivityWatch with these events.
func newTestCollector(t *testing.T, now time.Time, windows, afk, tabs []rawEvent, dash http.HandlerFunc) *collector {
	t.Helper()
	serve := func(v any) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(v) }
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/0/buckets/{$}", serve(map[string]any{
		"w":                          map[string]any{"type": "currentwindow", "hostname": "host"},
		"a":                          map[string]any{"type": "afkstatus", "hostname": "host"},
		"aw-watcher-web-chrome_host": map[string]any{"type": "web.tab.current", "hostname": "host"},
	}))
	mux.HandleFunc("/api/0/buckets/w/events", serve(windows))
	mux.HandleFunc("/api/0/buckets/a/events", serve(afk))
	mux.HandleFunc("/api/0/buckets/aw-watcher-web-chrome_host/events", serve(tabs))
	aw := httptest.NewServer(mux)
	t.Cleanup(aw.Close)
	d := httptest.NewServer(dash)
	t.Cleanup(d.Close)
	return &collector{
		awURL: aw.URL, dashURL: d.URL + "/", device: "my mac",
		client: http.DefaultClient,
		now:    func() time.Time { return now },
		host:   func() (string, error) { return "host", nil },
		out:    io.Discard,
	}
}

func TestRun(t *testing.T) {
	now := time.Date(2026, 6, 10, 15, 0, 0, 0, time.UTC)
	morning := now.Add(-5 * time.Hour)
	window := map[string]any{"app": "chrome.exe", "title": "SECRET title"}
	here, away := map[string]any{"status": "not-afk"}, map[string]any{"status": "afk"}
	windows := []rawEvent{
		raw(morning, time.Hour, window),
		raw(morning.AddDate(0, 0, -2), time.Hour, window),
		raw(morning.AddDate(0, 0, -3), time.Hour, window), // no afk data that day
		raw(morning.AddDate(0, 0, -4), time.Hour, window), // away the whole time
	}
	afk := []rawEvent{
		raw(morning, time.Hour, here),
		raw(morning.AddDate(0, 0, -2), time.Hour, here),
		raw(morning.AddDate(0, 0, -4), time.Hour, away),
	}
	tabs := []rawEvent{
		raw(morning, 20*time.Minute, map[string]any{"url": "https://www.github.com/SECRET?SECRET", "title": "SECRET", "audible": false, "incognito": false}),
		raw(morning.Add(20*time.Minute), 10*time.Minute, map[string]any{"url": "https://hidden.example/SECRET", "title": "SECRET", "audible": false, "incognito": true}),
	}

	sent := map[string]string{}
	c := newTestCollector(t, now, windows, afk, tabs, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sent[r.Method+" "+r.URL.EscapedPath()] = string(b)
		w.WriteHeader(http.StatusNoContent)
	})
	n, err := c.run(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("sent %d days, %v; want 2", n, err)
	}
	want := map[string]string{
		"PUT /api/screentime/my%20mac/2026-06-10": `[{"app":"chrome","detail":"","seconds":2400},{"app":"chrome","detail":"github.com","seconds":1200}]`,
		"PUT /api/screentime/my%20mac/2026-06-08": `[{"app":"chrome","detail":"","seconds":3600}]`,
	}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("got  %v\nwant %v", sent, want)
	}

	clear(sent)
	var out bytes.Buffer
	c.out, c.dryRun = &out, true
	if n, err := c.run(context.Background()); err != nil || n != 2 {
		t.Errorf("dry run: %d days, %v", n, err)
	}
	if len(sent) != 0 {
		t.Errorf("dry run sent %v", sent)
	}
	if s := out.String(); !strings.Contains(s, "/2026-06-10") || !strings.Contains(s, "github.com") || strings.Contains(s, "SECRET") || strings.Contains(s, "hidden") {
		t.Errorf("dry run printed:\n%s", s)
	}
}

func TestRunErrors(t *testing.T) {
	now := time.Date(2026, 6, 10, 15, 0, 0, 0, time.UTC)
	var windows, afk []rawEvent
	for i := range 3 {
		start := now.Add(-2*time.Hour).AddDate(0, 0, -i)
		windows = append(windows, raw(start, time.Hour, map[string]any{"app": "Code", "title": "SECRET"}))
		afk = append(afk, raw(start, time.Hour, map[string]any{"status": "not-afk"}))
	}
	calls := 0
	c := newTestCollector(t, now, windows, afk, nil, func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls == 1 {
			http.Error(w, "nope", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	n, err := c.run(context.Background())
	if n != 2 || err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("a refused day should be reported and not stop the others: %d days, %v", n, err)
	}

	c.dashURL = "http://127.0.0.1:1"
	if n, err := c.run(context.Background()); n != 0 || err == nil {
		t.Errorf("dash down: %d days, %v", n, err)
	}
	c.awURL = "http://127.0.0.1:1"
	if _, err := c.run(context.Background()); err == nil || !strings.Contains(err.Error(), "ActivityWatch") {
		t.Errorf("ActivityWatch down: %v", err)
	}
}
