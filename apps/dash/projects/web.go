package projects

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

//go:embed templates/*.html
var templateFS embed.FS

// Default goldmark settings: raw HTML in the brief is not rendered.
var md = goldmark.New(goldmark.WithExtensions(extension.GFM))

var funcs = template.FuncMap{
	"label":    statusLabel,
	"reltime":  func(t time.Time) string { return relTime(t, time.Now()) },
	"fulltime": func(t time.Time) string { return t.Format("2006-01-02 15:04") },
	"markdown": renderMarkdown,
	"statuses": func() []string { return statuses },
}

// Register adds the web UI (/projects/...) and the agent API (/api/...) to mux.
// layout must define "top" (called with the page title) and "bottom". Each page is
// wrapped in them; layout itself is cloned, not changed.
func Register(mux *http.ServeMux, st *Store, layout *template.Template) {
	t := template.Must(layout.Clone())
	t = template.Must(t.Funcs(funcs).ParseFS(templateFS, "templates/*.html"))
	registerAPI(mux, st)
	registerWeb(mux, st, t)
}

func statusLabel(s string) string {
	if s == "done" {
		return "done (maintaining)"
	}
	return s
}

func relTime(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case t.Year() == now.Year():
		return t.Format("Jan 2")
	default:
		return t.Format("Jan 2, 2006")
	}
}

func renderMarkdown(src string) template.HTML {
	var buf bytes.Buffer
	if err := md.Convert([]byte(src), &buf); err != nil {
		log.Printf("markdown: %v", err)
		return template.HTML(template.HTMLEscapeString(src))
	}
	return template.HTML(buf.String())
}

type listView struct {
	Filter   string
	Projects []Meta
}

type newView struct {
	Name, Status, Repo, Error string
}

type metaView struct {
	Meta
	Error string
}

type web struct {
	st   *Store
	tmpl *template.Template
}

func registerWeb(mux *http.ServeMux, st *Store, tmpl *template.Template) {
	h := &web{st: st, tmpl: tmpl}
	mux.HandleFunc("GET /projects", func(w http.ResponseWriter, r *http.Request) {
		filter := r.URL.Query().Get("status")
		projects, err := st.list(filter)
		if err != nil {
			writeError(w, err)
			return
		}
		if filter == "" {
			kept := projects[:0]
			for _, p := range projects {
				if p.Status != "archived" {
					kept = append(kept, p)
				}
			}
			projects = kept
		}
		name := "index"
		// htmx filter clicks only need the list; history restores need the whole page.
		if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true" {
			name = "projects"
		}
		w.Header().Set("Vary", "HX-Request")
		h.render(w, http.StatusOK, name, listView{Filter: filter, Projects: projects})
	})

	mux.HandleFunc("GET /projects/new", func(w http.ResponseWriter, r *http.Request) {
		h.render(w, http.StatusOK, "new", newView{Status: "idea"})
	})

	mux.HandleFunc("POST /projects/new", func(w http.ResponseWriter, r *http.Request) {
		v := newView{Name: r.FormValue("name"), Status: r.FormValue("status"), Repo: r.FormValue("repo")}
		m, err := st.create(v.Name, v.Status, v.Repo, nil)
		if err != nil {
			v.Error = err.Error()
			h.render(w, errorStatus(err), "new", v)
			return
		}
		http.Redirect(w, r, "/projects/"+m.Slug, http.StatusSeeOther)
	})

	mux.HandleFunc("GET /projects/{slug}", func(w http.ResponseWriter, r *http.Request) {
		p, err := st.get(r.PathValue("slug"))
		if err != nil {
			writeError(w, err)
			return
		}
		p.Progress = ""
		h.render(w, http.StatusOK, "project", p)
	})

	mux.HandleFunc("DELETE /projects/{slug}", func(w http.ResponseWriter, r *http.Request) {
		if err := st.delete(r.PathValue("slug")); err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("HX-Redirect", "/projects")
	})

	mux.HandleFunc("GET /projects/{slug}/meta", h.metaFragment("meta"))
	mux.HandleFunc("GET /projects/{slug}/meta/edit", h.metaFragment("meta-edit"))

	mux.HandleFunc("PUT /projects/{slug}/meta", func(w http.ResponseWriter, r *http.Request) {
		slug := r.PathValue("slug")
		name, status, repo := r.FormValue("name"), r.FormValue("status"), r.FormValue("repo")
		m, err := st.update(slug, metaPatch{Name: &name, Status: &status, Repo: &repo})
		if err != nil {
			if errorStatus(err) != http.StatusBadRequest {
				writeError(w, err)
				return
			}
			h.render(w, http.StatusBadRequest, "meta-edit", metaView{
				Meta:  Meta{Slug: slug, Name: name, Status: status, Repo: repo},
				Error: err.Error(),
			})
			return
		}
		h.render(w, http.StatusOK, "meta-saved", metaView{Meta: m})
	})

	mux.HandleFunc("GET /projects/{slug}/brief", h.briefFragment("brief"))
	mux.HandleFunc("GET /projects/{slug}/brief/edit", h.briefFragment("brief-edit"))

	mux.HandleFunc("PUT /projects/{slug}/brief", func(w http.ResponseWriter, r *http.Request) {
		slug := r.PathValue("slug")
		brief := strings.ReplaceAll(r.FormValue("brief"), "\r\n", "\n")
		if err := st.setBrief(slug, brief); err != nil {
			writeError(w, err)
			return
		}
		p, err := st.get(slug)
		if err != nil {
			writeError(w, err)
			return
		}
		h.render(w, http.StatusOK, "brief-saved", p)
	})
}

func (h *web) metaFragment(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		m, err := h.st.meta(r.PathValue("slug"))
		if err != nil {
			writeError(w, err)
			return
		}
		h.render(w, http.StatusOK, name, metaView{Meta: m})
	}
}

func (h *web) briefFragment(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := h.st.get(r.PathValue("slug"))
		if err != nil {
			writeError(w, err)
			return
		}
		h.render(w, http.StatusOK, name, p)
	}
}

// render executes into a buffer first, so a template error can still become a 500.
func (h *web) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := h.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("render %s: %v", name, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}
