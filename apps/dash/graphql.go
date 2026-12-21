package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type GraphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type GraphQLResponse[T any] struct {
	Data   T              `json:"data"`
	Errors []GraphQLError `json:"errors,omitempty"`
}

type GraphQLError struct {
	Message string `json:"message"`
	Type    string `json:"type,omitempty"`
	Path    []any  `json:"path,omitempty"`
}

func requestGraphQL[T any](source, url string, headers map[string]string, query string, variables map[string]any) (T, error) {
	var out GraphQLResponse[T]
	body, err := json.Marshal(GraphQLRequest{Query: query, Variables: variables})
	if err != nil {
		return out.Data, err
	}

	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return out.Data, err
	}
	req.Header.Set("Content-Type", "application/json")
	for name, value := range headers {
		req.Header.Set(name, value)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return out.Data, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return out.Data, fmt.Errorf("%s: unexpected status %s", source, resp.Status)
	}
	// GitHub rejects trailing data; LeetCode decodes only the first JSON value.
	if source == "github" {
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			return out.Data, err
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return out.Data, err
		}
	} else if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return out.Data, err
	}
	if len(out.Errors) > 0 {
		return out.Data, fmt.Errorf("%s graphql: %s", source, out.Errors[0].Message)
	}
	return out.Data, nil
}
