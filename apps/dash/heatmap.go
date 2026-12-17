package main

import (
	"encoding/json"
	"log"
	"net/http"
	"time"
)

type Daily struct {
	Date     string
	Activity int
}

type Heatmap struct {
	Daily  []Daily
	Source string
	// we use string for date since we need translate from external api
	// for timestamp coming from us, we use time directly
	LastSync time.Time
}

func handleHeatmap(fetchers map[string]func() (Heatmap, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		source := r.PathValue("source")

		fetch, ok := fetchers[source]
		if !ok {
			http.NotFound(w, r)
			return
		}

		heatmap, err := fetch()
		if err != nil {
			log.Printf("heatmap %s: %v", source, err)
			http.Error(w, "failed to fetch heatmap", http.StatusBadGateway)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(heatmap); err != nil {
			log.Printf("heatmap %s: encode: %v", source, err)
		}
	}
}
