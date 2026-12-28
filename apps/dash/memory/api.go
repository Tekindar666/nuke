package memory

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
)

//go:embed api.txt
var apiGuide string

const maxBody = 1 << 20

const guideLine = "Guide: GET /api/memory/guide (read it before you save, change or delete a note)\n"

// Register adds the agent API (/api/memory/...) to mux.
func Register(mux *http.ServeMux, st *Store) {
	mux.HandleFunc("GET /api/memory", func(w http.ResponseWriter, r *http.Request) {
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		notes, err := st.list(query)
		if err != nil {
			writeError(w, err)
			return
		}
		writeText(w, "text/plain", index(notes, query))
	})

	mux.HandleFunc("GET /api/memory/guide", func(w http.ResponseWriter, r *http.Request) {
		writeText(w, "text/plain", apiGuide)
	})

	mux.HandleFunc("GET /api/memory/{name}", func(w http.ResponseWriter, r *http.Request) {
		n, err := st.get(r.PathValue("name"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeText(w, "text/markdown", n.document())
	})

	mux.HandleFunc("PUT /api/memory/{name}", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			writeError(w, invalidError("read body: "+err.Error()))
			return
		}
		created, err := st.save(r.PathValue("name"), string(body))
		if err != nil {
			writeError(w, err)
			return
		}
		if created {
			w.WriteHeader(http.StatusCreated)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("DELETE /api/memory/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := st.delete(r.PathValue("name")); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func index(notes []Note, query string) string {
	var b strings.Builder
	b.WriteString(guideLine)
	for _, n := range notes {
		fmt.Fprintf(&b, "- %s: %s (confirmed %s)\n", n.Name, n.Description, n.Confirmed)
	}
	if len(notes) == 0 {
		if query == "" {
			b.WriteString("No notes yet.\n")
		} else {
			b.WriteString("No notes contain all of these words. Try fewer or other words.\n")
		}
	}
	return b.String()
}

func writeText(w http.ResponseWriter, contentType, s string) {
	w.Header().Set("Content-Type", contentType+"; charset=utf-8")
	io.WriteString(w, s)
}

func writeError(w http.ResponseWriter, err error) {
	var invalid invalidError
	switch {
	case errors.As(err, &invalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, errNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	default:
		log.Printf("error: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}
