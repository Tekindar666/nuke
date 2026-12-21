package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestRequestGraphQL(t *testing.T) {
	for _, source := range []string{"github", "leetcode"} {
		trailingError := ""
		if source == "github" {
			trailingError = "invalid character 't' after top-level value"
		}
		for _, tc := range []struct {
			name    string
			status  int
			body    string
			wantErr string
		}{
			{name: "data", status: http.StatusOK, body: `{"data":{"value":7}}`},
			{name: "trailing data", status: http.StatusOK, body: `{"data":{"value":7}} trailing`, wantErr: trailingError},
			{name: "status", status: http.StatusForbidden, body: `denied`, wantErr: source + ": unexpected status 403 Forbidden"},
			{name: "graphql error", status: http.StatusOK, body: `{"errors":[{"message":"first error"},{"message":"second error"}]}`, wantErr: source + " graphql: first error"},
			{name: "invalid json", status: http.StatusOK, body: `not json`, wantErr: "invalid character 'o' in literal null (expecting 'u')"},
		} {
			t.Run(source+"/"+tc.name, func(t *testing.T) {
				const query = "query($userName: String!) { user(login: $userName) { value } }"
				variables := map[string]any{"userName": "test-user"}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodPost || r.URL.Path != "/graphql" {
						t.Errorf("request = %s %s", r.Method, r.URL.Path)
					}
					for name, want := range map[string]string{
						"Content-Type":  "application/json",
						"Authorization": "bearer test-token",
						"Referer":       "https://example.com/profile",
					} {
						if got := r.Header.Get(name); got != want {
							t.Errorf("header %s = %q, want %q", name, got, want)
						}
					}
					var request GraphQLRequest
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Errorf("decode request: %v", err)
					}
					if request.Query != query || !reflect.DeepEqual(request.Variables, variables) {
						t.Errorf("request = %+v", request)
					}
					w.WriteHeader(tc.status)
					fmt.Fprint(w, tc.body)
				}))
				defer server.Close()

				data, err := requestGraphQL[struct{ Value int }](source, server.URL+"/graphql",
					map[string]string{"Authorization": "bearer test-token", "Referer": "https://example.com/profile"}, query, variables)
				if tc.wantErr != "" {
					if err == nil || err.Error() != tc.wantErr {
						t.Fatalf("error = %v, want %q", err, tc.wantErr)
					}
					return
				}
				if err != nil || data.Value != 7 {
					t.Fatalf("data = %+v, error = %v", data, err)
				}
			})
		}
	}
}
