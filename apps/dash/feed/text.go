package feed

import (
	"net/url"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

const (
	maxTitle   = 300
	maxAuthor  = 100
	maxSummary = 500
	maxError   = 200
	maxLink    = 4096
)

// clean turns untrusted HTML or text into one line of plain text of at most limit characters.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r):
			return ' '
		// Zero-width spaces, and the characters that switch text direction: they could
		// reorder the text around the item.
		case r == '\u200b', r == '\u200e', r == '\u200f', r == '\ufeff',
			r >= '\u202a' && r <= '\u202e', r >= '\u2066' && r <= '\u2069':
			return -1
		}
		return r
	}, htmlText(strings.ToValidUTF8(s, "")))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		return strings.TrimSpace(string(r[:limit-1])) + "…"
	}
	return s
}

// htmlText returns the text of s with entities decoded. The page still escapes the result: this is
// for readability, not the protection against injected markup.
func htmlText(s string) string {
	var b strings.Builder
	z := html.NewTokenizer(strings.NewReader(s))
	skip := false
	for {
		switch z.Next() {
		case html.ErrorToken:
			return b.String()
		case html.TextToken:
			if !skip {
				b.Write(z.Text())
			}
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			tag := z.Token()
			skip = false
			switch tag.Data {
			case "script", "style", "iframe", "noscript":
				// The tokenizer returns everything up to the closing tag as one text token.
				skip = tag.Type == html.StartTagToken
			case "a", "abbr", "b", "code", "del", "em", "font", "i", "ins", "kbd", "mark", "q", "s",
				"small", "span", "strong", "sub", "sup", "time", "u", "wbr":
				// Any other tag separates words: "<p>a</p><p>b</p>" is "a b".
				continue
			}
			b.WriteByte(' ')
		}
	}
}

// safeLink resolves raw against base and returns it only if it's an http(s) URL, otherwise "".
func safeLink(base, raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || raw == "" {
		return ""
	}
	if b, err := url.Parse(base); err == nil {
		u = b.ResolveReference(u)
	}
	if !isWeb(u) || len(u.String()) > maxLink {
		return ""
	}
	return u.String()
}

func isWeb(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
