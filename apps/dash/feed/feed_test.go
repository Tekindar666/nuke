package feed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// testLayout stands in for dash's layout, which lives in package main.
var testLayout = template.Must(template.New("").Parse(
	`{{define "top"}}<!doctype html><html><head><title>{{.}}</title></head><body>{{end}}` +
		`{{define "bottom"}}</body></html>{{end}}`))

const testCookie = "s3cret%2Cvalue%2A11"

// noon on Wednesday, June 10, 2026
var noon = time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func respond(status int, body string, headers ...string) *http.Response {
	h := http.Header{}
	for i := 0; i < len(headers); i += 2 {
		h.Set(headers[i], headers[i+1])
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

// world is dash's feed with a fake internet: pages maps a URL to its answer.
type world struct {
	t       *testing.T
	st      *Store
	srv     *httptest.Server
	f       *fetcher
	sources string
	pages   map[string]string
	log     bytes.Buffer
}

func newWorld(t *testing.T, sources string) *world {
	t.Helper()
	w := &world{t: t, pages: map[string]string{}, sources: filepath.Join(t.TempDir(), "sources.json")}
	w.write(sources)
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	w.st = st
	w.at(noon)
	w.f = newFetcher("")
	w.f.retryAfter = 0
	w.f.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" && r.URL.Host != "api.bilibili.com" {
			t.Errorf("cookie sent to %s", r.URL)
		}
		body, ok := w.pages[r.URL.String()]
		if !ok {
			return nil, errors.New("no route to host")
		}
		return respond(http.StatusOK, body), nil
	})
	mux := http.NewServeMux()
	Register(mux, st, testLayout)
	// Same wrapping as dash's main.go.
	w.srv = httptest.NewServer(http.NewCrossOriginProtection().Handler(mux))
	t.Cleanup(w.srv.Close)
	log.SetOutput(&w.log)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return w
}

func (w *world) at(now time.Time) { w.st.now = func() time.Time { return now } }

func (w *world) write(sources string) {
	w.t.Helper()
	if err := os.WriteFile(w.sources, []byte(sources), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) refresh() { refresh(context.Background(), w.st, w.sources, w.f) }

func (w *world) request(method, path string, want int, headers ...string) string {
	w.t.Helper()
	req, err := http.NewRequest(method, w.srv.URL+path, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := w.srv.Client().Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	if resp.StatusCode != want {
		w.t.Fatalf("%s %s: status %d, want %d; body %q", method, path, resp.StatusCode, want, b)
	}
	return string(b)
}

func (w *world) items() []item {
	w.t.Helper()
	list, err := w.st.items("", cursor{}, 1000)
	if err != nil {
		w.t.Fatal(err)
	}
	return list
}

func (w *world) titles() string {
	w.t.Helper()
	var titles []string
	for _, it := range w.items() {
		titles = append(titles, it.Title)
	}
	return strings.Join(titles, "|")
}

var tags = regexp.MustCompile(`<[^>]*>`)

// text is what a reader sees of the page, with single spaces.
func text(page string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tags.ReplaceAllString(page, " "))), " ")
}

func contains(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(got, s) {
			t.Errorf("missing %q in:\n%s", s, got)
		}
	}
}

func lacks(t *testing.T, got string, unwanted ...string) {
	t.Helper()
	for _, s := range unwanted {
		if strings.Contains(got, s) {
			t.Errorf("unwanted %q in:\n%s", s, got)
		}
	}
}

func rss(items ...string) string {
	return `<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/"><channel><title>t</title><link>https://blog.example/</link>` +
		strings.Join(items, "") + `</channel></rss>`
}

func rssItem(id, title string, date time.Time) string {
	pub := ""
	if !date.IsZero() {
		pub = "<pubDate>" + date.Format(time.RFC1123Z) + "</pubDate>"
	}
	return fmt.Sprintf(`<item><guid isPermaLink="false">%s</guid><link>https://blog.example/%s</link><title>%s</title>%s</item>`, id, id, title, pub)
}

const (
	blogURL    = "https://blog.example/feed"
	blogSource = `[{"kind": "blog", "name": "My Blog", "url": "` + blogURL + `"}]`
)

func TestExampleSources(t *testing.T) {
	list, err := loadSources("config/sources.example.json")
	if err != nil || len(list) == 0 {
		t.Fatalf("%v, %v", list, err)
	}
}

func TestParseSourcesErrors(t *testing.T) {
	for _, tt := range []struct{ file, want string }{
		{``, "unexpected end"},
		{"[\n  {\"kind\": \"blog\",}\n]", "line 2:"},
		{`null`, "want a JSON array"},
		{`{}`, "want a JSON array"},
		{`[] []`, "after top-level value"},
		{`[{"kind": "blog", "name": "a", "url": "https://a.example", "nmae": "b"}]`, "unknown field"},
		{`[{"kind": "blog", "url": "https://a.example"}]`, "source 1: name is required"},
		{`[{"kind": "podcast", "name": "a", "url": "https://a.example"}]`, "kind must be"},
		{`[{"kind": "blog", "name": "a"}]`, "url must be"},
		{`[{"kind": "blog", "name": "a", "url": "file:///etc/passwd"}]`, "url must be"},
		{`[{"kind": "bilibili", "name": "b", "url": "https://a.example"}]`, "takes no url"},
		{`[{"kind": "bilibili", "name": "b"}, {"kind": "bilibili", "name": "c"}]`, "source 2 (c): same as source 1"},
	} {
		if _, _, err := parseSources([]byte(tt.file)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want %q", tt.file, err, tt.want)
		}
	}
	if list, _, err := parseSources([]byte(`[]`)); err != nil || len(list) != 0 {
		t.Errorf("empty list: %v, %v", list, err)
	}
}

func TestClean(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"<p>one</p><p>two &amp; <b>th</b>ree</p>", "one two & three"},
		{"中文<b>标题</b>，no space", "中文标题，no space"},
		{"a <script>alert(1)</script>b<SCRIPT src=x>c</ScRiPt >d", "a b d"},
		{"a<style>p{}</style>b<!-- <b>c</b> -->d", "a bd"},
		{`<a title="1 > 0" href='x'>link</a><br/>next`, "link next"},
		{"<p don't>text</p>", "text"},
		{"a <script>never closed", "a"},
		{"a <!-- never closed", "a"},
		{"1 < 2, i<3 and a <- b", "1 < 2, i<3 and a <- b"},
		{"if a <b", "if a"},
		{"&lt;canvas&gt; &#39;tips&#39;&nbsp;here", "<canvas> 'tips' here"},
		{"tab\tnew\n\nline\x00nul\u2028sep", "tab new line nul sep"},
		{"\u202egnp.exe\u202c \u2066x\u2069", "gnp.exe x"},
		{"bad \xff utf8", "bad utf8"},
		{"👩‍💻 ok", "👩‍💻 ok"},
	} {
		if got := clean(tt.in, 100); got != tt.want {
			t.Errorf("clean(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
	if got := clean(strings.Repeat("长", 400), 300); got != strings.Repeat("长", 299)+"…" {
		t.Errorf("not cut by characters: %q", got)
	}
}

func TestSafeLink(t *testing.T) {
	for _, tt := range []struct{ raw, want string }{
		{"https://a.example/x?a=1&b=2", "https://a.example/x?a=1&b=2"},
		{" http://a.example ", "http://a.example"},
		{"/post/1", "https://blog.example/post/1"},
		{"//cdn.example/x", "https://cdn.example/x"},
		{"", ""},
		{"javascript:alert(1)", ""},
		{" JavaScript:alert(1)", ""},
		{"java\nscript:alert(1)", ""},
		{"data:text/html,x", ""},
		{"file:///etc/passwd", ""},
		{"https://", ""},
		{"https://a.example/" + strings.Repeat("x", maxLink), ""},
	} {
		if got := safeLink("https://blog.example/dir/", tt.raw); got != tt.want {
			t.Errorf("safeLink(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}

func TestRSS(t *testing.T) {
	w := newWorld(t, blogSource)
	w.pages[blogURL] = rss(
		`<item><guid>1</guid><link>https://blog.example/1</link><title>A &amp;amp; B</title><dc:creator>Ann</dc:creator>
			<pubDate>Wed, 10 Jun 2026 10:00:00 +0000</pubDate>
			<description><![CDATA[<p>Hello <img src="https://evil.example/x.png" onerror="alert(1)">world</p><script>alert(2)</script>]]></description></item>`,
		`<item><guid>2</guid><link>javascript:alert(3)</link><title>bad link</title></item>`,
		`<item><guid>https://blog.example/3</guid><title>link in the guid</title><pubDate>Wed, 10 Jun 2026 09:00:00 +0000</pubDate></item>`,
		`<item><link>/4</link><description>Only a description</description><pubDate>Wed, 10 Jun 2026 08:00:00 +0000</pubDate></item>`,
	)
	w.refresh()
	list := w.items()
	if len(list) != 3 {
		t.Fatalf("items: %+v", list)
	}
	if it := list[0]; it.Title != "A & B" || it.Author != "Ann" || it.Summary != "Hello world" || !it.Published.Equal(noon.Add(-2*time.Hour)) {
		t.Errorf("item 1: %+v", it)
	}
	if it := list[1]; it.Link != "https://blog.example/3" {
		t.Errorf("item 3: %+v", it)
	}
	if it := list[2]; it.Link != "https://blog.example/4" || it.Title != "Only a description" || it.Summary != "" {
		t.Errorf("item 4: %+v", it)
	}
	page := w.request("GET", "/feed", http.StatusOK)
	contains(t, page, "A &amp; B", `href="https://blog.example/1" target="_blank" rel="noopener noreferrer"`)
	lacks(t, page, "alert(", "javascript:", "evil.example", "<img", "bad link")
}

func TestYouTubeAtom(t *testing.T) {
	const url = youtubeFeed + "UCaaaaaaaaaaaaaaaaaaaaaa"
	w := newWorld(t, `[{"kind": "youtube", "name": "频道", "url": "`+url+`"}]`)
	w.pages[url] = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015" xmlns:media="http://search.yahoo.com/mrss/" xmlns="http://www.w3.org/2005/Atom">
 <title>频道</title>
 <entry>
  <id>yt:video:2wvRG12xP1c</id>
  <title>Go 1.27 新功能 &amp; more</title>
  <link rel="alternate" href="https://www.youtube.com/watch?v=2wvRG12xP1c"/>
  <author><name>频道</name></author>
  <published>2026-06-10T09:00:00+00:00</published>
  <updated>2026-06-10T11:00:00+00:00</updated>
  <media:group><media:title>x</media:title><media:description>First line
Second line</media:description></media:group>
 </entry>
</feed>`
	w.refresh()
	list := w.items()
	if len(list) != 1 {
		t.Fatalf("items: %+v", list)
	}
	if it := list[0]; it.Title != "Go 1.27 新功能 & more" || it.Link != "https://www.youtube.com/watch?v=2wvRG12xP1c" || it.Summary != "First line Second line" {
		t.Errorf("item: %+v", it)
	}
	// The author is the source, so it's named once.
	contains(t, text(w.request("GET", "/feed", http.StatusOK)), "more 频道 · 3h ago First line")
}

func TestHackerNewsBoilerplate(t *testing.T) {
	const url = "https://hnrss.org/frontpage?points=100"
	w := newWorld(t, `[{"kind": "hackernews", "name": "Hacker News", "url": "`+url+`"}]`)
	const end = `<p>Comments URL: <a href="https://news.ycombinator.com/item?id=1">https://news.ycombinator.com/item?id=1</a></p>
<p>Points: 126</p>
<p># Comments: 27</p>
]]></description><pubDate>Wed, 10 Jun 2026 09:00:00 +0000</pubDate><dc:creator>ann</dc:creator></item>`
	w.pages[url] = rss(
		`<item><guid>1</guid><link>https://a.example/</link><title>Article</title><description><![CDATA[
<p>Article URL: <a href="https://a.example/">https://a.example/</a></p>
`+end,
		`<item><guid>2</guid><link>https://news.ycombinator.com/item?id=2</link><title>Tell HN: x</title><description><![CDATA[
<p>First.<p>Second.</p>
<hr>
`+end)
	w.refresh()
	list := w.items()
	if len(list) != 2 || list[0].Summary != "" || list[1].Summary != "First. Second." {
		t.Fatalf("items: %+v", list)
	}
	page := w.request("GET", "/feed", http.StatusOK)
	contains(t, text(page), "ann · Hacker News · 3h ago")
	if n := strings.Count(page, `class="summary"`); n != 1 {
		t.Errorf("%d summaries, want 1:\n%s", n, page)
	}
}

func TestDuplicatesAndReadState(t *testing.T) {
	w := newWorld(t, blogSource)
	w.pages[blogURL] = rss(rssItem("1", "old title", noon.Add(-time.Hour)), rssItem("1", "old title", noon.Add(-time.Hour)), rssItem("2", "other", noon.Add(-2*time.Hour)))
	w.refresh()
	if got := w.titles(); got != "old title|other" {
		t.Fatalf("items: %s", got)
	}
	read := fmt.Sprintf("/feed/%d/read", w.items()[0].ID)
	fragment := w.request("POST", read, http.StatusOK)
	contains(t, fragment, `class="read"`, `hx-swap-oob="true"`, "old title")
	lacks(t, fragment, "hx-post", "<html", "other")
	w.request("POST", read, http.StatusOK)
	w.request("POST", "/feed/999/read", http.StatusNotFound)
	w.request("POST", "/feed/x/read", http.StatusNotFound)
	w.request("POST", fmt.Sprintf("/feed/%d/read", w.items()[1].ID), http.StatusForbidden, "Sec-Fetch-Site", "cross-site")

	w.pages[blogURL] = rss(rssItem("1", "new title", noon), rssItem("2", "other", noon.Add(-2*time.Hour)))
	w.at(noon.Add(time.Hour))
	w.refresh()
	list := w.items()
	if len(list) != 2 || list[0].Title != "new title" || !list[0].Read || list[1].Read || !list[0].Published.Equal(noon.Add(-time.Hour)) {
		t.Fatalf("after the refresh: %+v", list)
	}
	if n := strings.Count(w.request("GET", "/feed", http.StatusOK), `class="read"`); n != 1 {
		t.Errorf("%d read items on the page, want 1", n)
	}
}

func TestSameIDInTwoSources(t *testing.T) {
	w := newWorld(t, `[{"kind": "blog", "name": "a", "url": "https://a.example"}, {"kind": "blog", "name": "b", "url": "https://b.example"}]`)
	w.pages["https://a.example"] = rss(rssItem("1", "from a", noon))
	w.pages["https://b.example"] = rss(rssItem("1", "from b", noon))
	w.refresh()
	if n := len(w.items()); n != 2 {
		t.Errorf("%d items, want 2", n)
	}
}

func TestThirtyDays(t *testing.T) {
	const day = 24 * time.Hour
	w := newWorld(t, blogSource)
	w.pages[blogURL] = rss(
		rssItem("future", "future", noon.Add(5*day)),
		rssItem("undated", "undated", time.Time{}),
		rssItem("recent", "recent", noon.Add(-29*day)),
		rssItem("old", "old", noon.Add(-31*day)),
	)
	w.refresh()
	if got := w.titles(); got != "future|undated|recent" {
		t.Fatalf("items: %s", got)
	}
	if it := w.items()[0]; it.Published.After(noon) {
		t.Errorf("future date kept: %v", it.Published)
	}

	// Two days later "recent" is too old. A new date in the feed doesn't bring it or "old" back.
	w.at(noon.Add(2 * day))
	w.pages[blogURL] = rss(
		rssItem("new", "new", noon.Add(day)),
		rssItem("undated", "undated", time.Time{}),
		rssItem("recent", "recent", noon.Add(-29*day)),
		rssItem("old", "old", noon.Add(-31*day)),
	)
	w.refresh()
	w.pages[blogURL] = strings.ReplaceAll(w.pages[blogURL], noon.Add(-29*day).Format(time.RFC1123Z), noon.Add(day).Format(time.RFC1123Z))
	w.pages[blogURL] = strings.ReplaceAll(w.pages[blogURL], noon.Add(-31*day).Format(time.RFC1123Z), noon.Add(day).Format(time.RFC1123Z))
	w.refresh()
	if got := w.titles(); got != "new|future|undated" {
		t.Errorf("after 2 days: %s", got)
	}

	// The undated item is still in the feed, but was first seen over 30 days ago.
	for _, d := range []time.Duration{31, 32, 90} {
		w.at(noon.Add(d * day))
		w.refresh()
		lacks(t, w.titles(), "undated", "recent", "old")
	}
	var n int
	if err := w.st.db.QueryRow("SELECT COUNT(*) FROM items").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d items left in the database, %v", n, err)
	}
}

func TestOldItemsGoEvenIfTheSourceFails(t *testing.T) {
	w := newWorld(t, blogSource)
	w.pages[blogURL] = rss(rssItem("1", "post", noon))
	w.refresh()
	delete(w.pages, blogURL)
	w.at(noon.Add(31 * 24 * time.Hour))
	contains(t, w.request("GET", "/feed", http.StatusOK), "Nothing new")
	w.refresh()
	var n int
	if err := w.st.db.QueryRow("SELECT COUNT(*) FROM items").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d items left, %v", n, err)
	}
}

func TestBrokenSource(t *testing.T) {
	w := newWorld(t, `[{"kind": "blog", "name": "Bad", "url": "https://bad.example/feed?token=abc"}, {"kind": "blog", "name": "Good", "url": "https://good.example/"}]`)
	const bad = "https://bad.example/feed?token=abc"
	w.pages[bad] = rss(rssItem("1", "bad's post", noon.Add(-time.Hour)))
	w.pages["https://good.example/"] = rss(rssItem("1", "good's post", noon.Add(-time.Hour)))
	w.refresh()
	lacks(t, w.request("GET", "/feed", http.StatusOK), `class="failing"`)

	w.at(noon.Add(3 * time.Hour))
	w.pages["https://good.example/"] = rss(rssItem("2", "good's new post", noon.Add(2*time.Hour)))
	for _, tt := range []struct{ body, want string }{
		{"<!doctype html><p>nope", "got an HTML document"},
		{"<rss><channel><item><title>x", "Bad"},
		{"", "failed to detect feed type"},
		{rss(strings.Repeat(" ", maxResponse)), "over 5 MB"},
	} {
		w.pages[bad] = tt.body
		w.refresh()
		contains(t, text(w.request("GET", "/feed", http.StatusOK)), "bad's post", "good's new post", tt.want, "last worked 3h ago", "refreshed just now")
	}
	delete(w.pages, bad)
	w.refresh()
	page := w.request("GET", "/feed", http.StatusOK)
	contains(t, text(page), "Bad no route to host · last worked 3h ago")
	lacks(t, page+w.log.String(), "token=abc")
	lacks(t, w.request("GET", "/feed?kind=youtube", http.StatusOK), "no route to host")

	w.pages[bad] = rss()
	w.refresh()
	page = w.request("GET", "/feed", http.StatusOK)
	contains(t, page, "bad&#39;s post")
	lacks(t, page, `class="failing"`)
}

func TestManyFailingSourcesCollapse(t *testing.T) {
	var list []string
	for i := range 3 {
		list = append(list, fmt.Sprintf(`{"kind": "blog", "name": "blog %d", "url": "https://%d.example/"}`, i, i))
	}
	w := newWorld(t, "["+strings.Join(list, ",")+"]")
	w.refresh()
	page := w.request("GET", "/feed", http.StatusOK)
	contains(t, page, `<details class="failing">`)
	contains(t, text(page), "3 sources are failing", "blog 0 no route to host · never worked", "blog 2")
}

func TestServerErrorIsRetriedOnce(t *testing.T) {
	w := newWorld(t, blogSource)
	var statuses []int
	w.f.client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		status := statuses[0]
		statuses = statuses[1:]
		return respond(status, rss(rssItem("1", "post", noon))), nil
	})
	statuses = []int{503, 200}
	w.refresh()
	if got := w.titles(); got != "post" {
		t.Errorf("items: %q", got)
	}
	for _, s := range [][]int{{503, 503}, {404}} {
		statuses = s
		w.refresh()
		if len(statuses) != 0 {
			t.Errorf("%v: %d requests not made", s, len(statuses))
		}
		contains(t, text(w.request("GET", "/feed", http.StatusOK)), fmt.Sprintf("HTTP %d", s[0]))
	}
}

func TestTimeout(t *testing.T) {
	w := newWorld(t, blogSource)
	w.f.client.Timeout = time.Millisecond
	w.f.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	w.refresh()
	contains(t, text(w.request("GET", "/feed", http.StatusOK)), "My Blog timed out")
}

func TestParserPanic(t *testing.T) {
	w := newWorld(t, blogSource)
	w.f.client.Transport = roundTrip(func(*http.Request) (*http.Response, error) { panic("boom") })
	w.refresh()
	contains(t, w.request("GET", "/feed", http.StatusOK), "parse the response")
}

func TestSourcesFile(t *testing.T) {
	w := newWorld(t, blogSource)
	w.pages[blogURL] = rss(rssItem("1", "post", noon))
	w.refresh()
	w.request("POST", fmt.Sprintf("/feed/%d/read", w.items()[0].ID), http.StatusOK)

	w.write("[\n{")
	w.pages[blogURL] = rss(rssItem("2", "newer post", noon), rssItem("1", "post", noon))
	w.refresh()
	contains(t, text(w.request("GET", "/feed", http.StatusOK)), "sources file line 2: unexpected end of JSON input", "newer post", "My Blog")

	// After a restart, the last good list comes from the database.
	w.st.setFileError("")
	os.Remove(w.sources)
	w.pages[blogURL] = rss(rssItem("3", "newest post", noon))
	w.refresh()
	contains(t, text(w.request("GET", "/feed", http.StatusOK)), "sources file missing", "sources.example.json", "The previous list stays in use", "newest post")

	// A renamed source keeps its items. A removed one is hidden, and comes back with its read state.
	w.write(strings.Replace(blogSource, "My Blog", "Renamed", 1))
	w.refresh()
	page := text(w.request("GET", "/feed", http.StatusOK))
	contains(t, page, "newer post Renamed ·")
	lacks(t, page, "sources file", "My Blog")
	w.write(`[]`)
	w.refresh()
	contains(t, w.request("GET", "/feed", http.StatusOK), "No sources here yet")
	w.write(blogSource)
	w.refresh()
	if n := strings.Count(w.request("GET", "/feed", http.StatusOK), `class="read"`); n != 1 {
		t.Errorf("%d read items, want 1", n)
	}
}

func TestNoSourcesFileYet(t *testing.T) {
	w := newWorld(t, "")
	os.Remove(w.sources)
	w.refresh()
	page := text(w.request("GET", "/feed", http.StatusOK))
	contains(t, page, "sources file missing: in apps/dash, run cp feed/config/sources.example.json feed/config/sources.json", "No sources here yet")
	lacks(t, page, "no such file", "previous list")

	w.write(blogSource)
	w.pages[blogURL] = rss(rssItem("1", "post", noon))
	w.refresh()
	page = text(w.request("GET", "/feed", http.StatusOK))
	contains(t, page, "post My Blog")
	lacks(t, page, "sources file")
}

func bilibiliWorld(t *testing.T, cookie string) *world {
	w := newWorld(t, `[{"kind": "bilibili", "name": "bilibili"}]`)
	w.f.cookie = cookie
	return w
}

func TestBilibili(t *testing.T) {
	body, err := os.ReadFile("testdata/bilibili.json")
	if err != nil {
		t.Fatal(err)
	}
	w := bilibiliWorld(t, testCookie)
	w.f.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if got := r.URL.String(); got != bilibiliURL {
			t.Errorf("request to %s", got)
		}
		if got := r.Header.Get("Cookie"); got != "SESSDATA="+testCookie {
			t.Errorf("cookie %q", got)
		}
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "Mozilla/5.0") {
			t.Errorf("user agent %q", r.Header.Get("User-Agent"))
		}
		return respond(http.StatusOK, string(body)), nil
	})
	w.refresh()
	list := w.items()
	if len(list) != 2 {
		t.Fatalf("want the 2 videos, got %+v", list)
	}
	want := item{ID: list[0].ID, Title: "老板娘今天是可爱鬼呀！", Link: "https://www.bilibili.com/video/BV1oeWNebEv2/", Author: "青岛LUCIFER",
		Source: "bilibili", Summary: "给老板娘贴睫毛贴了半天 不开心哈哈哈。", Published: time.Unix(1781092800, 0)}
	if list[0] != want {
		t.Errorf("got %+v, want %+v", list[0], want)
	}
	if it := list[1]; it.Link != "https://www.bilibili.com/video/BV1d4421Z7nW/" || it.Summary != "" {
		t.Errorf("video in a collection: %+v", it)
	}
}

func TestBilibiliErrors(t *testing.T) {
	for _, tt := range []struct{ name, cookie, body, want string }{
		{"missing", "", `{"code":0,"data":{"items":[]}}`, "no cookie: set BILIBILI_SESSDATA"},
		{"expired", testCookie, `{"code":-101,"message":"账号未登录","ttl":1}`, "the cookie has expired"},
		{"other code", testCookie, `{"code":-352,"message":"` + testCookie + `"}`, "bilibili returned code -352"},
		{"not JSON", testCookie, testCookie, "doesn&#39;t understand"},
		{"no code", testCookie, `{}`, "doesn&#39;t understand"},
		{"no items", testCookie, `{"code":0,"data":null}`, "doesn&#39;t understand"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := bilibiliWorld(t, tt.cookie)
			requests := 0
			w.f.client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
				requests++
				return respond(http.StatusOK, tt.body), nil
			})
			w.refresh()
			page := w.request("GET", "/feed", http.StatusOK)
			contains(t, page, tt.want)
			lacks(t, page+w.log.String(), "s3cret")
			if tt.cookie == "" && requests != 0 {
				t.Error("request without a cookie")
			}
		})
	}
}

func TestBilibiliCookieStaysPrivate(t *testing.T) {
	for _, target := range []string{"https://evil.example/", "http://api.bilibili.com/x", "https://sub.api.bilibili.com/", bilibiliURL} {
		w := bilibiliWorld(t, testCookie)
		requests := 0
		w.f.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			requests++
			return respond(http.StatusFound, "", "Location", target), nil
		})
		w.refresh()
		if requests != 1 {
			t.Errorf("redirect to %s followed: %d requests", target, requests)
		}
		contains(t, w.request("GET", "/feed", http.StatusOK), "HTTP 302")
	}

	// Broken in every way a request can fail, including a cookie that isn't a valid header value.
	for _, cookie := range []string{testCookie, "s3cret\nvalue"} {
		w := bilibiliWorld(t, cookie)
		w.f.client.Transport = nil
		w.f.client.Timeout = time.Nanosecond
		w.refresh()
		page := w.request("GET", "/feed", http.StatusOK)
		contains(t, page, `class="failing"`)
		b, err := os.ReadFile(databasePath(t, w.st))
		if err != nil {
			t.Fatal(err)
		}
		lacks(t, page+w.log.String()+string(b), "s3cret")
	}
}

func databasePath(t *testing.T, st *Store) string {
	t.Helper()
	var path string
	if err := st.db.QueryRow("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPage(t *testing.T) {
	w := newWorld(t, `[{"kind": "blog", "name": "My Blog", "url": "`+blogURL+`"}, {"kind": "hackernews", "name": "Hacker News", "url": "https://hn.example/"}]`)
	contains(t, w.request("GET", "/feed", http.StatusOK), "No sources here yet")
	list, err := loadSources(w.sources)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.st.setSources(list); err != nil {
		t.Fatal(err)
	}
	contains(t, w.request("GET", "/feed?kind=blog", http.StatusOK), "Fetching for the first time", `hx-get="/feed?kind=blog" hx-trigger="load delay:2s"`)

	var posts []string
	for i := range 120 {
		// Every ten posts share a date.
		posts = append(posts, rssItem(fmt.Sprint(i), fmt.Sprintf("post %d.", i), noon.Add(-time.Duration(i/10)*time.Hour)))
	}
	w.pages[blogURL] = rss(posts...)
	w.pages["https://hn.example/"] = rss(rssItem("x", "story", noon.Add(-time.Minute)))
	w.refresh()

	page := w.request("GET", "/feed", http.StatusOK)
	contains(t, page, "<title>feed</title>", `aria-current="page">all</a>`, "refreshed <time", "story", `hx-trigger="click, auxclick[button==1]"`)
	page = w.request("GET", "/feed?kind=blog", http.StatusOK, "HX-Request", "true", "HX-History-Restore-Request", "true")
	contains(t, page, "<html", `aria-current="page">blogs</a>`)
	lacks(t, page, "story", "autofocus")
	contains(t, w.request("GET", "/feed?kind=youtube", http.StatusOK), "No sources here yet")
	w.request("GET", "/feed?kind=x", http.StatusBadRequest)
	for _, after := range []string{"x", "1", "1-", "1-0", "1-x"} {
		w.request("GET", "/feed?after="+after, http.StatusBadRequest)
	}

	more := regexp.MustCompile(`href="([^"]*)" hx-get="[^"]*" hx-target="closest li"`)
	title := regexp.MustCompile(`post (\d+)\.`)
	url, seen := "/feed?kind=blog", 0
	for _, want := range []int{50, 50, 20} {
		page := w.request("GET", url, http.StatusOK, "HX-Request", "true")
		lacks(t, page, "<html")
		found := title.FindAllStringSubmatch(page, -1)
		if len(found) != want {
			t.Fatalf("%s: %d items, want %d", url, len(found), want)
		}
		for _, m := range found {
			if m[1] != fmt.Sprint(seen) {
				t.Fatalf("%s: got post %s, want %d", url, m[1], seen)
			}
			seen++
		}
		if n := strings.Count(page, "autofocus"); (n == 1) != (seen > 50) {
			t.Errorf("%s: %d items with autofocus", url, n)
		}
		m := more.FindStringSubmatch(page)
		if (m != nil) != (seen < 120) {
			t.Fatalf("%s: show more: %v", url, m)
		}
		if m != nil {
			url = strings.ReplaceAll(m[1], "&amp;", "&")
		}
	}
}

func TestImportYouTube(t *testing.T) {
	const a, b, c = "UCaaaaaaaaaaaaaaaaaaaaaa", "UCbbbbbbbbbbbbbbbbbbbb-_", "UCcccccccccccccccccccccc"
	const file = `[
  {"kind": "hackernews",   "name": "HN & co", "url": "https://hn.example/?a=1&b=2"},
  {
    "url": "https://www.youtube.com/feeds/videos.xml?channel_id=` + a + `",
    "kind": "youtube", "name": "My own name"
  }
]`
	const csv = "\ufeff频道 ID,频道网址,频道名称\n" +
		a + ",http://www.youtube.com/channel/" + a + ",Google\n" +
		b + ",http://www.youtube.com/channel/" + b + ",\"Tom & \"\"Jerry\"\", <3 中文\"\n" +
		b + ",http://www.youtube.com/channel/" + b + ",again\n" +
		c + ",http://www.youtube.com/channel/" + c + ",\n\n"
	out, added, skipped, err := ImportYouTube([]byte(file), strings.NewReader(csv))
	if err != nil || added != 2 || skipped != 2 {
		t.Fatalf("added %d, skipped %d, %v", added, skipped, err)
	}
	want := strings.TrimSuffix(file, "\n]") + `,
  {"kind": "youtube", "name": "Tom & \"Jerry\", <3 中文", "url": "` + youtubeFeed + b + `"},
  {"kind": "youtube", "name": "` + c + `", "url": "` + youtubeFeed + c + `"}
]
`
	if string(out) != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
	if list, _, err := parseSources(out); err != nil || len(list) != 4 {
		t.Errorf("result isn't a valid sources file: %v", err)
	}
	again, added, skipped, err := ImportYouTube(out, strings.NewReader(csv))
	if err != nil || added != 0 || skipped != 4 || string(again) != want {
		t.Errorf("second import: added %d, skipped %d, %v\n%s", added, skipped, err, again)
	}
	noHeader, added, _, err := ImportYouTube([]byte("[]"), strings.NewReader(a+",u,Google\n"))
	if err != nil || added != 1 {
		t.Errorf("no header: %s, %v", noHeader, err)
	}

	for _, tt := range []struct{ file, csv, want string }{
		{`[{]`, csv, "sources file"},
		{file, "", "no channels"},
		{file, "Channel Id,Channel Url,Channel Title\n", "no channels"},
		{file, "header\nnot-an-id,x,y\n", "row 2"},
	} {
		if out, _, _, err := ImportYouTube([]byte(tt.file), strings.NewReader(tt.csv)); err == nil || !strings.Contains(err.Error(), tt.want) || out != nil {
			t.Errorf("%q: %v, want %q", tt.csv, err, tt.want)
		}
	}
}
