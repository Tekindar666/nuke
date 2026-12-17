package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type GitHubData struct {
	User struct {
		ContributionsCollection struct {
			ContributionCalendar struct {
				Weeks []struct {
					ContributionDays []struct {
						ContributionCount int    `json:"contributionCount"`
						Date              string `json:"date"`
					} `json:"contributionDays"`
				} `json:"weeks"`
			} `json:"contributionCalendar"`
		} `json:"contributionsCollection"`
	} `json:"user"`
}

func fetchGithub(token string, userName string) (Heatmap, error) {
	const githubQuery = `
		query($userName: String!) {
			user(login: $userName) {
				contributionsCollection {
					contributionCalendar {
						weeks {
							contributionDays {
								contributionCount
								date
							}
						}
					}
				}
			}
		}`

	body, err := json.Marshal(GraphQLRequest{
		Query:     githubQuery,
		Variables: map[string]any{"userName": userName},
	})
	if err != nil {
		return Heatmap{}, err
	}

	req, err := http.NewRequest("POST", "https://api.github.com/graphql", bytes.NewBuffer(body))
	if err != nil {
		return Heatmap{}, err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "bearer "+token)

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Heatmap{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return Heatmap{}, fmt.Errorf("github: unexpected status %s", resp.Status)
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return Heatmap{}, err
	}

	var out GraphQLResponse[GitHubData]
	err = json.Unmarshal(respBody, &out)
	if err != nil {
		return Heatmap{}, err
	}

	if len(out.Errors) > 0 {
		return Heatmap{}, fmt.Errorf("github graphql: %s", out.Errors[0].Message)
	}

	var days []Daily

	for _, week := range out.Data.User.ContributionsCollection.ContributionCalendar.Weeks {
		for _, day := range week.ContributionDays {
			days = append(days, Daily{
				Activity: day.ContributionCount,
				Date:     day.Date,
			})
		}
	}

	res := Heatmap{
		Daily:    days,
		Source:   "github",
		LastSync: time.Now(),
	}

	return res, nil
}
