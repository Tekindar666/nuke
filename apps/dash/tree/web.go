package tree

import (
	"bytes"
	"embed"
	"errors"
	"html/template"
	"log"
	"net/http"
	"strconv"
)

//go:embed templates/*.html
var templateFS embed.FS

var funcs = template.FuncMap{
	"runs": Runs,
}

// Register adds the garden page (GET /tree) and topic toggles (POST /tree/{goal}/{topic}) to mux.
// layout must define "top" (called with the page title) and "bottom"; it is cloned, not changed.
func Register(mux *http.ServeMux, st *Store, layout *template.Template) {
	t := template.Must(layout.Clone())
	t = template.Must(t.Funcs(funcs).ParseFS(templateFS, "templates/*.html"))
	h := &web{st: st, tmpl: t}
	mux.HandleFunc("GET /tree", h.page)
	mux.HandleFunc("POST /tree/{goal}/{topic}", h.toggle)
}

type plotView struct {
	Index int
	Goal  Goal
	Done  int
	Total int
	Plant []string
}

func newPlot(i int, g Goal) plotView {
	done := g.NumDone()
	return plotView{Index: i, Goal: g, Done: done, Total: len(g.Topics), Plant: Plant(done, len(g.Topics))}
}

type pageView struct {
	Plots []plotView
	Error string
}

type web struct {
	st   *Store
	tmpl *template.Template
}

func (h *web) page(w http.ResponseWriter, r *http.Request) {
	p, err := h.st.Load()
	if err != nil {
		log.Printf("tree: %v", err)
		h.render(w, http.StatusInternalServerError, "tree", pageView{Error: err.Error()})
		return
	}
	v := pageView{Plots: make([]plotView, len(p.Goals))}
	for i, g := range p.Goals {
		v.Plots[i] = newPlot(i, g)
	}
	h.render(w, http.StatusOK, "tree", v)
}

func (h *web) toggle(w http.ResponseWriter, r *http.Request) {
	g, errG := strconv.Atoi(r.PathValue("goal"))
	t, errT := strconv.Atoi(r.PathValue("topic"))
	if errG != nil || errT != nil {
		http.NotFound(w, r)
		return
	}
	goal, err := h.st.Toggle(g, t, r.FormValue("name"))
	if errors.Is(err, errStale) {
		w.Header().Set("HX-Refresh", "true")
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		log.Printf("tree: toggle %d/%d: %v", g, t, err)
		h.render(w, http.StatusInternalServerError, "plot-error", err.Error())
		return
	}
	h.render(w, http.StatusOK, "plot", newPlot(g, goal))
}

// render executes into a buffer first, so a template error can still become a 500.
func (h *web) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := h.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("tree: render %s: %v", name, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}
