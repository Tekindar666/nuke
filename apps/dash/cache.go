package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
)

type Cache struct {
	mu   sync.Mutex
	data map[string]Heatmap
	path string
}

func newCache(path string) *Cache {
	c := &Cache{
		data: make(map[string]Heatmap),
		path: path,
	}

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c
	}

	if err != nil {
		log.Printf("cache: read %s: %v (starting empty)", path, err)
		return c
	}

	err = json.Unmarshal(data, &c.data)
	if err != nil {
		c.data = make(map[string]Heatmap)
		log.Printf("cache: parse %s: %v (starting empty)", path, err)
	}

	if c.data == nil {
		c.data = make(map[string]Heatmap)
	}

	return c
}

func (c *Cache) Get(source string) (Heatmap, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	hm, ok := c.data[source]
	return hm, ok
}

func (c *Cache) Set(source string, h Heatmap) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.data[source] = h

	rawMap, err := json.Marshal(c.data)
	if err != nil {
		return fmt.Errorf("cache: encode: %w", err)
	}

	if err := os.WriteFile(c.path, rawMap, 0o644); err != nil {
		return fmt.Errorf("cache: write: %w", err)
	}

	return nil
}
