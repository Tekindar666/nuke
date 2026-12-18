package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load(".env.local")
	_ = godotenv.Load(".env")

	token := os.Getenv("GITHUB_TOKEN")
	user := os.Getenv("GITHUB_NAME")
	leetcodeUser := os.Getenv("LEETCODE_NAME")
	opengymURL := os.Getenv("OPENGYM_URL")
	opengymToken := os.Getenv("OPENGYM_TOKEN")

	fetchers := map[string]func() (Heatmap, error){
		"github": func() (Heatmap, error) {
			return fetchGithub(token, user)
		},
		"leetcode": func() (Heatmap, error) {
			return fetchLeetcode(leetcodeUser)
		},
		"opengym": func() (Heatmap, error) {
			return fetchOpenGym(opengymURL, opengymToken)
		},
	}

	cachePath := os.Getenv("CACHE_PATH")
	if cachePath == "" {
		cachePath = "cache.json"
	}
	cache := newCache(cachePath)
	http.HandleFunc("GET /{$}", handleIndex)
	http.HandleFunc("GET /heatmap/{source}", handleHeatmap(fetchers, cache, 24*time.Hour))
	http.HandleFunc("POST /heatmap/{source}/refresh", handleHeatmap(fetchers, cache, 10*time.Minute))
	http.HandleFunc("GET /docker", handleDocker)

	http.Handle("GET /static/", http.FileServerFS(staticFS))

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, nil))
}
