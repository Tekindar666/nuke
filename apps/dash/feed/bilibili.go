package feed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	// Unofficial: https://github.com/pskdje/bilibili-API-collect/blob/main/docs/dynamic/all.md
	bilibiliURL = "https://api.bilibili.com/x/polymer/web-dynamic/v1/feed/all?type=video"
	// The API rejects clients that don't look like a browser.
	browserUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36"
	notLoggedIn      = -101
)

var (
	errNoCookie      = errors.New("no cookie: set BILIBILI_SESSDATA in .env and run docker compose up -d")
	errCookieExpired = errors.New("the cookie has expired or is wrong: replace BILIBILI_SESSDATA in .env and run docker compose up -d")
	errBilibiliBody  = errors.New("bilibili sent a response dash doesn't understand")
)

// bilibili fetches the newest videos of everyone the cookie's account follows. The cookie is a login
// secret, so no error here may carry anything from the request or the response.
func (f *fetcher) bilibili(ctx context.Context) ([]entry, error) {
	if f.cookie == "" {
		return nil, errNoCookie
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, bilibiliURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", browserUserAgent)
	req.Header.Set("Cookie", "SESSDATA="+f.cookie)
	// net/http would send the cookie along to a redirect on the same domain or a subdomain of it.
	client := *f.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(httpStatus(resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxResponse {
		return nil, errors.New(tooLarge)
	}
	return parseBilibili(body)
}

func parseBilibili(body []byte) ([]entry, error) {
	var resp struct {
		Code *int
		Data struct {
			Items []json.RawMessage
		}
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.Code == nil {
		return nil, errBilibiliBody
	}
	switch {
	case *resp.Code == notLoggedIn:
		return nil, errCookieExpired
	case *resp.Code != 0:
		return nil, fmt.Errorf("bilibili returned code %d", *resp.Code)
	case resp.Data.Items == nil:
		return nil, errBilibiliBody
	}
	var entries []entry
	for _, raw := range resp.Data.Items {
		if e, ok := bilibiliEntry(raw); ok {
			entries = append(entries, e)
		}
	}
	return entries, nil
}

type bilibiliVideo struct {
	// A string in some entries and a number in others; json.Number takes both.
	AID     json.Number `json:"aid"`
	Title   string      `json:"title"`
	Desc    string      `json:"desc"`
	JumpURL string      `json:"jump_url"`
}

// bilibiliEntry returns false for entries that aren't videos: reposts, pictures, live streams.
func bilibiliEntry(raw []byte) (entry, bool) {
	var it struct {
		Modules struct {
			Author struct {
				Name  string      `json:"name"`
				PubTS json.Number `json:"pub_ts"`
			} `json:"module_author"`
			Dynamic struct {
				Major struct {
					Type    string        `json:"type"`
					Archive bilibiliVideo `json:"archive"`
					// A video added to a collection.
					Season bilibiliVideo `json:"ugc_season"`
				} `json:"major"`
			} `json:"module_dynamic"`
		} `json:"modules"`
	}
	if err := json.Unmarshal(raw, &it); err != nil {
		return entry{}, false
	}
	var v bilibiliVideo
	switch major := it.Modules.Dynamic.Major; major.Type {
	case "MAJOR_TYPE_ARCHIVE":
		v = major.Archive
	case "MAJOR_TYPE_UGC_SEASON":
		v = major.Season
	}
	link := safeLink("https://www.bilibili.com/", v.JumpURL)
	if v.AID == "" || link == "" {
		return entry{}, false
	}
	// Uploads without a description often have "-".
	if v.Desc == "-" {
		v.Desc = ""
	}
	e := entry{
		ID:      shortID("av" + v.AID.String()),
		Title:   clean(v.Title, maxTitle),
		Link:    link,
		Author:  clean(it.Modules.Author.Name, maxAuthor),
		Summary: clean(v.Desc, maxSummary),
	}
	if ts, err := it.Modules.Author.PubTS.Int64(); err == nil && ts > 0 {
		e.Published = time.Unix(ts, 0)
	}
	return e.withTitle(), true
}
