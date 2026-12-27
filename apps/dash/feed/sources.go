package feed

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"
)

const (
	kindYouTube    = "youtube"
	kindBilibili   = "bilibili"
	kindHackerNews = "hackernews"
	kindBlog       = "blog"
)

// Source is one entry of the sources file.
type Source struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// key identifies a source in the database, so a renamed source keeps its items.
func (s Source) key() string {
	if s.Kind == kindBilibili {
		return kindBilibili
	}
	return s.URL
}

// ErrNoSourcesFile is the normal state of a new checkout: the real file isn't in git, since the repo
// is public.
var ErrNoSourcesFile = errors.New("missing: in apps/dash, run cp feed/config/sources.example.json feed/config/sources.json")

func loadSources(path string) ([]Source, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoSourcesFile
	}
	if err != nil {
		return nil, err
	}
	sources, _, err := parseSources(b)
	return sources, err
}

// parseSources also returns each entry's own bytes, so an import can keep them as they are.
func parseSources(b []byte) ([]Source, []json.RawMessage, error) {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			line := 1 + bytes.Count(b[:min(int(syntax.Offset), len(b))], []byte("\n"))
			return nil, nil, fmt.Errorf("line %d: %w", line, err)
		}
		return nil, nil, errors.New("want a JSON array of sources")
	}
	if raw == nil {
		return nil, nil, errors.New("want a JSON array of sources, got null")
	}
	sources := make([]Source, len(raw))
	seen := map[string]int{}
	for i, r := range raw {
		s, err := parseSource(r)
		if err != nil {
			return nil, nil, fmt.Errorf("source %d: %w", i+1, err)
		}
		if first, ok := seen[s.key()]; ok {
			return nil, nil, fmt.Errorf("source %d (%s): same as source %d", i+1, s.Name, first)
		}
		seen[s.key()] = i + 1
		sources[i] = s
	}
	return sources, raw, nil
}

func parseSource(b []byte) (Source, error) {
	var s Source
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, err
	}
	s.Name, s.URL = strings.TrimSpace(s.Name), strings.TrimSpace(s.URL)
	if s.Name == "" {
		return s, errors.New("name is required")
	}
	switch s.Kind {
	case kindBilibili:
		if s.URL != "" {
			return s, fmt.Errorf("%s: bilibili takes no url", s.Name)
		}
	case kindYouTube, kindHackerNews, kindBlog:
		if u, err := url.Parse(s.URL); err != nil || !isWeb(u) {
			return s, fmt.Errorf("%s: url must be an http(s) URL", s.Name)
		}
	default:
		return s, fmt.Errorf("%s: kind must be youtube, bilibili, hackernews or blog, not %q", s.Name, s.Kind)
	}
	return s, nil
}
