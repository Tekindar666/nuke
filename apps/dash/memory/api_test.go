package memory

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const today = "2026-12-27"

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	// 23:30 in a zone behind UTC, where the UTC date is already tomorrow.
	st.now = func() time.Time {
		return time.Date(2026, 12, 27, 23, 30, 0, 0, time.FixedZone("PST", -8*3600))
	}
	mux := http.NewServeMux()
	Register(mux, st)
	// Same wrapping as dash's main.go.
	srv := httptest.NewServer(http.NewCrossOriginProtection().Handler(mux))
	t.Cleanup(srv.Close)
	return srv
}

func expect(t *testing.T, srv *httptest.Server, method, path, body string, want int) string {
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
	if resp.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d; body %q", method, path, resp.StatusCode, want, b)
	}
	return string(b)
}

func doc(description, confirmed, text string) string {
	return "---\ndescription: " + description + "\nconfirmed: " + confirmed + "\n---\n" + text
}

func TestNoteLifecycle(t *testing.T) {
	srv := newTestServer(t)
	const path = "/api/memory/rex-clipboard"
	expect(t, srv, "GET", path, "", 404)
	expect(t, srv, "DELETE", path, "", 404)

	first := doc("copying text: homelab to Mac", "2026-12-01", "Use OSC 52.\n")
	expect(t, srv, "PUT", path, first, 201)
	if got := expect(t, srv, "GET", path, "", 200); got != first {
		t.Errorf("got %q, want %q", got, first)
	}

	second := doc("copying text", "2026-12-20", "Use rex copy.\n")
	expect(t, srv, "PUT", path, second, 204)
	if got := expect(t, srv, "GET", path, "", 200); got != second {
		t.Errorf("after replace: got %q, want %q", got, second)
	}

	expect(t, srv, "DELETE", path, "", 204)
	expect(t, srv, "GET", path, "", 404)
	expect(t, srv, "PUT", path, first, 201)
}

func TestTextRoundTrip(t *testing.T) {
	srv := newTestServer(t)
	for i, text := range []string{
		"---\nname: nested\n---\n\nbody\n---\n",
		"\n\n  indented, then no final newline",
		"trailing\n\n\n",
		"windows\r\nlines\r\n",
		"日本語 % _ ' \" \\ \x00\n",
	} {
		want := doc("d", today, text)
		path := fmt.Sprintf("/api/memory/note-%d", i)
		expect(t, srv, "PUT", path, want, 201)
		if got := expect(t, srv, "GET", path, "", 200); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestHeader(t *testing.T) {
	srv := newTestServer(t)
	tests := []struct{ name, body, want string }{
		{"confirmed-defaults-to-today", "---\ndescription: d\n---\nx", doc("d", today, "x")},
		{"any-order", "---\nconfirmed: 2026-01-02\ndescription: d\n---\nx", doc("d", "2026-01-02", "x")},
		{"crlf-and-spaces", "---\r\ndescription:  a: b  \r\n--- \r\nx", doc("a: b", today, "x")},
		{"200-characters-not-bytes", doc(strings.Repeat("é", 200), today, "x"), doc(strings.Repeat("é", 200), today, "x")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := "/api/memory/" + tt.name
			expect(t, srv, "PUT", path, tt.body, 201)
			if got := expect(t, srv, "GET", path, "", 200); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestInvalidNotes(t *testing.T) {
	srv := newTestServer(t)
	tests := []struct{ name, body, wantErr string }{
		{"empty", "", `start with a "---" line`},
		{"no header", "just text", `start with a "---" line`},
		{"unclosed header", "---\ndescription: d\n", "no closing"},
		{"unknown field", "---\ndescription: d\ntags: a\n---\nx", `"tags: a"`},
		{"not a field", "---\ndescription: d\nsecond line\n---\nx", `"second line"`},
		{"blank header line", "---\ndescription: d\n\n---\nx", `header line ""`},
		{"field twice", "---\ndescription: d\ndescription: e\n---\nx", "description is in the header twice"},
		{"no description", "---\nconfirmed: 2026-01-01\n---\nx", "description is required"},
		{"empty description", "---\ndescription:  \n---\nx", "description is required"},
		{"line separator in description", doc("a\u2028b", today, "x"), "one line"},
		{"description too long", doc(strings.Repeat("a", 201), today, "x"), "201 characters"},
		{"empty confirmed", doc("d", "", "x"), "YYYY-MM-DD"},
		{"bad date format", doc("d", "27/12/2026", "x"), "YYYY-MM-DD"},
		{"impossible date", doc("d", "2026-02-30", "x"), "YYYY-MM-DD"},
		{"future date", doc("d", "2026-12-28", "x"), "in the future"},
		{"no text", doc("d", today, " \n\n"), "text after the header is required"},
		{"not UTF-8", doc("d", today, "\xff"), "UTF-8"},
		{"too large", doc("d", today, strings.Repeat("a", maxBody)), "too large"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := expect(t, srv, "PUT", "/api/memory/n", tt.body, 400); !strings.Contains(got, tt.wantErr) {
				t.Errorf("error %q does not mention %q", got, tt.wantErr)
			}
		})
	}
	expect(t, srv, "GET", "/api/memory/n", "", 404)
}

func TestNames(t *testing.T) {
	srv := newTestServer(t)
	body := doc("d", today, "x")
	for _, name := range []string{"a", "7", "a-1-b", strings.Repeat("a", 60)} {
		expect(t, srv, "PUT", "/api/memory/"+name, body, 201)
	}
	for _, name := range []string{"guide", "Rex", "a_b", "a--b", "-a", "a-", "a%20b", "a%2Fb", "a%0A", "caf%C3%A9", strings.Repeat("a", 61)} {
		expect(t, srv, "PUT", "/api/memory/"+name, body, 400)
	}
}

func TestIndexAndSearch(t *testing.T) {
	srv := newTestServer(t)
	if got := expect(t, srv, "GET", "/api/memory", "", 200); got != guideLine+"No notes yet.\n" {
		t.Errorf("empty index: %q", got)
	}

	expect(t, srv, "PUT", "/api/memory/rex-clipboard", doc("copying to the Mac", "2026-12-01", "Use OSC 52, Élan.\n"), 201)
	expect(t, srv, "PUT", "/api/memory/docker-volumes", doc("100% full disk", today, "Run a prune of snake_case.\n"), 201)
	rex := "- rex-clipboard: copying to the Mac (confirmed 2026-12-01)\n"
	docker := "- docker-volumes: 100% full disk (confirmed 2026-12-27)\n"

	tests := []struct{ query, want string }{
		{"", docker + rex},
		{"?q=", docker + rex},
		{"?q=+", docker + rex},
		{"?q=CLIPBOARD+osc++mac", rex},
		{"?q=%C3%A9lan", rex},
		{"?q=mac+prune", ""},
		{"?q=%25", docker},
		{"?q=_", docker},
		{"?q=0%25+snake_case", docker},
		{"?q=u%25e", ""},
	}
	for _, tt := range tests {
		got := expect(t, srv, "GET", "/api/memory"+tt.query, "", 200)
		if tt.want == "" {
			if strings.Contains(got, "\n- ") || !strings.Contains(got, "No notes contain") {
				t.Errorf("%s: got %q, want no notes", tt.query, got)
			}
		} else if got != guideLine+tt.want {
			t.Errorf("%s: got %q, want %q", tt.query, got, guideLine+tt.want)
		}
	}
}

func TestGuide(t *testing.T) {
	srv := newTestServer(t)
	if got := expect(t, srv, "GET", "/api/memory/guide", "", 200); got != apiGuide {
		t.Errorf("got %q", got)
	}
}

func TestReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.save("n", "---\ndescription: d\n---\nx"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if n, err := st.get("n"); err != nil || n.Text != "x" {
		t.Errorf("after reopen: %+v, %v", n, err)
	}
}
