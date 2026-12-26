package screentime

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
)

const maxBody = 1 << 20

// put handles PUT /api/screentime/{device}/{day}: the JSON array in the body replaces everything
// stored for that device and day.
func (h *web) put(w http.ResponseWriter, r *http.Request) {
	rows, err := readRows(w, r)
	if err == nil {
		err = h.st.Replace(r.PathValue("device"), r.PathValue("day"), rows)
	}
	var invalid invalidError
	if errors.As(err, &invalid) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		log.Printf("screentime: store: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func readRows(w http.ResponseWriter, r *http.Request) ([]Row, error) {
	var body []struct {
		App     string   `json:"app"`
		Detail  string   `json:"detail"`
		Seconds *float64 `json:"seconds"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		return nil, invalidError("invalid JSON: " + err.Error())
	}
	if dec.More() {
		return nil, invalidError("invalid JSON: extra data after the array")
	}
	if body == nil {
		return nil, invalidError("want a JSON array of rows, got null")
	}
	rows := make([]Row, len(body))
	for i, b := range body {
		if b.Seconds == nil {
			return nil, invalidError(fmt.Sprintf("row %d: seconds is required", i))
		}
		rows[i] = Row{App: b.App, Detail: b.Detail, Seconds: *b.Seconds}
	}
	return rows, nil
}
