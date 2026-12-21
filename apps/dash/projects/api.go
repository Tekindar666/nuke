package projects

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
)

//go:embed api.txt
var apiGuide string

const maxBody = 1 << 20

func registerAPI(mux *http.ServeMux, st *Store) {
	mux.HandleFunc("GET /api", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, apiGuide)
	})

	mux.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) {
		projects, err := st.list(r.URL.Query().Get("status"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, projects)
	})

	mux.HandleFunc("POST /api/projects", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name   string  `json:"name"`
			Status string  `json:"status"`
			Repo   string  `json:"repo"`
			Brief  *string `json:"brief"`
		}
		if err := readJSON(w, r, &body); err != nil {
			writeError(w, err)
			return
		}
		m, err := st.create(body.Name, body.Status, body.Repo, body.Brief)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, m)
	})

	mux.HandleFunc("GET /api/projects/{slug}", func(w http.ResponseWriter, r *http.Request) {
		p, err := st.get(r.PathValue("slug"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	})

	mux.HandleFunc("PATCH /api/projects/{slug}", func(w http.ResponseWriter, r *http.Request) {
		var patch metaPatch
		if err := readJSON(w, r, &patch); err != nil {
			writeError(w, err)
			return
		}
		m, err := st.update(r.PathValue("slug"), patch)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, m)
	})

	mux.HandleFunc("DELETE /api/projects/{slug}", func(w http.ResponseWriter, r *http.Request) {
		if err := st.delete(r.PathValue("slug")); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /api/projects/{slug}/brief", func(w http.ResponseWriter, r *http.Request) {
		p, err := st.get(r.PathValue("slug"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeMarkdown(w, p.Brief)
	})

	mux.HandleFunc("GET /api/projects/{slug}/progress", func(w http.ResponseWriter, r *http.Request) {
		p, err := st.get(r.PathValue("slug"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeMarkdown(w, p.Progress)
	})

	mux.HandleFunc("PUT /api/projects/{slug}/brief", docHandler(st.setBrief))
	mux.HandleFunc("PUT /api/projects/{slug}/progress", docHandler(st.setProgress))
	mux.HandleFunc("POST /api/projects/{slug}/progress", docHandler(st.appendProgress))
}

// docHandler passes the raw request body to write and answers 204 on success.
func docHandler(write func(slug, doc string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			writeError(w, invalidError("read body: "+err.Error()))
			return
		}
		if err := write(r.PathValue("slug"), string(body)); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return invalidError("invalid JSON: " + err.Error())
	}
	if dec.More() {
		return invalidError("invalid JSON: extra data after the object")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write json: %v", err)
	}
}

func writeMarkdown(w http.ResponseWriter, doc string) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	io.WriteString(w, doc)
}

func errorStatus(err error) int {
	var invalid invalidError
	switch {
	case errors.As(err, &invalid):
		return http.StatusBadRequest
	case errors.Is(err, errNotFound):
		return http.StatusNotFound
	case errors.Is(err, errDuplicate):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

func writeError(w http.ResponseWriter, err error) {
	status := errorStatus(err)
	msg := err.Error()
	if status == http.StatusInternalServerError {
		log.Printf("error: %v", err)
		msg = "internal error"
	}
	http.Error(w, msg, status)
}
