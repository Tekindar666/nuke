package main

import "time"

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

	data, err := requestGraphQL[GitHubData]("github", "https://api.github.com/graphql",
		map[string]string{"Authorization": "bearer " + token},
		githubQuery, map[string]any{"userName": userName})
	if err != nil {
		return Heatmap{}, err
	}

	var days []Daily

	for _, week := range data.User.ContributionsCollection.ContributionCalendar.Weeks {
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
