package main

import (
	"fmt"
	"log"
	"net/http"
	"os"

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

	http.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Hello!")
	})

	// cache for all kinds of heatmaps
	cache := newCache("cache.json")
	http.HandleFunc("GET /heatmap/{source}", handleHeatmap(fetchers, cache))
	fs := http.FileServer(http.Dir("static/"))
	http.Handle("/static/", http.StripPrefix("/static/", fs))

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, nil))
}
