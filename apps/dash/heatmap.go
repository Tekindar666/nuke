package main

import (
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
		if hasCache && cache.now().Sub(cachedMap.LastSync) < maxAge {
			log.Printf("heatmap %s: cache hit (synced %s ago)", source, cache.now().Sub(cachedMap.LastSync).Round(time.Second))
			writeHeatmap(w, cachedMap)
			return
		}

		if cache.BackingOff(source) {
			if hasCache {
				writeHeatmap(w, cachedMap)
			} else {
				writeHeatmapError(w, source)
			}
			return
		}

		heatmap, err := fetch()
		if err != nil {
			cache.RecordFailure(source)
			if hasCache {
				log.Printf("heatmap %s: %v (serving stale, synced %s ago)", source, err, cache.now().Sub(cachedMap.LastSync).Round(time.Second))
				writeHeatmap(w, cachedMap)
				return
			}
			log.Printf("heatmap %s: %v", source, err)
			writeHeatmapError(w, source)
			return
		}

		err = cache.Set(source, heatmap)
		if err != nil {
			log.Printf("heatmap %s: %v", source, err)
		}

		writeHeatmap(w, heatmap)
	}
}
