package main

import (
	"embed"
	"html/template"
	"log"
	"net/http"
	"slices"
	"time"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// newLayout parses the page shell ("top" and "bottom") shared with the projects package.
// section picks the active pill in the header nav.
func newLayout(section string) *template.Template {
	return template.Must(template.New("").Funcs(template.FuncMap{
		"section": func() string { return section },
	}).ParseFS(templateFS, "templates/layout.html"))
}

// dashTemplates parses dash's pages and fragments on the layout with section's nav pill active.
func dashTemplates(section string) *template.Template {
	return template.Must(newLayout(section).ParseFS(templateFS, "templates/*.html"))
}

// templates renders the activity page and every fragment; serverPage only the server page.
var (
	templates  = dashTemplates("activity")
	serverPage = dashTemplates("server")
)

type SourceInfo struct {
	ID    string
	Title string
	Unit  string
}

// Display order on the page.
var sources = []SourceInfo{
	{ID: "github", Title: "GitHub", Unit: "contributions"},
	{ID: "leetcode", Title: "LeetCode", Unit: "submissions"},
	{ID: "opengym", Title: "Gym", Unit: "minutes"},
}

type Cell struct {
	Date     string
	Activity int
	Level    int
}

// Month is the label above the column, empty when the column doesn't start a labeled month.
type Week struct {
	Month string
	Days  []Cell
}

type HeatmapView struct {
	Source   SourceInfo
	Weeks    []Week
	Total    int
	LastSync time.Time
}

func sourceInfo(id string) SourceInfo {
	for _, s := range sources {
		if s.ID == id {
			return s
		}
	}
	return SourceInfo{ID: id, Title: id, Unit: "activity"}
}

// Last 53 weeks ending today, columns start on Sunday. Days missing from h count as 0.
func buildView(h Heatmap, today time.Time) HeatmapView {
	counts := make(map[string]int, len(h.Daily))
	for _, day := range h.Daily {
		counts[day.Date] += day.Activity
	}

	// calendar math in UTC so DST changes can't skip or repeat a day
	end := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	start := end.AddDate(0, 0, -52*7)
	start = start.AddDate(0, 0, -int(start.Weekday()))

	var cells []Cell
	var active []int
	total := 0
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		date := d.Format("2006-01-02")
		count := counts[date]
		cells = append(cells, Cell{Date: date, Activity: count})
		if count > 0 {
			active = append(active, count)
		}
		total += count
	}

	q := quartiles(active)
	var weeks []Week
	for i := 0; i < len(cells); i += 7 {
		days := cells[i:min(i+7, len(cells))]
		for j := range days {
			days[j].Level = level(days[j].Activity, q)
		}
		weeks = append(weeks, Week{Days: days})
	}
	labelMonths(weeks, start)

	return HeatmapView{
		Source:   sourceInfo(h.Source),
		Weeks:    weeks,
		Total:    total,
		LastSync: h.LastSync,
	}
}

// A label needs this many columns before the next label (or the grid's end) to fit without overlap
// when columns are at their narrowest.
const minLabelWeeks = 3

// labelMonths labels each column whose Sunday starts a new month (and the first column), like GitHub.
// Months too short to fit their label, usually the partial first and last ones, stay unlabeled.
func labelMonths(weeks []Week, start time.Time) {
	var starts []int
	for i := range weeks {
		sunday := start.AddDate(0, 0, 7*i)
		if i == 0 || sunday.Month() != start.AddDate(0, 0, 7*(i-1)).Month() {
			starts = append(starts, i)
		}
	}
	for k, i := range starts {
		next := len(weeks)
		if k+1 < len(starts) {
			next = starts[k+1]
		}
		if next-i >= minLabelWeeks {
			weeks[i].Month = start.AddDate(0, 0, 7*i).Format("Jan")
		}
	}
}

// The 25th, 50th and 75th percentile of the active days' counts.
// Splitting by quartiles (like GitHub) keeps one huge day from making every other day pale.
func quartiles(active []int) [3]int {
	if len(active) == 0 {
		return [3]int{}
	}
	sorted := slices.Clone(active)
	slices.Sort(sorted)
	at := func(p float64) int {
		return sorted[int(p*float64(len(sorted)-1))]
	}
	return [3]int{at(0.25), at(0.5), at(0.75)}
}

// Level 0-4: 0 for no activity, otherwise which quartile the count falls in.
func level(count int, q [3]int) int {
	switch {
	case count <= 0:
		return 0
	case count <= q[0]:
		return 1
	case count <= q[1]:
		return 2
	case count <= q[2]:
		return 3
	default:
		return 4
	}
}

func writeHeatmap(w http.ResponseWriter, h Heatmap) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := templates.ExecuteTemplate(w, "heatmap", buildView(h, time.Now())); err != nil {
		log.Printf("heatmap %s: render: %v", h.Source, err)
	}
}

func writeHeatmapError(w http.ResponseWriter, source string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadGateway)
	if err := templates.ExecuteTemplate(w, "heatmap-error", sourceInfo(source)); err != nil {
		log.Printf("heatmap %s: render error: %v", source, err)
	}
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := templates.ExecuteTemplate(w, "index", sources); err != nil {
		log.Printf("index: render: %v", err)
	}
}
