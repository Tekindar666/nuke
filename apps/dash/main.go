package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/Tekindar666/nuke/feed"
	"github.com/Tekindar666/nuke/memory"
	"github.com/Tekindar666/nuke/projects"
	"github.com/Tekindar666/nuke/screentime"
	"github.com/Tekindar666/nuke/tree"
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
	server := newServerStatus(os.Getenv("HOST_NET"), os.Getenv("DISK_PATH"))
	http.HandleFunc("GET /server", handleServerPage)
	http.HandleFunc("GET /server/usage", server.handleUsage)
	http.HandleFunc("GET /server/disk", server.handleDisk)
	http.HandleFunc("GET /server/temps", server.handleTemps)
	http.HandleFunc("GET /server/network", server.handleNetwork)
	http.HandleFunc("GET /server/ports", server.handlePorts)

	http.Handle("GET /static/", http.FileServerFS(staticFS))

	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "backlogger.db"
	}
	store, err := projects.Open(dbPath)
	if err != nil {
		log.Fatalf("open %s: %v", dbPath, err)
	}
	projects.Register(http.DefaultServeMux, store, newLayout("projects"))

	treePath := os.Getenv("TREE_PATH")
	if treePath == "" {
		treePath = "tree/tree.json"
	}
	tree.Register(http.DefaultServeMux, tree.NewStore(treePath), newLayout("tree"))

	screentimePath := os.Getenv("SCREENTIME_DB_PATH")
	if screentimePath == "" {
		screentimePath = "screentime.db"
	}
	screentimeStore, err := screentime.Open(screentimePath)
	if err != nil {
		log.Fatalf("open %s: %v", screentimePath, err)
	}
	screentime.Register(http.DefaultServeMux, screentimeStore, newLayout("screentime"))

	feedPath := os.Getenv("FEED_DB_PATH")
	if feedPath == "" {
		feedPath = "feed.db"
	}
	feedStore, err := feed.Open(feedPath)
	if err != nil {
		log.Fatalf("open %s: %v", feedPath, err)
	}
	sourcesPath := os.Getenv("FEED_SOURCES_PATH")
	if sourcesPath == "" {
		sourcesPath = "feed/config/sources.json"
	}
	feed.Register(http.DefaultServeMux, feedStore, newLayout("feed"))
	go feed.Refresh(context.Background(), feedStore, sourcesPath, os.Getenv("BILIBILI_SESSDATA"))

	memoryPath := os.Getenv("MEMORY_DB_PATH")
	if memoryPath == "" {
		memoryPath = "memory.db"
	}
	memoryStore, err := memory.Open(memoryPath)
	if err != nil {
		log.Fatalf("open %s: %v", memoryPath, err)
	}
	memory.Register(http.DefaultServeMux, memoryStore)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("listening on :%s, db %s, tree %s, screen time %s, feed %s, feed sources %s, memory %s", port, dbPath, treePath, screentimePath, feedPath, sourcesPath, memoryPath)
	// No login, so reject cross-site browser writes (a page Ed visits POSTing to the tailnet URL).
	// curl and other non-browser clients send no Origin/Sec-Fetch-Site headers and pass.
	log.Fatal(http.ListenAndServe(":"+port, http.NewCrossOriginProtection().Handler(http.DefaultServeMux)))
}
