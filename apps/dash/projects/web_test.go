package projects

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func form(t *testing.T, srv *httptest.Server, method, u string, values url.Values, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, u, strings.NewReader(values.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := *srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestIndexFilters(t *testing.T) {
	srv, _ := newTestServer(t)
	expect(t, srv, "POST", "/api/projects", `{"name":"Live One"}`, http.StatusCreated)
	expect(t, srv, "POST", "/api/projects", `{"name":"Old One","status":"archived"}`, http.StatusCreated)
	expect(t, srv, "POST", "/api/projects", `{"name":"Kept","status":"done"}`, http.StatusCreated)

	body := expect(t, srv, "GET", "/projects", "", http.StatusOK)
	if !strings.Contains(body, "Live One") || strings.Contains(body, "Old One") {
		t.Errorf("all filter should hide archived:\n%s", body)
	}
	if !strings.Contains(body, "done (maintaining)") || !strings.Contains(body, `href="/projects/new"`) {
		t.Errorf("index missing done label or new link")
	}

	body = expect(t, srv, "GET", "/projects?status=archived", "", http.StatusOK)
	if strings.Contains(body, "Live One") || !strings.Contains(body, "Old One") {
		t.Errorf("archived filter:\n%s", body)
	}
}

func TestIndexFragment(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := form(t, srv, "GET", srv.URL+"/projects?status=idea", nil, map[string]string{"HX-Request": "true"})
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	body := string(b)
	if strings.Contains(body, "<html") || !strings.Contains(body, `id="projects"`) {
		t.Errorf("htmx request should get only the list fragment:\n%s", body)
	}
}

func TestNewForm(t *testing.T) {
	srv, st := newTestServer(t)
	if body := expect(t, srv, "GET", "/projects/new", "", http.StatusOK); !strings.Contains(body, `action="/projects/new"`) {
		t.Errorf("new form:\n%s", body)
	}

	resp := form(t, srv, "POST", srv.URL+"/projects/new", url.Values{"name": {"Web Thing"}, "status": {"paused"}, "repo": {""}}, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/projects/web-thing" {
		t.Fatalf("create: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	p, err := st.get("web-thing")
	if err != nil || p.Status != "paused" || p.Brief != briefTemplate {
		t.Fatalf("created %+v, %v", p, err)
	}

	resp = form(t, srv, "POST", srv.URL+"/projects/new", url.Values{"name": {"web thing"}, "status": {"idea"}}, nil)
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("duplicate: status %d, want 409", resp.StatusCode)
	}

	resp = form(t, srv, "POST", srv.URL+"/projects/new", url.Values{"name": {"New"}, "status": {"idea"}}, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("reserved slug: status %d, want 400", resp.StatusCode)
	}
}

func TestProjectPage(t *testing.T) {
	srv, st := newTestServer(t)
	brief := "## Description\n\nSome **bold** text.\n\n<script>alert(1)</script>\n"
	b, _ := json.Marshal(map[string]string{"name": "Page", "repo": "https://github.com/me/page", "brief": brief})
	expect(t, srv, "POST", "/api/projects", string(b), http.StatusCreated)
	expect(t, srv, "PUT", "/api/projects/page/progress", "SECRET PROGRESS", http.StatusNoContent)

	body := expect(t, srv, "GET", "/projects/page", "", http.StatusOK)
	for _, want := range []string{"<h1>Page</h1>", "<strong>bold</strong>", `href="https://github.com/me/page"`, "hx-confirm"} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
	if strings.Contains(body, "<script>alert") {
		t.Error("raw HTML in the brief was rendered")
	}
	if strings.Contains(body, "SECRET PROGRESS") || strings.Contains(body, "progress") {
		t.Error("progress leaked into the page")
	}
	expect(t, srv, "GET", "/projects/missing", "", http.StatusNotFound)

	edit := expect(t, srv, "GET", "/projects/page/brief/edit", "", http.StatusOK)
	if !strings.Contains(edit, "<textarea") || !strings.Contains(edit, "## Description") {
		t.Errorf("brief edit fragment:\n%s", edit)
	}

	st.now = func() time.Time { return time.Now().Add(time.Hour) }
	resp := form(t, srv, "PUT", srv.URL+"/projects/page/brief", url.Values{"brief": {"## New\r\n\r\ntext\r\n"}}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save brief: %d", resp.StatusCode)
	}
	if got, _ := st.get("page"); got.Brief != "## New\n\ntext\n" {
		t.Errorf("saved brief %q", got.Brief)
	}

	resp = form(t, srv, "PUT", srv.URL+"/projects/page/meta", url.Values{"name": {"Page 2"}, "status": {"active"}, "repo": {""}}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save meta: %d", resp.StatusCode)
	}
	if m, _ := st.meta("page"); m.Name != "Page 2" || m.Status != "active" || m.Repo != "" {
		t.Errorf("saved meta %+v", m)
	}
	resp = form(t, srv, "PUT", srv.URL+"/projects/page/meta", url.Values{"name": {""}, "status": {"active"}}, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("empty name: %d, want 400", resp.StatusCode)
	}

	resp = form(t, srv, "DELETE", srv.URL+"/projects/page", nil, nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("HX-Redirect") != "/projects" {
		t.Errorf("delete: %d %q", resp.StatusCode, resp.Header.Get("HX-Redirect"))
	}
	expect(t, srv, "GET", "/projects/page", "", http.StatusNotFound)
}

func TestCrossOriginWriteRejected(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := form(t, srv, "POST", srv.URL+"/projects/new", url.Values{"name": {"evil"}}, map[string]string{
		"Origin":         "https://evil.example",
		"Sec-Fetch-Site": "cross-site",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site POST: %d, want 403", resp.StatusCode)
	}
}

func TestRelTime(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		ago  time.Duration
		want string
	}{
		{10 * time.Second, "just now"},
		{5 * time.Minute, "5m ago"},
		{3 * time.Hour, "3h ago"},
		{50 * time.Hour, "2d ago"},
		{30 * 24 * time.Hour, "May 16"},
		{400 * 24 * time.Hour, "May 11, 2025"},
	}
	for _, tt := range tests {
		if got := relTime(now.Add(-tt.ago), now); got != tt.want {
			t.Errorf("relTime(-%v) = %q, want %q", tt.ago, got, tt.want)
		}
	}
}
