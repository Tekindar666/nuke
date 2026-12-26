package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type collector struct {
	awURL, dashURL, device string
	dryRun                 bool
	client                 *http.Client
	now                    func() time.Time
	host                   func() (string, error)
	out                    io.Writer
}

type bucket struct {
	Type     string `json:"type"`
	Hostname string `json:"hostname"`
}

type picked struct {
	window, afk []string
	web         map[string][]string // browser name to bucket ids
}

// pick finds this machine's buckets.
func pick(buckets map[string]bucket, host string) (picked, error) {
	p := picked{web: map[string][]string{}}
	var others []string
	for id, b := range buckets {
		if strings.Contains(id, "-synced-from-") {
			continue
		}
		local := sameHost(b.Hostname, host)
		switch {
		case b.Type == "currentwindow" && local:
			p.window = append(p.window, id)
		case b.Type == "afkstatus" && local:
			p.afk = append(p.afk, id)
		// The browser extension says "unknown" when it couldn't ask the server for the hostname.
		case b.Type == "web.tab.current" && (local || b.Hostname == "unknown"):
			name := browserName(id)
			p.web[name] = append(p.web[name], id)
		case b.Type == "currentwindow":
			others = append(others, b.Hostname)
		}
	}
	if len(p.window) == 0 {
		slices.Sort(others)
		return p, fmt.Errorf("ActivityWatch has no window data for host %q (other hosts: %q)", host, others)
	}
	if len(p.afk) == 0 {
		return p, fmt.Errorf("ActivityWatch has no afk data for host %q", host)
	}
	return p, nil
}

// sameHost compares the part before the first dot: macOS changes the rest with the network
// (mac.local, mac.lan).
func sameHost(a, b string) bool {
	a, _, _ = strings.Cut(a, ".")
	b, _, _ = strings.Cut(b, ".")
	return a != "" && strings.EqualFold(a, b)
}

// browserName reads the browser from a web bucket id like "aw-watcher-web-chrome_myhost".
// The id is the only place the extension puts it.
func browserName(id string) string {
	id, _, _ = strings.Cut(id, "_")
	return strings.ToLower(id[strings.LastIndex(id, "-")+1:])
}

func (c *collector) load(ctx context.Context, host string, s span) (activity, error) {
	var buckets map[string]bucket
	if err := c.get(ctx, "/api/0/buckets/", &buckets); err != nil {
		return activity{}, err
	}
	p, err := pick(buckets, host)
	if err != nil {
		return activity{}, err
	}
	windows, err := c.events(ctx, p.window, s)
	if err != nil {
		return activity{}, err
	}
	afk, err := c.events(ctx, p.afk, s)
	if err != nil {
		return activity{}, err
	}
	tabs := map[string][]event{}
	for name, ids := range p.web {
		if tabs[name], err = c.events(ctx, ids, s); err != nil {
			return activity{}, err
		}
	}
	return newActivity(windows, afk, tabs), nil
}

func (c *collector) events(ctx context.Context, ids []string, s span) ([]event, error) {
	q := url.Values{"start": {s.start.UTC().Format(time.RFC3339)}, "end": {s.end.UTC().Format(time.RFC3339)}}
	var events []event
	for _, id := range ids {
		// Only the fields used here are read. The title stays raw JSON unless the app is Rex.
		var raw []struct {
			Timestamp time.Time `json:"timestamp"`
			Duration  float64   `json:"duration"`
			Data      struct {
				App       string          `json:"app"`
				Title     json.RawMessage `json:"title"`
				Status    string          `json:"status"`
				URL       string          `json:"url"`
				Audible   bool            `json:"audible"`
				Incognito bool            `json:"incognito"`
			} `json:"data"`
		}
		if err := c.get(ctx, "/api/0/buckets/"+url.PathEscape(id)+"/events?"+q.Encode(), &raw); err != nil {
			return nil, err
		}
		for _, r := range raw {
			e := event{
				span:    span{r.Timestamp, r.Timestamp.Add(time.Duration(max(r.Duration, 0) * float64(time.Second)))},
				app:     appName(r.Data.App),
				active:  r.Data.Status == "not-afk",
				audible: r.Data.Audible,
			}
			if e.app == "Rex" {
				var title string
				// A title that isn't text stays "", which has no program. The error could quote it, so it's dropped.
				_ = json.Unmarshal(r.Data.Title, &title)
				e.program = rexProgram(title)
			}
			if !r.Data.Incognito {
				e.domain = domain(r.Data.URL)
			}
			events = append(events, e)
		}
	}
	return events, nil
}

func (c *collector) get(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(c.awURL, "/")+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("ActivityWatch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ActivityWatch: %s for %s", resp.Status, req.URL.Path)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("ActivityWatch: decode %s: %w", req.URL.Path, err)
	}
	return nil
}

// statusError means dash answered, but refused the day.
type statusError string

func (e statusError) Error() string { return string(e) }

func (c *collector) send(ctx context.Context, day string, rows []row) error {
	u := strings.TrimRight(c.dashURL, "/") + "/api/screentime/" + url.PathEscape(c.device) + "/" + day
	body, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	if c.dryRun {
		_, err := fmt.Fprintf(c.out, "PUT %s\n%s\n\n", u, bytes.ReplaceAll(body, []byte("},{"), []byte("},\n {")))
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "PUT", u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("dash: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return statusError(fmt.Sprintf("dash: %s for %s: %s", resp.Status, day, strings.TrimSpace(string(msg))))
	}
	return nil
}
