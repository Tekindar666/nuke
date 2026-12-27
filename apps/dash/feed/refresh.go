package feed

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"
)

const (
	refreshEvery = 30 * time.Minute
	parallel     = 4
)

// Refresh fetches every source now and every 30 minutes, until ctx is done. The sources file is read
// each time, so edits apply without a restart. cookie is bilibili's SESSDATA, a login secret.
func Refresh(ctx context.Context, st *Store, sourcesPath, cookie string) {
	f := newFetcher(cookie)
	tick := time.NewTicker(refreshEvery)
	defer tick.Stop()
	for {
		refresh(ctx, st, sourcesPath, f)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func refresh(ctx context.Context, st *Store, sourcesPath string, f *fetcher) {
	// The database has the last good list, so a broken or missing file changes nothing, even after a restart.
	list, err := loadSources(sourcesPath)
	if err != nil {
		log.Printf("feed: %s: %v", sourcesPath, err)
		st.setFileError(clean(err.Error(), maxError))
	} else if err := st.setSources(list); err != nil {
		log.Printf("feed: save sources: %v", err)
	} else {
		st.setFileError("")
	}
	sources, err := st.sources()
	if err != nil {
		log.Printf("feed: %v", err)
		return
	}

	queue := make(chan Source)
	var wg sync.WaitGroup
	for range parallel {
		wg.Go(func() {
			for s := range queue {
				refreshSource(ctx, st, f, s)
			}
		})
	}
	for _, s := range sources {
		queue <- s.Source
	}
	close(queue)
	wg.Wait()

	if err := st.prune(); err != nil {
		log.Printf("feed: delete old items: %v", err)
	}
}

func refreshSource(ctx context.Context, st *Store, f *fetcher, s Source) {
	entries, err := fetchSafely(ctx, f, s)
	if err != nil {
		msg := reason(err)
		log.Printf("feed: %s: %s", s.Name, msg)
		err = st.saveError(s.key(), msg)
	} else {
		err = st.saveEntries(s.key(), entries)
	}
	if err != nil {
		log.Printf("feed: %s: save: %v", s.Name, err)
	}
}

// fetchSafely keeps a feed that crashes the parser from taking dash down.
func fetchSafely(ctx context.Context, f *fetcher, s Source) (entries []entry, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("feed: %s: panic: %v", s.Name, p)
			err = errors.New("couldn't parse the response")
		}
	}()
	return f.fetch(ctx, s)
}
