package feed

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
)

const youtubeFeed = "https://www.youtube.com/feeds/videos.xml?channel_id="

var channelID = regexp.MustCompile(`^UC[\w-]{22}$`)

// ImportYouTube adds the channels in Google Takeout's subscriptions.csv to a sources file's content.
// Existing entries keep their bytes, and channels that are already there are skipped.
func ImportYouTube(file []byte, subscriptions io.Reader) (out []byte, added, skipped int, err error) {
	sources, entries, err := parseSources(file)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("sources file: %w", err)
	}
	known := map[string]bool{}
	for _, s := range sources {
		if u, err := url.Parse(s.URL); err == nil && s.Kind == kindYouTube {
			known[u.Query().Get("channel_id")] = true
		}
	}

	r := csv.NewReader(subscriptions)
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return nil, 0, 0, fmt.Errorf("subscriptions: %w", err)
	}
	for i, row := range rows {
		id := strings.TrimSpace(strings.TrimPrefix(row[0], "\ufeff"))
		if !channelID.MatchString(id) {
			// The header's text depends on the account's language, so it's only known by its place.
			if i == 0 {
				continue
			}
			return nil, 0, 0, fmt.Errorf("subscriptions: row %d: %q isn't a channel ID", i+1, id)
		}
		if known[id] {
			skipped++
			continue
		}
		known[id] = true
		name := id
		if len(row) > 2 && strings.TrimSpace(row[2]) != "" {
			name = strings.TrimSpace(row[2])
		}
		entries = append(entries, fmt.Appendf(nil, `{"kind": "youtube", "name": %s, "url": "%s%s"}`, quote(name), youtubeFeed, id))
		added++
	}
	if added+skipped == 0 {
		return nil, 0, 0, errors.New("subscriptions: no channels found")
	}

	var buf bytes.Buffer
	for i, e := range entries {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString("\n  ")
		buf.Write(e)
	}
	return fmt.Appendf(nil, "[%s\n]\n", buf.Bytes()), added, skipped, nil
}

// quote is s as a JSON string that keeps & and < readable.
func quote(s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimSpace(buf.Bytes())
}
