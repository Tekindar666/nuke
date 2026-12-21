package projects

import (
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testLayout stands in for dash's layout, which lives in package main.
var testLayout = template.Must(template.New("").Parse(
	`{{define "top"}}<!doctype html><html><head><title>{{.}}</title></head><body>{{end}}` +
		`{{define "bottom"}}</body></html>{{end}}`))

func newTestServer(t *testing.T) (*httptest.Server, *Store) {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mux := http.NewServeMux()
	Register(mux, st, testLayout)
	// Same wrapping as dash's main.go.
	srv := httptest.NewServer(http.NewCrossOriginProtection().Handler(mux))
	t.Cleanup(srv.Close)
	return srv, st
}

// do sends a request and returns the status and body.
func do(t *testing.T, srv *httptest.Server, method, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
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
	return resp.StatusCode, string(b)
}

func expect(t *testing.T, srv *httptest.Server, method, path, body string, want int) string {
	t.Helper()
	got, resp := do(t, srv, method, path, body)
	if got != want {
		t.Fatalf("%s %s: status %d, want %d; body %q", method, path, got, want, resp)
	}
	return resp
}

func decode[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("decode %q: %v", s, err)
	}
	return v
}

func TestSlugify(t *testing.T) {
	tests := map[string]string{
		"My Idea":            "my-idea",
		"  Hello,  World!! ": "hello-world",
		"backlogger v2.0":    "backlogger-v2-0",
		"--a--b--":           "a-b",
		"Café Bot":           "caf-bot",
		"!!!":                "",
	}
	for in, want := range tests {
		if got := slugify(in); got != want {
			t.Errorf("slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCreateAndGet(t *testing.T) {
	srv, _ := newTestServer(t)

	body := expect(t, srv, "POST", "/api/projects", `{"name":"My Idea"}`, http.StatusCreated)
	m := decode[Meta](t, body)
	if m.Slug != "my-idea" || m.Name != "My Idea" || m.Status != "idea" || m.Repo != "" || m.UpdatedAt.IsZero() {
		t.Fatalf("created %+v", m)
	}
	if strings.Contains(body, "brief") {
		t.Errorf("create response has docs: %s", body)
	}

	p := decode[Project](t, expect(t, srv, "GET", "/api/projects/my-idea", "", http.StatusOK))
	if p.Brief != briefTemplate || p.Progress != "" {
		t.Fatalf("got brief %q progress %q", p.Brief, p.Progress)
	}

	body = expect(t, srv, "POST", "/api/projects",
		`{"name":"Other","status":"active","repo":"https://github.com/me/other","brief":"# hi\n"}`, http.StatusCreated)
	m = decode[Meta](t, body)
	if m.Status != "active" || m.Repo != "https://github.com/me/other" {
		t.Fatalf("created %+v", m)
	}
	if got := expect(t, srv, "GET", "/api/projects/other/brief", "", http.StatusOK); got != "# hi\n" {
		t.Errorf("brief %q", got)
	}
}

func TestCreateErrors(t *testing.T) {
	srv, _ := newTestServer(t)
	expect(t, srv, "POST", "/api/projects", `{"name":"My Idea"}`, http.StatusCreated)

	tests := []struct {
		body string
		want int
	}{
		{`{"name":"my idea!"}`, http.StatusConflict},
		{`{"name":""}`, http.StatusBadRequest},
		{`{"name":"???"}`, http.StatusBadRequest},
		{`{"name":"New"}`, http.StatusBadRequest},
		{`{"name":"x","status":"doing"}`, http.StatusBadRequest},
		{`{"name":"x","repo":"javascript:alert(1)"}`, http.StatusBadRequest},
		{`{"name":"x","tags":["a"]}`, http.StatusBadRequest},
		{`not json`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		expect(t, srv, "POST", "/api/projects", tt.body, tt.want)
	}
}

func TestList(t *testing.T) {
	srv, st := newTestServer(t)
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return now }
	for _, body := range []string{`{"name":"a"}`, `{"name":"b","status":"active"}`, `{"name":"c","status":"archived"}`} {
		now = now.Add(time.Minute)
		expect(t, srv, "POST", "/api/projects", body, http.StatusCreated)
	}

	list := decode[[]Meta](t, expect(t, srv, "GET", "/api/projects", "", http.StatusOK))
	var slugs []string
	for _, m := range list {
		slugs = append(slugs, m.Slug)
	}
	if got := strings.Join(slugs, ","); got != "c,b,a" {
		t.Errorf("order %s, want c,b,a", got)
	}

	list = decode[[]Meta](t, expect(t, srv, "GET", "/api/projects?status=active", "", http.StatusOK))
	if len(list) != 1 || list[0].Slug != "b" {
		t.Errorf("active list %+v", list)
	}
	if body := expect(t, srv, "GET", "/api/projects?status=paused", "", http.StatusOK); strings.TrimSpace(body) != "[]" {
		t.Errorf("empty list %q", body)
	}
	expect(t, srv, "GET", "/api/projects?status=nope", "", http.StatusBadRequest)
}

func TestPatch(t *testing.T) {
	srv, st := newTestServer(t)
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return now }
	expect(t, srv, "POST", "/api/projects", `{"name":"My Idea","repo":"https://x.dev/r"}`, http.StatusCreated)

	now = now.Add(time.Hour)
	m := decode[Meta](t, expect(t, srv, "PATCH", "/api/projects/my-idea", `{"name":"Renamed","status":"done"}`, http.StatusOK))
	if m.Slug != "my-idea" || m.Name != "Renamed" || m.Status != "done" || m.Repo != "https://x.dev/r" {
		t.Fatalf("patched %+v", m)
	}
	if !m.UpdatedAt.Equal(now) {
		t.Errorf("updated_at %v, want %v", m.UpdatedAt, now)
	}

	m = decode[Meta](t, expect(t, srv, "PATCH", "/api/projects/my-idea", `{"repo":""}`, http.StatusOK))
	if m.Repo != "" || m.Name != "Renamed" {
		t.Fatalf("patched %+v", m)
	}

	expect(t, srv, "PATCH", "/api/projects/my-idea", `{"status":"bogus"}`, http.StatusBadRequest)
	expect(t, srv, "PATCH", "/api/projects/my-idea", `{"name":"  "}`, http.StatusBadRequest)
	expect(t, srv, "PATCH", "/api/projects/my-idea", `{"brief":"x"}`, http.StatusBadRequest)
	expect(t, srv, "PATCH", "/api/projects/missing", `{"status":"idea"}`, http.StatusNotFound)
}

func TestDelete(t *testing.T) {
	srv, _ := newTestServer(t)
	expect(t, srv, "POST", "/api/projects", `{"name":"gone"}`, http.StatusCreated)
	expect(t, srv, "DELETE", "/api/projects/gone", "", http.StatusNoContent)
	expect(t, srv, "GET", "/api/projects/gone", "", http.StatusNotFound)
	expect(t, srv, "DELETE", "/api/projects/gone", "", http.StatusNotFound)
	// the slug is free again
	expect(t, srv, "POST", "/api/projects", `{"name":"gone"}`, http.StatusCreated)
}

func TestBrief(t *testing.T) {
	srv, st := newTestServer(t)
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return now }
	expect(t, srv, "POST", "/api/projects", `{"name":"p"}`, http.StatusCreated)

	now = now.Add(time.Hour)
	doc := "## Description\n\nline one\nline two\n"
	expect(t, srv, "PUT", "/api/projects/p/brief", doc, http.StatusNoContent)
	if got := expect(t, srv, "GET", "/api/projects/p/brief", "", http.StatusOK); got != doc {
		t.Errorf("brief %q, want %q", got, doc)
	}
	m, _ := st.meta("p")
	if !m.UpdatedAt.Equal(now) {
		t.Errorf("updated_at %v, want %v", m.UpdatedAt, now)
	}

	expect(t, srv, "PUT", "/api/projects/missing/brief", doc, http.StatusNotFound)
	expect(t, srv, "GET", "/api/projects/missing/brief", "", http.StatusNotFound)
}

func TestProgress(t *testing.T) {
	srv, st := newTestServer(t)
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 1, 9, 5, 0, 0, la)
	st.now = func() time.Time { return now }
	expect(t, srv, "POST", "/api/projects", `{"name":"p"}`, http.StatusCreated)

	expect(t, srv, "POST", "/api/projects/p/progress", "Started.\n\n", http.StatusNoContent)
	now = now.Add(90 * time.Minute)
	expect(t, srv, "POST", "/api/projects/p/progress", "Built the API.\n- tests pass", http.StatusNoContent)

	want := "## 2026-03-01 09:05\n\nStarted.\n\n## 2026-03-01 10:35\n\nBuilt the API.\n- tests pass\n"
	if got := expect(t, srv, "GET", "/api/projects/p/progress", "", http.StatusOK); got != want {
		t.Errorf("progress after append:\n%q\nwant\n%q", got, want)
	}
	m, _ := st.meta("p")
	if !m.UpdatedAt.Equal(now) {
		t.Errorf("updated_at %v, want %v", m.UpdatedAt, now)
	}

	expect(t, srv, "PUT", "/api/projects/p/progress", "# Notes\n", http.StatusNoContent)
	expect(t, srv, "POST", "/api/projects/p/progress", "more", http.StatusNoContent)
	want = "# Notes\n\n## 2026-03-01 10:35\n\nmore\n"
	if got := expect(t, srv, "GET", "/api/projects/p/progress", "", http.StatusOK); got != want {
		t.Errorf("progress after replace + append:\n%q\nwant\n%q", got, want)
	}

	expect(t, srv, "POST", "/api/projects/p/progress", " \n", http.StatusBadRequest)
	expect(t, srv, "POST", "/api/projects/missing/progress", "x", http.StatusNotFound)
	expect(t, srv, "PUT", "/api/projects/missing/progress", "x", http.StatusNotFound)
	expect(t, srv, "GET", "/api/projects/missing/progress", "", http.StatusNotFound)
}

func TestGuide(t *testing.T) {
	srv, _ := newTestServer(t)
	body := expect(t, srv, "GET", "/api", "", http.StatusOK)
	for _, want := range []string{"/api/projects", "PATCH", "DELETE", "/brief", "/progress", "archived", "--data-binary"} {
		if !strings.Contains(body, want) {
			t.Errorf("guide is missing %q", want)
		}
	}
}
