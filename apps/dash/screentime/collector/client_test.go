package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestRunSplitsRex(t *testing.T) {
	now := time.Date(2026, 6, 10, 15, 0, 0, 0, time.UTC)
	start := now.Add(-5 * time.Hour)
	at := func(m float64) time.Time { return start.Add(time.Duration(m * float64(time.Minute))) }
	win := func(from, minutes float64, app string, title any) rawEvent {
		return raw(at(from), time.Duration(minutes*float64(time.Minute)), map[string]any{"app": app, "title": title})
	}
	windows := []rawEvent{
		win(0, 20, "Rex", "nvim · SECRET"),
		win(20, 10, "Rex", "π - SECRET - SECRET"),
		win(30, 5, "Rex", "⠋ π - SECRET"),
		win(35, 5, "Rex", "nvim SECRET · SECRET"),
		win(40, 5, "Rex", "/SECRET/nvim · SECRET"),
		win(45, 5, "Rex", "https://SECRET.example · SECRET"),
		win(50, 4, "Rex", 12345),
		win(54, 1, "Rex", nil),
		win(55, 10, "Rex", "zsh · SECRET"),         // the last 5 minutes are covered by the next event
		win(60, 9.95, "Rex", "nvim · SECRET"),      // then a 3 second hole
		win(70, 20, "Rex", "nvim · SECRET"),        // away for the last 10 minutes
		win(90, 10, "rex", "nvim · SECRET"),        // not the app named Rex
		win(100, 10, "Terminal", "π - SECRET"),     // same
		win(110, 10, "chrome", "SECRET1 · SECRET"), // same
	}
	afk := []rawEvent{
		raw(at(0), 80*time.Minute, map[string]any{"status": "not-afk"}),
		raw(at(80), 10*time.Minute, map[string]any{"status": "afk"}),
		raw(at(90), 30*time.Minute, map[string]any{"status": "not-afk"}),
	}

	var logs, out bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	var body []byte
	status := http.StatusNoContent
	c := newTestCollector(t, now, windows, afk, nil, func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
	})
	c.out = &out
	collect := func() []row {
		t.Helper()
		if n, err := c.run(context.Background()); err != nil || n != 1 {
			t.Fatalf("sent %d days, %v; want 1", n, err)
		}
		if bytes.Contains(body, []byte("SECRET")) || bytes.Contains(body, []byte("12345")) {
			t.Errorf("sent title text: %s", body)
		}
		var rows []row
		if err := json.Unmarshal(body, &rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	rexTotal := func(rows []row) (sum float64) {
		for _, r := range rows {
			if r.App == "Rex" {
				sum += r.Seconds
			}
		}
		return sum
	}

	split := collect()
	want := []row{
		{"Rex", "nvim", 40 * 60}, {"Rex", "", 20 * 60}, {"Rex", "pi", 15 * 60},
		{"Terminal", "", 10 * 60}, {"chrome", "", 10 * 60}, {"rex", "", 10 * 60}, {"Rex", "zsh", 5 * 60},
	}
	if !reflect.DeepEqual(split, want) {
		t.Errorf("got  %v\nwant %v", split, want)
	}

	c.dryRun = true
	if _, err := c.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.dryRun, status = false, http.StatusBadRequest
	_, err := c.run(context.Background())
	if err == nil {
		t.Error("a refused day should be an error")
	}
	if s := out.String() + logs.String() + fmt.Sprint(err); !strings.Contains(s, "nvim") || strings.Contains(s, "SECRET") || strings.Contains(s, "12345") {
		t.Errorf("printed or logged:\n%s", s)
	}

	status = http.StatusNoContent
	for _, w := range windows {
		delete(w["data"].(map[string]any), "title")
	}
	if got, want := rexTotal(split), rexTotal(collect()); got != want || got != 80*60 {
		t.Errorf("Rex adds up to %v seconds, %v without titles, want %v", got, want, 80*60)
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
