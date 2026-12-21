package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

type LeetCodeData struct {
	MatchedUser *struct {
		// JSON object encoded as a string: {"<unix seconds at UTC midnight>": count}
		SubmissionCalendar string `json:"submissionCalendar"`
	} `json:"matchedUser"`
}

// Returns only days with submissions; the renderer fills missing days with 0.
func fetchLeetcode(userName string) (Heatmap, error) {
	const leetcodeQuery = `
		query($userName: String!) {
			matchedUser(username: $userName) {
				submissionCalendar
			}
		}`

	data, err := requestGraphQL[LeetCodeData]("leetcode", "https://leetcode.com/graphql", nil,
		leetcodeQuery, map[string]any{"userName": userName})
	if err != nil {
		return Heatmap{}, err
	}
	if data.MatchedUser == nil {
		return Heatmap{}, fmt.Errorf("leetcode: user %q not found", userName)
	}

	var calendar map[string]int
	if err := json.Unmarshal([]byte(data.MatchedUser.SubmissionCalendar), &calendar); err != nil {
		return Heatmap{}, fmt.Errorf("leetcode: decode calendar: %w", err)
	}

	days := make([]Daily, 0, len(calendar))
	for timestamp, count := range calendar {
		seconds, err := strconv.ParseInt(timestamp, 10, 64)
		if err != nil {
			return Heatmap{}, fmt.Errorf("leetcode: bad timestamp %q: %w", timestamp, err)
		}
		days = append(days, Daily{
			Date:     time.Unix(seconds, 0).UTC().Format("2006-01-02"),
			Activity: count,
		})
	}

	slices.SortFunc(days, func(a, b Daily) int {
		return strings.Compare(a.Date, b.Date)
	})

	return Heatmap{
		Daily:    days,
		Source:   "leetcode",
		LastSync: time.Now(),
	}, nil
}
