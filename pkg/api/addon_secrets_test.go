package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

const (
	newSecretsPath = "/api/v1/marketplace/jira-sync/secrets"
	oldSecretsPath = "/api/v1/admin/addons/jira-sync/secrets"
)

// secretsServer answers each secrets route with the status and body given for it, and
// records the paths requested.
func secretsServer(t *testing.T, answers map[string]func(w http.ResponseWriter)) (*Client, *[]string) {
	t.Helper()
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		for prefix, answer := range answers {
			if r.URL.Path == prefix || r.URL.Path == prefix+"/jira_api_token" {
				answer(w)
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	return NewClient(server.URL), &paths
}

func ok(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"keys":["jira_api_token"]}`))
}

func jsonError(status int, code string) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":{"code":"` + code + `","message":"refused"}}`))
	}
}

// Since 0.8.0 an addon's secrets live on the marketplace route, with what saving its config
// needs. The CLI goes there first and uses the admin route only for an older server (no such
// route) or a token with admin scopes and no marketplace write, which the admin route still takes.
func TestAddonSecrets_UseTheMarketplaceRouteFirst(t *testing.T) {
	calls := map[string]func(c *Client) error{
		"set": func(c *Client) error {
			return c.SetAddonSecret(context.Background(), "jira-sync", "jira_api_token", "t")
		},
		"list":   func(c *Client) error { _, err := c.ListAddonSecretKeys(context.Background(), "jira-sync"); return err },
		"delete": func(c *Client) error { return c.DeleteAddonSecret(context.Background(), "jira-sync", "jira_api_token") },
	}
	cases := []struct {
		name      string
		newAnswer func(w http.ResponseWriter)
		oldAnswer func(w http.ResponseWriter)
		wantPaths int // requests made: 1 = new route only, 2 = new then old
		wantErr   error
		wantCode  string
	}{
		{"current server", ok, nil, 1, nil, ""},
		{"older server without the route", nil, ok, 2, nil, ""},
		{"admin-scoped token", jsonError(http.StatusForbidden, "INSUFFICIENT_SCOPE"), ok, 2, nil, ""},
		{"addon not installed stays an answer", jsonError(http.StatusNotFound, "ADDON_NOT_INSTALLED"), ok, 1, ErrNotFound, "ADDON_NOT_INSTALLED"},
		{"forbidden on both keeps the first answer", jsonError(http.StatusForbidden, "INSUFFICIENT_SCOPE"),
			jsonError(http.StatusForbidden, "FORBIDDEN"), 2, ErrForbidden, "INSUFFICIENT_SCOPE"},
		{"undeclared key is not retried", jsonError(http.StatusUnprocessableEntity, "SECRET_NOT_DECLARED"), ok, 1, ErrValidation, "SECRET_NOT_DECLARED"},
	}
	for callName, call := range calls {
		for _, tc := range cases {
			t.Run(callName+": "+tc.name, func(t *testing.T) {
				answers := map[string]func(w http.ResponseWriter){}
				if tc.newAnswer != nil {
					answers[newSecretsPath] = tc.newAnswer
				}
				if tc.oldAnswer != nil {
					answers[oldSecretsPath] = tc.oldAnswer
				}
				client, paths := secretsServer(t, answers)

				err := call(client)

				if tc.wantErr == nil && err != nil {
					t.Fatalf("error = %v, want none", err)
				}
				if tc.wantErr != nil {
					var apiErr *APIError
					if !errors.Is(err, tc.wantErr) || !errors.As(err, &apiErr) || apiErr.Code != tc.wantCode {
						t.Fatalf("error = %v, want %v with code %s", err, tc.wantErr, tc.wantCode)
					}
				}
				if len(*paths) != tc.wantPaths {
					t.Fatalf("requests = %v, want %d", *paths, tc.wantPaths)
				}
				if !slices.ContainsFunc(*paths, func(p string) bool { return p == newSecretsPath || p == newSecretsPath+"/jira_api_token" }) {
					t.Errorf("the marketplace route was not tried: %v", *paths)
				}
				if (*paths)[0] != newSecretsPath && (*paths)[0] != newSecretsPath+"/jira_api_token" {
					t.Errorf("first request %s, want the marketplace route", (*paths)[0])
				}
			})
		}
	}
}
