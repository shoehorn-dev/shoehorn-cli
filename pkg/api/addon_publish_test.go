package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// The one-call publish sends the manifest, the backend file and each accepted permission as
// one multipart request (platform W2.2).
func TestPublishAddon_SendsOneMultipartRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/marketplace/publish" {
			t.Errorf("request = %s %s, want POST /api/v1/marketplace/publish", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("parse multipart: %v", err)
		}
		if got := r.FormValue("manifest"); got != `{"kind":"addon"}` {
			t.Errorf("manifest = %q", got)
		}
		f, _, err := r.FormFile("backend")
		if err != nil {
			t.Fatalf("backend file: %v", err)
		}
		defer func() { _ = f.Close() }()
		code, _ := io.ReadAll(f)
		if string(code) != "export function onSync() {}" {
			t.Errorf("backend = %q", code)
		}
		if got := r.MultipartForm.Value["acceptPermissions"]; !slices.Equal(got, []string{"entities:write", "https://api.example.com/*"}) {
			t.Errorf("acceptPermissions = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"slug": "jira-sync", "name": "Jira Sync", "version": "1.2.0", "created": true, "installed": true,
			"addedPermissions": []string{"entities:write"}, "loaded": true,
		})
	}))
	defer server.Close()
	client := NewClient(server.URL)
	client.SetToken("tok")

	res, err := client.PublishAddon(context.Background(), []byte(`{"kind":"addon"}`),
		[]byte("export function onSync() {}"), []string{"entities:write", "https://api.example.com/*"})

	if err != nil {
		t.Fatalf("PublishAddon() error = %v", err)
	}
	if res.Slug != "jira-sync" || res.Version != "1.2.0" || !res.Created || !res.Loaded || !slices.Equal(res.AddedPermissions, []string{"entities:write"}) {
		t.Errorf("result = %+v", res)
	}
}

// A 409 for added permissions comes back as a PermissionsAddedError with the list, cleaned of
// anything that could drive the terminal.
func TestPublishAddon_AddedPermissionsComeBackAsAList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
			"code": "PERMISSIONS_ADDED", "message": "This version asks for permissions...", "status": 409,
			"details": map[string]any{"added": []string{"entities:write", "https://api.example.com/*\x1b[2J"}},
		}})
	}))
	defer server.Close()

	_, err := NewClient(server.URL).PublishAddon(context.Background(), []byte(`{}`), nil, nil)

	var added *PermissionsAddedError
	if !errors.As(err, &added) {
		t.Fatalf("error = %v, want a PermissionsAddedError", err)
	}
	if want := []string{"entities:write", "https://api.example.com/*[2J"}; !slices.Equal(added.Added, want) {
		t.Errorf("Added = %q, want %q", added.Added, want)
	}
}

// An API older than 0.8.0 has no publish endpoint: the path falls into the per-item routes
// and answers 405, or 404 behind some proxies. Both mean "use the two older calls".
func TestPublishAddon_OlderServers(t *testing.T) {
	for _, status := range []int{http.StatusMethodNotAllowed, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))
			defer server.Close()

			_, err := NewClient(server.URL).PublishAddon(context.Background(), []byte(`{}`), nil, nil)

			if !errors.Is(err, ErrPublishEndpointMissing) {
				t.Fatalf("error = %v, want ErrPublishEndpointMissing", err)
			}
		})
	}
}

// Text from the server is cleaned before the CLI prints it, as error text already is.
func TestPublishAddon_CleansTheAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"slug": "jira-sync", "name": "Jira\x1b[31m Sync", "version": "1.2.0\u202e",
			"addedPermissions": []string{"entities:write\a"}, "loadError": "load failed\nat line 3",
		})
	}))
	defer server.Close()

	res, err := NewClient(server.URL).PublishAddon(context.Background(), []byte(`{}`), nil, nil)

	if err != nil {
		t.Fatalf("PublishAddon() error = %v", err)
	}
	if res.Name != "Jira[31m Sync" || res.Version != "1.2.0" || res.LoadError != "load failed at line 3" ||
		!slices.Equal(res.AddedPermissions, []string{"entities:write"}) {
		t.Errorf("result = %+v, want every server string cleaned", res)
	}
}

// Any other refusal is an APIError with the server's code and cleaned message.
func TestPublishAddon_OtherErrorsAreAPIErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
			"code": "BACKEND_REQUIRED", "message": "This addon runs code and has none stored yet.",
		}})
	}))
	defer server.Close()

	_, err := NewClient(server.URL).PublishAddon(context.Background(), []byte(`{}`), nil, nil)

	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnprocessableEntity || apiErr.Code != "BACKEND_REQUIRED" {
		t.Fatalf("error = %v, want a 422 BACKEND_REQUIRED APIError", err)
	}
}

// The CLI prints each lowered limit, so they are cleaned like the rest of the answer.
func TestPublishAddon_LimitsLowered(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"slug": "jira-sync", "limitsLowered": []string{"memoryMb: the addon asks for 256,\x1b this Shoehorn allows 128"},
		})
	}))
	defer server.Close()

	res, err := NewClient(server.URL).PublishAddon(context.Background(), []byte(`{}`), nil, nil)

	if err != nil {
		t.Fatalf("PublishAddon() error = %v", err)
	}
	if want := []string{"memoryMb: the addon asks for 256, this Shoehorn allows 128"}; !slices.Equal(res.LimitsLowered, want) {
		t.Errorf("LimitsLowered = %q, want %q", res.LimitsLowered, want)
	}
}
