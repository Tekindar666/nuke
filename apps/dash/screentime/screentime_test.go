package screentime

import (
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// testLayout stands in for dash's layout, which lives in package main.
var testLayout = template.Must(template.New("").Parse(
	`{{define "top"}}<!doctype html><html><head><title>{{.}}</title></head><body>{{end}}` +
		`{{define "bottom"}}</body></html>{{end}}`))

// newTestServer runs at noon on Wednesday, June 10, 2026.
func newTestServer(t *testing.T) (*httptest.Server, *Store) {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	st.now = func() time.Time { return time.Date(2026, 6, 10, 12, 0, 0, 0, time.Local) }
	mux := http.NewServeMux()
	Register(mux, st, testLayout)
	// Same wrapping as dash's main.go.
	srv := httptest.NewServer(http.NewCrossOriginProtection().Handler(mux))
	t.Cleanup(srv.Close)
	return srv, st
}

func expect(t *testing.T, srv *httptest.Server, method, path, body string, want int, headers ...string) string {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d; body %q", method, path, resp.StatusCode, want, b)
	}
	return string(b)
}

var tags = regexp.MustCompile(`<[^>]*>`)

// text is the page without tags and with single spaces.
func text(html string) string {
	return strings.Join(strings.Fields(tags.ReplaceAllString(html, " ")), " ")
}

func TestPutReplacesTheDay(t *testing.T) {
	srv, st := newTestServer(t)
	put := func(path, body string) { t.Helper(); expect(t, srv, "PUT", path, body, http.StatusNoContent) }
	put("/api/screentime/mac/2026-06-10", `[{"app":"Code","detail":"","seconds":60},{"app":"Chrome","detail":"a.com","seconds":30.5}]`)
	put("/api/screentime/mac/2026-06-09", `[{"app":"Code","detail":"","seconds":1}]`)
	put("/api/screentime/my%20pc/2026-06-10", `[{"app":"Code","detail":"","seconds":2}]`)
	for range 2 {
		put("/api/screentime/mac/2026-06-10", `[{"app":"Code","detail":"","seconds":90}]`)
	}
	for _, tt := range []struct {
		device string
		want   []dayRow
	}{
		{"mac", []dayRow{{"2026-06-09", Row{"Code", "", 1}}, {"2026-06-10", Row{"Code", "", 90}}}},
		{"my pc", []dayRow{{"2026-06-10", Row{"Code", "", 2}}}},
		{"", []dayRow{{"2026-06-09", Row{"Code", "", 1}}, {"2026-06-10", Row{"Code", "", 92}}}},
	} {
		got, err := st.usage("2026-06-04", "2026-06-10", tt.device)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%q: %v, %v; want %v", tt.device, got, err, tt.want)
		}
	}
}

func TestPutValidation(t *testing.T) {
	srv, st := newTestServer(t)
	const good = `[{"app":"Code","detail":"","seconds":60}]`
	expect(t, srv, "PUT", "/api/screentime/mac/2026-06-10", good, http.StatusNoContent)
	for _, tt := range []struct{ path, body string }{
		{"mac/2026-6-10", good},
		{"mac/2026-02-30", good},
		{"mac/today", good},
		{"%20/2026-06-10", good},
		{"mac/2026-06-10", `[{"app":" ","detail":"","seconds":60}]`},
		{"mac/2026-06-10", `[{"app":"Code","detail":""}]`},
		{"mac/2026-06-10", `[{"app":"Code","seconds":-1}]`},
		{"mac/2026-06-10", `[{"app":"Code","seconds":90001}]`},
		{"mac/2026-06-10", `[{"app":"Code","seconds":1e999}]`},
		{"mac/2026-06-10", `[{"app":"Code","seconds":NaN}]`},
		{"mac/2026-06-10", `[{"app":"Code","seconds":1},{"app":"Code","detail":"","seconds":1}]`},
		{"mac/2026-06-10", `[{"app":"Code","seconds":1,"title":"x"}]`},
		{"mac/2026-06-10", `null`},
		{"mac/2026-06-10", ``},
		{"mac/2026-06-10", good + good},
		{"mac/2026-06-10", `[{"app":"` + strings.Repeat("x", maxBody) + `","seconds":1}]`},
	} {
		expect(t, srv, "PUT", "/api/screentime/"+tt.path, tt.body, http.StatusBadRequest)
	}
	expect(t, srv, "PUT", "/api/screentime/mac/2026-06-10", `[]`, http.StatusForbidden,
		"Origin", "https://evil.example", "Sec-Fetch-Site", "cross-site")

	got, err := st.usage("0000-01-01", "9999-12-31", "")
	if want := []dayRow{{"2026-06-10", Row{"Code", "", 60}}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("rejected requests changed the data: %v, %v", got, err)
	}
	if devices, err := st.devices(); err != nil || len(devices) != 1 {
		t.Errorf("devices %v, %v", devices, err)
	}
}

func TestPageEmpty(t *testing.T) {
	srv, _ := newTestServer(t)
	body := expect(t, srv, "GET", "/screentime", "", http.StatusOK)
	if !strings.Contains(body, "No data has arrived yet") || !strings.Contains(body, "apps/dash/screentime/README.md") {
		t.Errorf("empty page:\n%s", body)
	}
	expect(t, srv, "PUT", "/api/screentime/mac/2026-06-09", `[{"app":"Code","seconds":60}]`, http.StatusNoContent)
	if got := text(expect(t, srv, "GET", "/screentime", "", http.StatusOK)); !strings.Contains(got, "Nothing recorded today") || strings.Contains(got, "No data") {
		t.Errorf("page without data today: %s", got)
	}
}

func TestPage(t *testing.T) {
	srv, st := newTestServer(t)
	now := st.now()
	st.now = func() time.Time { return now.Add(-26 * time.Hour) }
	expect(t, srv, "PUT", "/api/screentime/pc/2026-06-10", `[{"app":"Code","seconds":1800},{"app":"<b>game</b>","seconds":59}]`, http.StatusNoContent)
	expect(t, srv, "PUT", "/api/screentime/pc/2026-06-04", `[{"app":"Code","seconds":36000}]`, http.StatusNoContent)
	expect(t, srv, "PUT", "/api/screentime/pc/2026-06-03", `[{"app":"Too old","seconds":36000}]`, http.StatusNoContent)
	st.now = func() time.Time { return now.Add(-3 * time.Minute) }
	var rows []string
	for i := range 7 {
		rows = append(rows, fmt.Sprintf(`{"app":"Chrome","detail":"site%d.com","seconds":%d}`, i, 600*(7-i)))
	}
	rows = append(rows, `{"app":"Chrome","detail":"","seconds":1200}`, `{"app":"Code","detail":"","seconds":1800}`)
	expect(t, srv, "PUT", "/api/screentime/mac/2026-06-10", "["+strings.Join(rows, ",")+"]", http.StatusNoContent)
	st.now = func() time.Time { return now }

	body := expect(t, srv, "GET", "/screentime", "", http.StatusOK)
	got := text(body)
	for _, want := range []string{
		"6h 0m today",
		"mac last sent 3m ago pc last sent 1d ago",
		// site5, site6 and the time without a domain: 20 + 10 + 20 minutes
		"Apps Chrome 5h 0m site0.com 1h 10m site1.com 1h 0m site2.com 50m site3.com 40m site4.com 30m other 50m Code 1h 0m &lt;b&gt;game&lt;/b&gt; &lt;1m",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("page is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Per day") || strings.Contains(got, "site5.com") {
		t.Errorf("today's page shows too much:\n%s", got)
	}
	if strings.Count(body, `data-color="yellow"`) != 1 || strings.Count(body, `data-color="green"`) != 1 {
		t.Error("only the pc should be marked as not sending")
	}
	if !strings.Contains(body, `--usage: 20.0%`) {
		t.Error("Code's bar should be a fifth of Chrome's")
	}

	body = expect(t, srv, "GET", "/screentime?range=7d&device=pc", "", http.StatusOK)
	got = text(body)
	for _, want := range []string{
		"10h 30m in the last 7 days",
		"Per day Thu, Jun 4 10h 0m Fri, Jun 5 0m",
		"Wed, Jun 10 30m",
		"Apps Code 10h 30m",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("7 day page is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Chrome") || strings.Contains(got, "Too old") {
		t.Errorf("7 day page shows another device or day:\n%s", got)
	}
	for _, want := range []string{
		`hx-get="/screentime?device=pc" >today`,
		`hx-get="/screentime?device=pc&amp;range=7d" aria-current="page">7 days`,
		`hx-get="/screentime?range=7d" >all devices`,
		`hx-get="/screentime?device=pc&amp;range=7d" aria-current="page">pc`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("filters are missing %s", want)
		}
	}

	expect(t, srv, "GET", "/screentime?range=30d", "", http.StatusBadRequest)
	expect(t, srv, "GET", "/screentime?device=nope", "", http.StatusNotFound)
}

func TestPageFragment(t *testing.T) {
	srv, _ := newTestServer(t)
	body := expect(t, srv, "GET", "/screentime", "", http.StatusOK, "HX-Request", "true")
	if strings.Contains(body, "<html") || !strings.HasPrefix(strings.TrimSpace(body), `<div id="screentime"`) {
		t.Errorf("htmx should get only the fragment:\n%s", body)
	}
	body = expect(t, srv, "GET", "/screentime", "", http.StatusOK, "HX-Request", "true", "HX-History-Restore-Request", "true")
	if !strings.Contains(body, "<title>screen time</title>") {
		t.Errorf("a history restore should get the whole page:\n%s", body)
	}
}
