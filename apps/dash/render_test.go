package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func monthLabels(v HeatmapView) map[int]string {
	labels := map[int]string{}
	for i, w := range v.Weeks {
		if w.Month != "" {
			labels[i] = w.Month
		}
	}
	return labels
}

func TestMonthLabelsOnColumnsStartingAMonth(t *testing.T) {
	today := time.Date(2025, time.December, 20, 12, 0, 0, 0, time.UTC)
	v := buildView(Heatmap{Source: "github"}, today)

	if len(v.Weeks) != 53 {
		t.Fatalf("weeks = %d, want 53", len(v.Weeks))
	}
	for i, w := range v.Weeks {
		if w.Month == "" {
			continue
		}
		sunday, err := time.Parse("2006-01-02", w.Days[0].Date)
		if err != nil {
			t.Fatal(err)
		}
		if got := sunday.Format("Jan"); got != w.Month {
			t.Errorf("week %d (%s) labeled %q, want %q", i, w.Days[0].Date, w.Month, got)
		}
		if i > 0 && sunday.AddDate(0, 0, -7).Month() == sunday.Month() {
			t.Errorf("week %d (%s) labeled but doesn't start a month", i, w.Days[0].Date)
		}
	}

	labels := monthLabels(v)
	// Starts Sunday Dec 15 2024: 3 weeks of Dec, so it fits. Jan 2025 starts at week 3.
	// The current Dec starts Sunday Dec 7 (week 51) with only 2 weeks left, so it's skipped.
	want := map[int]string{0: "Dec", 3: "Jan", 51: ""}
	for i, m := range want {
		if labels[i] != m {
			t.Errorf("week %d label = %q, want %q", i, labels[i], m)
		}
	}
	if len(labels) != 12 {
		t.Errorf("labels = %v, want 12", labels)
	}
}

func TestMonthLabelsNeverCrowd(t *testing.T) {
	day := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)
	for range 2 * 366 {
		v := buildView(Heatmap{}, day)
		last := -minLabelWeeks
		for i, w := range v.Weeks {
			if w.Month == "" {
				continue
			}
			if i-last < minLabelWeeks {
				t.Fatalf("today %s: labels at weeks %d and %d", day.Format("2006-01-02"), last, i)
			}
			last = i
		}
		if len(v.Weeks)-last < minLabelWeeks {
			t.Fatalf("today %s: last label at week %d of %d", day.Format("2006-01-02"), last, len(v.Weeks))
		}
		day = day.AddDate(0, 0, 1)
	}
}

func TestMonthLabelsAcrossNewYear(t *testing.T) {
	today := time.Date(2026, time.January, 3, 0, 0, 0, 0, time.UTC)
	labels := monthLabels(buildView(Heatmap{}, today))

	var order []string
	for i := range 53 {
		if m, ok := labels[i]; ok {
			order = append(order, m)
		}
	}
	// Starts Sunday Dec 29 2024, so Dec 2024 is a 1-week stub and gets no label.
	// The last column starts Sunday Dec 28, so Jan 2026 has no column of its own yet.
	got := strings.Join(order, " ")
	want := "Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec"
	if got != want {
		t.Errorf("labels = %q, want %q", got, want)
	}
}

func TestHeatmapRendersMonthRow(t *testing.T) {
	today := time.Date(2025, time.December, 21, 0, 0, 0, 0, time.UTC)
	var b strings.Builder
	if err := templates.ExecuteTemplate(&b, "heatmap", buildView(Heatmap{Source: "github"}, today)); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	if n := strings.Count(html, `class="month"`); n != 53 {
		t.Errorf("month slots = %d, want one per week (53)", n)
	}
	if !strings.Contains(html, `<span class="month">Jan</span>`) {
		t.Error("missing Jan label")
	}
}

func TestPagesSplitActivityAndServer(t *testing.T) {
	for _, c := range []struct {
		path    string
		handler http.HandlerFunc
		current string
		has     []string
		hasNot  []string
	}{
		{"/", handleIndex, `href="/" aria-current="page"`, []string{`hx-get="/heatmap/github"`}, []string{"/server/", "/docker"}},
		{"/server", handleServerPage, `href="/server" aria-current="page"`,
			[]string{`hx-get="/server/usage" hx-trigger="load, every 5s"`, `hx-get="/docker"`, `hx-get="/server/ports"`},
			[]string{"/heatmap/"}},
	} {
		rec := httptest.NewRecorder()
		c.handler(rec, httptest.NewRequest("GET", c.path, nil))
		body := rec.Body.String()
		if strings.Count(body, `aria-current="page"`) != 1 || !strings.Contains(body, c.current) {
			t.Errorf("%s: want only %s current", c.path, c.current)
		}
		for _, s := range c.has {
			if !strings.Contains(body, s) {
				t.Errorf("%s: missing %q", c.path, s)
			}
		}
		for _, s := range c.hasNot {
			if strings.Contains(body, s) {
				t.Errorf("%s: has %q", c.path, s)
			}
		}
	}
}
