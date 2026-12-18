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

func handleHeatmap(fetchers map[string]func() (Heatmap, error), cache *Cache, maxAge time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		source := r.PathValue("source")

		fetch, ok := fetchers[source]
		if !ok {
			http.NotFound(w, r)
			return
		}

		cachedMap, hasCache := cache.Get(source)
		if hasCache && time.Since(cachedMap.LastSync) < maxAge {
			log.Printf("heatmap %s: cache hit (synced %s ago)", source, time.Since(cachedMap.LastSync).Round(time.Second))
			writeHeatmap(w, cachedMap)
			return
		}

		heatmap, err := fetch()
		if err != nil {
			if hasCache {
				log.Printf("heatmap %s: %v (serving stale, synced %s ago)", source, err, time.Since(cachedMap.LastSync).Round(time.Second))
				writeHeatmap(w, cachedMap)
				return
			}
			log.Printf("heatmap %s: %v", source, err)
			http.Error(w, "failed to fetch heatmap", http.StatusBadGateway)
			return
		}

		err = cache.Set(source, heatmap)
		if err != nil {
			log.Printf("heatmap %s: %v", source, err)
		}

		writeHeatmap(w, heatmap)
	}
}

func writeHeatmap(w http.ResponseWriter, h Heatmap) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(h); err != nil {
		log.Printf("heatmap %s: encode: %v", h.Source, err)
	}
}
