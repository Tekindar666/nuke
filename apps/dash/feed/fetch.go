package feed

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
)

const (
	fetchTimeout = 20 * time.Second
	maxResponse  = 5 << 20
	maxID        = 500
	userAgent    = "dash-feed/1.0 (+https://github.com/Tekindar666/nuke)"
)

type fetcher struct {
	client     *http.Client
	cookie     string
	retryAfter time.Duration
}

func newFetcher(cookie string) *fetcher {
	return &fetcher{
		client:     &http.Client{Timeout: fetchTimeout},
		cookie:     strings.TrimSpace(cookie),
		retryAfter: 2 * time.Second,
	}
}

func (f *fetcher) fetch(ctx context.Context, s Source) ([]entry, error) {
	if s.Kind == kindBilibili {
		return f.bilibili(ctx)
	}
	feed, err := f.feed(ctx, s.URL)
	// YouTube often answers a good feed URL with a 5xx that's gone a moment later.
	var status gofeed.HTTPError
	if errors.As(err, &status) && status.StatusCode >= 500 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(f.retryAfter):
		}
		feed, err = f.feed(ctx, s.URL)
	}
	if err != nil {
		return nil, err
	}
	base := cmp.Or(safeLink(s.URL, feed.Link), s.URL)
	var entries []entry
	for _, it := range feed.Items {
		if e, ok := newEntry(s.Kind, base, it); ok {
			entries = append(entries, e)
		}
	}
	return entries, nil
}

func (f *fetcher) feed(ctx context.Context, url string) (*gofeed.Feed, error) {
	p := gofeed.NewParser()
	p.Client = f.client
	p.UserAgent = userAgent
	p.MaxByteSize = maxResponse
	return p.ParseURLWithContext(url, ctx)
}

// newEntry returns false for an item without a usable link, since there would be nothing to open, and
// for a YouTube Short.
func newEntry(kind, base string, it *gofeed.Item) (entry, bool) {
	// An RSS item may have its URL only in the guid.
	link := safeLink(base, it.Link)
	if link == "" && strings.HasPrefix(it.GUID, "http") {
		link = safeLink(base, it.GUID)
	}
	if link == "" || kind == kindYouTube && shortsLink.MatchString(link) {
		return entry{}, false
	}
	var names []string
	for _, a := range it.Authors {
		if a.Name != "" {
			names = append(names, a.Name)
		}
	}
	summary := cmp.Or(it.Description, it.Content)
	switch kind {
	case kindHackerNews:
		summary = hnBoilerplate.ReplaceAllString(summary, "")
	case kindYouTube:
		summary = mediaDescription(it)
	}
	e := entry{
		ID:      shortID(cmp.Or(strings.TrimSpace(it.GUID), link)),
		Title:   clean(it.Title, maxTitle),
		Link:    link,
		Author:  clean(strings.Join(names, ", "), maxAuthor),
		Summary: clean(summary, maxSummary),
	}
	if it.PublishedParsed != nil {
		e.Published = *it.PublishedParsed
	} else if it.UpdatedParsed != nil {
		e.Published = *it.UpdatedParsed
	}
	return e.withTitle(), true
}

// withTitle makes sure there is a title to click, and that the summary doesn't just repeat it.
func (e entry) withTitle() entry {
	if e.Title == "" {
		e.Title = cmp.Or(clean(e.Summary, maxTitle), e.Link)
		e.Summary = ""
	}
	if e.Summary == e.Title {
		e.Summary = ""
	}
	return e
}

// hnBoilerplate is what hnrss puts at the end of every description. What's before it is the text of
// an Ask HN or Tell HN post.
var hnBoilerplate = regexp.MustCompile(`(?s)<p>(Article|Comments) URL:.*$`)

// shortsLink matches Shorts in a channel's feed. Everything else there, live streams too, is /watch?v=.
var shortsLink = regexp.MustCompile(`^https?://(?i:([\w-]+\.)*youtube\.com)/shorts/`)

// mediaDescription is the video description in a YouTube feed (media:group/media:description).
func mediaDescription(it *gofeed.Item) string {
	for _, group := range it.Extensions["media"]["group"] {
		for _, d := range group.Children["description"] {
			return d.Value
		}
	}
	return ""
}

func shortID(id string) string {
	if len(id) <= maxID {
		return id
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(id)))
}

// reason is a fetch error short enough for the page. It leaves out the URL, which net/http puts first.
func reason(err error) string {
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
		return "timed out"
	}
	if errors.Is(err, gofeed.ErrResponseTooLarge) {
		return tooLarge
	}
	var status gofeed.HTTPError
	if errors.As(err, &status) {
		return httpStatus(status.StatusCode)
	}
	var request *url.Error
	if errors.As(err, &request) {
		err = request.Err
	}
	return clean(err.Error(), maxError)
}

const tooLarge = "the response is over 5 MB"

func httpStatus(code int) string {
	return strings.TrimSpace(fmt.Sprintf("HTTP %d %s", code, http.StatusText(code)))
}
