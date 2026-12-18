package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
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

	body, err := json.Marshal(GraphQLRequest{
		Query:     leetcodeQuery,
		Variables: map[string]any{"userName": userName},
	})
	if err != nil {
		return Heatmap{}, err
	}

	req, err := http.NewRequest(http.MethodPost, "https://leetcode.com/graphql", bytes.NewReader(body))
	if err != nil {
		return Heatmap{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Heatmap{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return Heatmap{}, fmt.Errorf("leetcode: unexpected status %s", resp.Status)
	}

	var out GraphQLResponse[LeetCodeData]
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Heatmap{}, err
	}

	if len(out.Errors) > 0 {
		return Heatmap{}, fmt.Errorf("leetcode graphql: %s", out.Errors[0].Message)
	}
	if out.Data.MatchedUser == nil {
		return Heatmap{}, fmt.Errorf("leetcode: user %q not found", userName)
	}

	var calendar map[string]int
	if err := json.Unmarshal([]byte(out.Data.MatchedUser.SubmissionCalendar), &calendar); err != nil {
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
