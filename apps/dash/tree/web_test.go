package tree

import (
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

// testLayout stands in for dash's layout, which lives in package main.
var testLayout = template.Must(template.New("").Parse(
	`{{define "top"}}<!doctype html><html><head><title>{{.}}</title></head><body>{{end}}` +
		`{{define "bottom"}}</body></html>{{end}}`))

func newTestServer(t *testing.T, content string) (*httptest.Server, *Store) {
	t.Helper()
	st := newTestStore(t, content)
	mux := http.NewServeMux()
	Register(mux, st, testLayout)
	// Same wrapping as dash's main.go.
	srv := httptest.NewServer(http.NewCrossOriginProtection().Handler(mux))
	t.Cleanup(srv.Close)
	return srv, st
}

func send(t *testing.T, srv *httptest.Server, method, path string, form url.Values) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

func TestPage(t *testing.T) {
	srv, _ := newTestServer(t, sample)
	resp, body := send(t, srv, "GET", "/tree", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d:\n%s", resp.StatusCode, body)
	}
	for _, want := range []string{
		"<title>tree</title>",
		"go &amp; &lt;html&gt;",
		"1/2",
		"0/0",
		`hx-post="/tree/0/1"`,
		`name="name" value="concurrency"`,
		`id="topic-0-0" checked`,
		`<span class="leaf">`,
		`<span class="seed">o</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q:\n%s", want, body)
		}
	}
	if n := strings.Count(body, `<details name="goals">`); n != 2 {
		t.Errorf("want a panel per goal, all named goals; got %d:\n%s", n, body)
	}
	if !strings.Contains(body, `<summary><h2 id="goal-0">go &amp; &lt;html&gt;</h2></summary>`) {
		t.Errorf("goal heading should be the panel's summary:\n%s", body)
	}
	for _, plot := range strings.Split(body, `<section class="plot"`)[1:] {
		panel, rest, ok := strings.Cut(plot, "</details>")
		if !ok || !strings.Contains(panel, `<ul class="topics">`) {
			t.Errorf("checklist should be inside the panel:\n%s", plot)
		}
		if !strings.Contains(rest, `<p class="muted">`) || strings.Contains(panel, `<p class="muted">`) {
			t.Errorf("count should be outside the panel:\n%s", plot)
		}
	}
	if strings.Contains(body, "go & <html>") {
		t.Error("goal name not escaped")
	}
	if n := strings.Count(body, "<a "); n != 1 || !strings.Contains(body, `<a href="https://go.dev/tour/"`) {
		t.Errorf("want one link, on the topic that has one; got %d:\n%s", n, body)
	}
}

func TestPageErrors(t *testing.T) {
	srv, _ := newTestServer(t, `{"goals": [`)
	if resp, body := send(t, srv, "GET", "/tree", nil); resp.StatusCode != http.StatusInternalServerError || !strings.Contains(body, "read the plan: parse") {
		t.Errorf("broken file: %d\n%s", resp.StatusCode, body)
	}
	srv, _ = newTestServer(t, `{"goals": []}`)
	if _, body := send(t, srv, "GET", "/tree", nil); !strings.Contains(body, "No goals") {
		t.Errorf("empty plan:\n%s", body)
	}
}

func TestToggleHandler(t *testing.T) {
	srv, st := newTestServer(t, sample)
	resp, body := send(t, srv, "POST", "/tree/0/1", url.Values{"name": {"concurrency"}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d:\n%s", resp.StatusCode, body)
	}
	if strings.Contains(body, "<html") || !strings.HasPrefix(strings.TrimSpace(body), `<section class="plot"`) {
		t.Errorf("toggle should return only the plot fragment:\n%s", body)
	}
	if !strings.Contains(body, "2/2") || !strings.Contains(body, `id="topic-0-1" checked`) {
		t.Errorf("fragment doesn't show the toggle:\n%s", body)
	}
	if want := strings.Join(Plant(2, 2), "\n"); !strings.Contains(stripTags(body), want) {
		t.Errorf("fragment doesn't show the regrown tree:\n%s", body)
	}
	p, _ := st.Load()
	if !p.Goals[0].Topics[1].Done {
		t.Error("toggle not saved")
	}

	before, _ := os.ReadFile(st.path)
	for _, c := range []struct {
		path, name string
		status     int
	}{
		{"/tree/0/1", "renamed", http.StatusConflict},
		{"/tree/5/0", "x", http.StatusConflict},
		{"/tree/a/0", "x", http.StatusNotFound},
	} {
		resp, body := send(t, srv, "POST", c.path, url.Values{"name": {c.name}})
		if resp.StatusCode != c.status {
			t.Errorf("%s %q: status %d, want %d:\n%s", c.path, c.name, resp.StatusCode, c.status, body)
		}
		if c.status == http.StatusConflict && resp.Header.Get("HX-Refresh") != "true" {
			t.Errorf("%s: a stale page should be told to reload", c.path)
		}
	}
	if after, _ := os.ReadFile(st.path); string(after) != string(before) {
		t.Error("failed toggles changed the file")
	}
}

func TestToggleSaveError(t *testing.T) {
	srv, st := newTestServer(t, sample)
	dir := strings.TrimSuffix(st.path, "/tree.json")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if os.WriteFile(dir+"/probe", nil, 0o600) == nil {
		t.Skip("running as root, can't make the directory read-only")
	}
	resp, body := send(t, srv, "POST", "/tree/0/1", url.Values{"name": {"concurrency"}})
	if resp.StatusCode != http.StatusInternalServerError || !strings.Contains(body, "save: open") {
		t.Errorf("status %d:\n%s", resp.StatusCode, body)
	}
}

func stripTags(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		switch {
		case r == '<':
			in = true
		case r == '>':
			in = false
		case !in:
			b.WriteRune(r)
		}
	}
	return strings.ReplaceAll(b.String(), "&amp;", "&")
}
