package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHeatmapBackoff(t *testing.T) {
	for _, withCache := range []bool{false, true} {
		name := "without cache"
		if withCache {
			name = "with stale cache"
		}
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			path := filepath.Join(t.TempDir(), "cache.json")
			cache := newCache(path)
			cache.now = func() time.Time { return now }
			if withCache {
				if err := cache.Set("github", Heatmap{Source: "github", LastSync: now.Add(-48 * time.Hour)}); err != nil {
					t.Fatal(err)
				}
			}

			calls := 0
			fail := true
			fetchers := map[string]func() (Heatmap, error){
				"github": func() (Heatmap, error) {
					calls++
					if fail {
						return Heatmap{}, errors.New("source unavailable")
					}
					return Heatmap{Source: "github", LastSync: now}, nil
				},
				"leetcode": func() (Heatmap, error) {
					return Heatmap{Source: "leetcode", LastSync: now}, nil
				},
			}
			mux := http.NewServeMux()
			mux.HandleFunc("GET /heatmap/{source}", handleHeatmap(fetchers, cache, 24*time.Hour))
			mux.HandleFunc("POST /heatmap/{source}/refresh", handleHeatmap(fetchers, cache, 10*time.Minute))
			request := func(refresh bool) *httptest.ResponseRecorder {
				t.Helper()
				method, url := http.MethodGet, "/heatmap/github"
				if refresh {
					method, url = http.MethodPost, url+"/refresh"
				}
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, httptest.NewRequest(method, url, nil))
				return w
			}
			checkFailure := func(w *httptest.ResponseRecorder, wantCalls int) {
				t.Helper()
				wantStatus, fragment := http.StatusBadGateway, "Couldn't load GitHub"
				if withCache {
					wantStatus, fragment = http.StatusOK, "0 contributions in the last year"
				}
				if calls != wantCalls || w.Code != wantStatus || !strings.Contains(w.Body.String(), fragment) {
					t.Fatalf("calls = %d, status = %d, body = %q; want calls = %d, status = %d, fragment %q", calls, w.Code, w.Body.String(), wantCalls, wantStatus, fragment)
				}
			}

			checkFailure(request(false), 1)
			if newCache(path).BackingOff("github") {
				t.Fatal("backoff persisted to disk")
			}
			other := httptest.NewRecorder()
			mux.ServeHTTP(other, httptest.NewRequest(http.MethodGet, "/heatmap/leetcode", nil))
			if other.Code != http.StatusOK || !strings.Contains(other.Body.String(), "submissions in the last year") {
				t.Fatal("backoff for github affected leetcode")
			}

			for i, window := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 30 * time.Minute, 30 * time.Minute} {
				checkFailure(request(false), i+1)
				checkFailure(request(true), i+1)
				now = now.Add(window - time.Nanosecond)
				checkFailure(request(false), i+1)
				checkFailure(request(true), i+1)
				now = now.Add(time.Nanosecond)
				if i < 6 {
					checkFailure(request(i%2 == 0), i+2)
				}
			}

			fail = false
			if w := request(true); w.Code != http.StatusOK || calls != 8 {
				t.Fatalf("retry after backoff: status = %d, calls = %d", w.Code, calls)
			}
			if cache.BackingOff("github") {
				t.Fatal("success did not clear backoff")
			}
			request(false)
			request(true)
			if calls != 8 {
				t.Fatal("fresh cache triggered a fetch")
			}

			now = now.Add(24 * time.Hour)
			fail = true
			request(true)
			if calls != 9 {
				t.Fatal("expired cache did not trigger a fetch")
			}
			now = now.Add(time.Minute - time.Nanosecond)
			request(false)
			if calls != 9 {
				t.Fatal("new failure did not back off")
			}
			now = now.Add(time.Nanosecond)
			request(true)
			if calls != 10 {
				t.Fatal("success did not reset the next backoff to one minute")
			}
		})
	}
}
