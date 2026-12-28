package memory

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const maxDescription = 200

// document is the note as agents read and write it: a header between "---" lines, then the text.
func (n Note) document() string {
	return "---\ndescription: " + n.Description + "\nconfirmed: " + n.Confirmed + "\n---\n" + n.Text
}

// parseNote reads a document. The text is kept byte for byte. today (YYYY-MM-DD) is
// the default and the latest allowed confirmed date.
func parseNote(doc, today string) (Note, error) {
	var n Note
	if !utf8.ValidString(doc) {
		return n, invalidError("the note must be UTF-8 text")
	}
	line, rest := cutLine(doc)
	if line != "---" {
		return n, invalidError(`the note must start with a "---" line, then the header`)
	}
	seen := map[string]bool{}
	for {
		if rest == "" {
			return n, invalidError(`the header has no closing "---" line`)
		}
		line, rest = cutLine(rest)
		if line == "---" {
			break
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || (key != "description" && key != "confirmed") {
			return n, invalidError(fmt.Sprintf(`header line %q must be "description: ..." or "confirmed: YYYY-MM-DD"`, line))
		}
		if seen[key] {
			return n, invalidError(key + " is in the header twice")
		}
		seen[key] = true
		if value = strings.TrimSpace(value); key == "description" {
			n.Description = value
		} else {
			n.Confirmed = value
		}
	}
	if n.Description == "" {
		return n, invalidError("description is required in the header")
	}
	if strings.ContainsAny(n.Description, "\r\v\f\u0085\u2028\u2029") {
		return n, invalidError("description must be one line")
	}
	if c := utf8.RuneCountInString(n.Description); c > maxDescription {
		return n, invalidError(fmt.Sprintf("description is %d characters, the limit is %d", c, maxDescription))
	}
	if !seen["confirmed"] {
		n.Confirmed = today
	}
	if _, err := time.Parse(time.DateOnly, n.Confirmed); err != nil {
		return n, invalidError(fmt.Sprintf("confirmed must be a real date as YYYY-MM-DD, got %q", n.Confirmed))
	}
	if n.Confirmed > today {
		return n, invalidError(fmt.Sprintf("confirmed is in the future: %s, today is %s", n.Confirmed, today))
	}
	if strings.TrimSpace(rest) == "" {
		return n, invalidError("the text after the header is required")
	}
	n.Text = rest
	return n, nil
}

// cutLine returns the first line without its line ending or trailing spaces, and what follows it.
func cutLine(s string) (line, rest string) {
	line, rest, _ = strings.Cut(s, "\n")
	return strings.TrimRight(line, " \t\r"), rest
}
