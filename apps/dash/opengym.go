package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
)

type OpenGymData struct {
	State *struct {
		Workouts []struct {
			Date  string  `json:"d"`
			Start float64 `json:"start"`
			End   float64 `json:"end"`
		} `json:"workouts"`
	} `json:"state"`
}

// Activity is minutes trained per day. Returns only days with workouts.
func fetchOpenGym(baseURL string, token string) (Heatmap, error) {
	if baseURL == "" {
		return Heatmap{}, fmt.Errorf("opengym: OPENGYM_URL is not set")
	}

	url := strings.TrimRight(baseURL, "/") + "/api/token/data"
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return Heatmap{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Heatmap{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return Heatmap{}, fmt.Errorf("opengym: unexpected status %s", resp.Status)
	}

	var out OpenGymData
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Heatmap{}, err
	}

	// state is null before the profile first syncs
	if out.State == nil {
		return Heatmap{Source: "opengym", LastSync: time.Now()}, nil
	}

	minutesByDate := map[string]int{}
	for _, workout := range out.State.Workouts {
		if workout.Date == "" {
			continue
		}
		// workouts logged after the fact may have no times; still count the day
		minutes := 1
		if workout.End > workout.Start && workout.Start > 0 {
			minutes = max(1, int(math.Round((workout.End-workout.Start)/60000)))
		}
		minutesByDate[workout.Date] += minutes
	}

	days := make([]Daily, 0, len(minutesByDate))
	for date, minutes := range minutesByDate {
		days = append(days, Daily{Date: date, Activity: minutes})
	}

	slices.SortFunc(days, func(a, b Daily) int {
		return strings.Compare(a.Date, b.Date)
	})

	return Heatmap{
		Daily:    days,
		Source:   "opengym",
		LastSync: time.Now(),
	}, nil
}
