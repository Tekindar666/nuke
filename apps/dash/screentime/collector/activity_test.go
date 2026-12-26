package main

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// at returns a time on a fixed UTC day, from "15:04" or "15:04:05".
func at(t *testing.T, clock string) time.Time {
	t.Helper()
	if len(clock) == len("15:04") {
		clock += ":00"
	}
	v, err := time.Parse(time.DateTime, "2026-06-10 "+clock)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func during(t *testing.T, start, end string) span {
	t.Helper()
	return span{at(t, start), at(t, end)}
}

func wholeDay(t *testing.T) span {
	t.Helper()
	return span{at(t, "00:00"), at(t, "00:00").Add(24 * time.Hour)}
}

func TestRows(t *testing.T) {
	win := func(app, start, end string) event { return event{span: during(t, start, end), app: app} }
	here := func(start, end string) event { return event{span: during(t, start, end), active: true} }
	away := func(start, end string) event { return event{span: during(t, start, end)} }
	tab := func(domain, start, end string) event { return event{span: during(t, start, end), domain: domain} }
	audible := func(e event) event { e.audible = true; return e }

	tests := []struct {
		name    string
		windows []event
		afk     []event
		tabs    map[string][]event
		want    []row
	}{
		{
			name:    "away time doesn't count",
			windows: []event{win("Code", "10:00", "11:00")},
			afk:     []event{here("09:00", "10:20"), away("10:20", "10:50"), here("10:50", "12:00")},
			want:    []row{{"Code", "", 30 * 60}},
		},
		{
			name:    "an audible tab counts while away, only when its browser is focused",
			windows: []event{win("Google Chrome", "10:00", "11:00"), win("Code", "11:00", "12:00")},
			afk:     []event{here("10:00", "10:10"), away("10:10", "12:00")},
			tabs:    map[string][]event{"chrome": {audible(tab("youtube.com", "10:00", "10:40")), tab("github.com", "10:40", "11:00"), audible(tab("youtube.com", "11:00", "12:00"))}},
			want:    []row{{"Google Chrome", "youtube.com", 40 * 60}},
		},
		{
			name:    "an audible incognito tab counts without a domain",
			windows: []event{win("chrome", "10:00", "10:30")},
			afk:     []event{away("10:00", "10:30")},
			tabs:    map[string][]event{"chrome": {audible(tab("", "10:00", "10:30"))}},
			want:    []row{{"chrome", "", 30 * 60}},
		},
		{
			name:    "browser time splits by domain and the rest has no detail",
			windows: []event{win("firefox", "10:00", "11:00"), win("Code", "11:00", "11:30")},
			afk:     []event{here("10:00", "11:30")},
			tabs:    map[string][]event{"firefox": {tab("a.com", "09:00", "10:15"), tab("", "10:15", "10:20"), tab("b.com", "10:30", "11:20")}},
			want:    []row{{"Code", "", 30 * 60}, {"firefox", "b.com", 30 * 60}, {"firefox", "", 15 * 60}, {"firefox", "a.com", 15 * 60}},
		},
		{
			name:    "another browser's tabs aren't used",
			windows: []event{win("Safari", "10:00", "11:00")},
			afk:     []event{here("10:00", "11:00")},
			tabs:    map[string][]event{"chrome": {audible(tab("a.com", "10:00", "11:00"))}},
			want:    []row{{"Safari", "", 60 * 60}},
		},
		{
			name:    "duplicates and overlaps count once",
			windows: []event{win("Code", "10:00", "11:00"), win("Code", "10:00", "11:00"), win("Slack", "10:30", "10:40"), win("Code", "10:50", "11:10")},
			afk:     []event{here("10:00", "10:45"), here("10:00", "10:45"), here("10:30", "12:00")},
			want:    []row{{"Code", "", 60 * 60}, {"Slack", "", 10 * 60}},
		},
		{
			name:    "overlapping tabs count once",
			windows: []event{win("chrome", "10:00", "11:00")},
			afk:     []event{here("10:00", "11:00")},
			tabs:    map[string][]event{"chrome": {tab("a.com", "10:00", "10:40"), tab("a.com", "10:00", "10:40"), tab("b.com", "10:30", "11:00")}},
			want:    []row{{"chrome", "a.com", 30 * 60}, {"chrome", "b.com", 30 * 60}},
		},
		{
			name:    "short gaps between polls are filled, longer ones aren't",
			windows: []event{win("A", "10:00", "10:00"), win("B", "10:00:02", "10:01"), win("C", "10:01:06", "10:02")},
			afk:     []event{here("10:00", "11:00")},
			want:    []row{{"B", "", 58}, {"C", "", 54}, {"A", "", 2}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := newActivity(tt.windows, tt.afk, tt.tabs).rows(wholeDay(t))
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %v\nwant %v", got, tt.want)
			}
		})
	}
}

func TestRowsSplitAtMidnight(t *testing.T) {
	midnight := at(t, "00:00").Add(24 * time.Hour)
	s := span{midnight.Add(-time.Hour), midnight.Add(30 * time.Minute)}
	a := newActivity([]event{{span: s, app: "chrome"}}, []event{{span: s, active: true}},
		map[string][]event{"chrome": {{span: s, domain: "a.com"}}})
	for _, tt := range []struct {
		day  span
		want float64
	}{
		{span{midnight.Add(-24 * time.Hour), midnight}, 3600},
		{span{midnight, midnight.Add(24 * time.Hour)}, 1800},
	} {
		if got := a.rows(tt.day); !reflect.DeepEqual(got, []row{{"chrome", "a.com", tt.want}}) {
			t.Errorf("%v: %v, want %v seconds", tt.day, got, tt.want)
		}
	}
}

func TestLastDays(t *testing.T) {
	load := func(name string) *time.Location {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		return loc
	}
	la := load("America/Los_Angeles")
	tests := []struct {
		name  string
		now   time.Time
		day   string
		hours float64
	}{
		{"spring forward", time.Date(2026, 3, 9, 0, 30, 0, 0, la), "2026-03-08", 23},
		{"fall back", time.Date(2026, 11, 2, 23, 30, 0, 0, la), "2026-11-01", 25},
		{"no midnight", time.Date(2024, 9, 9, 12, 0, 0, 0, load("America/Santiago")), "2024-09-08", 23},
		{"month boundary", time.Date(2026, 3, 1, 12, 0, 0, 0, la), "2026-02-28", 24},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			days := lastDays(tt.now, numDays)
			if len(days) != numDays {
				t.Fatalf("%d days", len(days))
			}
			if today := days[len(days)-1]; today.name != tt.now.Format(time.DateOnly) || tt.now.Before(today.start) || !tt.now.Before(today.end) {
				t.Errorf("last day %v doesn't hold now", today)
			}
			for i, d := range days {
				if i > 0 && !d.start.Equal(days[i-1].end) {
					t.Errorf("%s doesn't start where %s ends", d.name, days[i-1].name)
				}
				if d.start.Format(time.DateOnly) != d.name {
					t.Errorf("%s starts at %v", d.name, d.start)
				}
				want := 24.0
				if d.name == tt.day {
					want = tt.hours
				}
				if got := d.length().Hours(); got != want {
					t.Errorf("%s has %v hours, want %v", d.name, got, want)
				}
			}
		})
	}
}

// A window focused all day long never gets more or less than the day has.
func TestRowsOnLongAndShortDays(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		now  time.Time
		want float64
	}{
		{time.Date(2026, 3, 8, 12, 0, 0, 0, la), 23 * 3600},
		{time.Date(2026, 11, 1, 12, 0, 0, 0, la), 25 * 3600},
	} {
		always := span{tt.now.AddDate(0, 0, -3), tt.now.AddDate(0, 0, 3)}
		a := newActivity([]event{{span: always, app: "Code"}}, []event{{span: always, active: true}}, nil)
		days := lastDays(tt.now, 1)
		if got := a.rows(days[0].span); !reflect.DeepEqual(got, []row{{"Code", "", tt.want}}) {
			t.Errorf("%s: %v, want %v seconds", days[0].name, got, tt.want)
		}
	}
}

func TestDomain(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.YouTube.com/watch?v=secret":  "youtube.com",
		"http://localhost:5600/#/timeline":        "localhost",
		"https://user:pass@example.com/a":         "example.com",
		"https://example.com/100%zz":              "example.com",
		"https://example.com?q=1":                 "example.com",
		"HTTPS://docs.example.com":                "docs.example.com",
		"https://bücher.example/x":                "bücher.example",
		"chrome://settings/passwords":             "",
		"file:///home/ed/private.pdf":             "",
		"about:blank":                             "",
		"chrome-extension://abc/https://evil.com": "",
		"": "",
	} {
		if got := domain(in); got != want {
			t.Errorf("domain(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAppName(t *testing.T) {
	for in, want := range map[string]string{
		"chrome.exe": "chrome", "Code.EXE": "Code", "Google Chrome": "Google Chrome", "exe": "exe", ".exe": "unknown", " ": "unknown",
	} {
		if got := appName(in); got != want {
			t.Errorf("appName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRexProgram(t *testing.T) {
	long := strings.Repeat("a", 32)
	for in, want := range map[string]string{
		"nvim · nuke":             "nvim",
		"zsh · ~":                 "zsh",
		"g++-14.2_x · my folder":  "g++-14.2_x",
		"node · a · b":            "node",
		long + " · x":             long,
		"π - nuke":                "pi",
		"π - fix the bug - nuke":  "pi",
		"π - rex · split - nuke":  "pi",
		"⠋ π - nuke":              "pi",
		"⠋ π - fix - nuke":        "pi",
		"✔\ufe0f π - nuke":        "pi",
		"●π - nuke":               "pi",
		"":                        "",
		"nvim":                    "",
		"Rex":                     "",
		"nvim - nuke":             "",
		"nvim·nuke":               "",
		"nvim • nuke":             "",
		" · nuke":                 "",
		" nvim · nuke":            "",
		long + "a · x":            "",
		"nvim secret.txt · nuke":  "",
		"TOKEN=abc curl · nuke":   "",
		"/usr/bin/nvim · nuke":    "",
		"~/bin/run · nuke":        "",
		"https://a.com/x · nuke":  "",
		"ed@host:~/nuke · nuke":   "",
		"café · nuke":             "",
		"nvim\nsecret · nuke":     "",
		"secret\nnvim · nuke":     "",
		"nuke π - nuke":           "",
		"x π - nuke":              "",
		"⠋⠋ π - nuke":             "",
		"π":                       "",
		"pi - nuke":               "",
		"about π - and more math": "",
	} {
		if got := rexProgram(in); got != want {
			t.Errorf("rexProgram(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBrowserTabs(t *testing.T) {
	a := activity{tabs: map[string][]event{}}
	for _, name := range []string{"chrome", "firefox", "edge", "zen", "safari"} {
		a.tabs[name] = []event{{domain: name}}
	}
	for app, want := range map[string]string{
		"Google Chrome": "chrome", "chrome": "chrome", "Google Chrome Canary": "chrome", "Arc": "chrome", "Vivaldi": "chrome",
		"msedge": "edge", "Microsoft Edge": "edge", "Safari": "safari", "zen": "zen", "Floorp": "firefox",
		"Firefox Developer Edition": "firefox", "Brave Browser": "", "Archive Utility": "", "Code": "",
	} {
		got := ""
		if tabs := a.browserTabs(app); tabs != nil {
			got = tabs[0].domain
		}
		if got != want {
			t.Errorf("%s uses the tabs of %q, want %q", app, got, want)
		}
	}
}
