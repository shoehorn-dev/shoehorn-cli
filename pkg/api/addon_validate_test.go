package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func answerJSON(t *testing.T, status int, body any) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(server.Close)
	return server
}

func refusedManifest(problems ...string) map[string]any {
	return map[string]any{"error": map[string]any{
		"code": "VALIDATION_ERROR", "message": "manifest validation failed: ...", "status": 422,
		"details": map[string]any{"problems": problems},
	}}
}

// Validating sends the form publishing sends, to the path that stores nothing.
func TestValidateAddon_SendsThePublishFormToTheValidatePath(t *testing.T) {
	var path, manifest, backend string
	var accept []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.Method + " " + r.URL.Path
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse: %v", err)
			return
		}
		manifest = r.FormValue("manifest")
		accept = r.MultipartForm.Value["acceptPermissions"]
		if file, _, err := r.FormFile("backend"); err == nil {
			buf := make([]byte, 64)
			n, _ := file.Read(buf)
			backend = string(buf[:n])
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"slug": "jira-sync", "name": "Jira Sync", "version": "0.2.0", "created": false, "backendBytes": 17,
			"addedPermissions": []string{"entities:write"}, "limitsLowered": []string{"memoryMb: the addon asks for 512, this Shoehorn allows 128"},
		})
	}))
	defer server.Close()

	res, err := NewClient(server.URL).ValidateAddon(context.Background(), []byte(`{"kind":"addon"}`), []byte("var __addon__={};"), []string{"entities:write"})

	if err != nil {
		t.Fatalf("ValidateAddon() error = %v", err)
	}
	if path != "POST /api/v1/marketplace/validate" {
		t.Errorf("request = %s", path)
	}
	if manifest != `{"kind":"addon"}` || backend != "var __addon__={};" || !slices.Equal(accept, []string{"entities:write"}) {
		t.Errorf("form = manifest %q, backend %q, accept %v", manifest, backend, accept)
	}
	want := AddonValidateResult{
		Slug: "jira-sync", Name: "Jira Sync", Version: "0.2.0", BackendBytes: 17,
		AddedPermissions: []string{"entities:write"},
		LimitsLowered:    []string{"memoryMb: the addon asks for 512, this Shoehorn allows 128"},
	}
	if res.Slug != want.Slug || res.Name != want.Name || res.Version != want.Version || res.Created || res.BackendBytes != want.BackendBytes ||
		!slices.Equal(res.AddedPermissions, want.AddedPermissions) || !slices.Equal(res.LimitsLowered, want.LimitsLowered) {
		t.Errorf("result = %+v, want %+v", *res, want)
	}
}

// A refused manifest comes back as its list of problems, each cleaned of anything that could drive
// the terminal. Publishing reads the same answer.
func TestRefusedManifest_ComesBackAsAList(t *testing.T) {
	server := answerJSON(t, http.StatusUnprocessableEntity, refusedManifest(
		"addon.permisions isn't a manifest field. Did you mean addon.permissions?",
		"addon.routes does nothing\x1b[2J: Remove it",
	))
	want := []string{
		"addon.permisions isn't a manifest field. Did you mean addon.permissions?",
		"addon.routes does nothing[2J: Remove it",
	}
	calls := map[string]func() error{
		"validate": func() error {
			_, err := NewClient(server.URL).ValidateAddon(context.Background(), []byte(`{}`), nil, nil)
			return err
		},
		"publish": func() error {
			_, err := NewClient(server.URL).PublishAddon(context.Background(), []byte(`{}`), nil, nil)
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			var refused *ManifestProblemsError
			if err := call(); !errors.As(err, &refused) {
				t.Fatalf("error = %v, want a ManifestProblemsError", err)
			}
			if !slices.Equal(refused.Problems, want) {
				t.Errorf("Problems = %q, want %q", refused.Problems, want)
			}
		})
	}
}

// A 422 that lists no problems, from a server that doesn't send the list or for another reason,
// stays an ordinary API error with the server's message.
func TestRefusedManifest_WithoutAListIsAnAPIError(t *testing.T) {
	bodies := map[string]any{
		"no details": map[string]any{"error": map[string]any{"code": "VALIDATION_ERROR", "message": "manifest validation failed: metadata.slug is required"}},
		"another code": map[string]any{"error": map[string]any{
			"code": "NEEDS_NEWER_SHOEHORN", "message": "This addon needs Shoehorn 0.9.0 or later. This is 0.8.1.",
			"details": map[string]any{"needs": "0.9.0", "has": "0.8.1"},
		}},
		"an empty list": refusedManifest(),
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			server := answerJSON(t, http.StatusUnprocessableEntity, body)
			_, err := NewClient(server.URL).ValidateAddon(context.Background(), []byte(`{}`), nil, nil)
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnprocessableEntity {
				t.Fatalf("error = %v, want an APIError with status 422", err)
			}
			var refused *ManifestProblemsError
			if errors.As(err, &refused) {
				t.Errorf("error is a ManifestProblemsError with %q", refused.Problems)
			}
		})
	}
}

// The permissions an update adds come back as they do from a publish.
func TestValidateAddon_AddedPermissionsComeBackAsAList(t *testing.T) {
	server := answerJSON(t, http.StatusConflict, map[string]any{"error": map[string]any{
		"code": "PERMISSIONS_ADDED", "message": "This version asks for permissions...",
		"details": map[string]any{"added": []string{"entities:write"}},
	}})
	_, err := NewClient(server.URL).ValidateAddon(context.Background(), []byte(`{}`), nil, nil)
	var added *PermissionsAddedError
	if !errors.As(err, &added) || !slices.Equal(added.Added, []string{"entities:write"}) {
		t.Fatalf("error = %v, want a PermissionsAddedError with entities:write", err)
	}
}

// An API older than 0.8.0 has no validate endpoint. The path falls into the per-item routes there
// and answers 405, or 404 behind some proxies. Nothing was published: it is another path.
func TestValidateAddon_OlderServers(t *testing.T) {
	for _, status := range []int{http.StatusMethodNotAllowed, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
			defer server.Close()
			_, err := NewClient(server.URL).ValidateAddon(context.Background(), []byte(`{}`), nil, nil)
			if !errors.Is(err, ErrValidateEndpointMissing) {
				t.Fatalf("error = %v, want ErrValidateEndpointMissing", err)
			}
		})
	}
}

func TestManifestProblemsError_Error(t *testing.T) {
	one := &ManifestProblemsError{Problems: []string{"metadata.slug is required"}}
	if got, want := one.Error(), "manifest.json has 1 problem: metadata.slug is required"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	two := &ManifestProblemsError{Problems: []string{"a", "b"}}
	if got, want := two.Error(), "manifest.json has 2 problems: a; b"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

// What the server says about the addon is printed, so it is cleaned first, as a publish's answer is:
// a name can't clear the screen.
func TestValidateAddon_CleansTheAnswer(t *testing.T) {
	server := answerJSON(t, http.StatusOK, map[string]any{
		"slug": "jira\x1b[2J-sync", "name": "Jira\nSync\u202e", "version": "0.2.0\x07", "created": true,
		"addedPermissions": []string{"entities:write\x1b[31m"},
		"limitsLowered":    []string{"memoryMb\r: lowered"},
	})

	res, err := NewClient(server.URL).ValidateAddon(context.Background(), []byte(`{}`), nil, nil)

	if err != nil {
		t.Fatalf("ValidateAddon() error = %v", err)
	}
	if res.Slug != "jira[2J-sync" || res.Name != "Jira Sync" || res.Version != "0.2.0" {
		t.Errorf("slug %q, name %q, version %q", res.Slug, res.Name, res.Version)
	}
	if !slices.Equal(res.AddedPermissions, []string{"entities:write[31m"}) || !slices.Equal(res.LimitsLowered, []string{"memoryMb: lowered"}) {
		t.Errorf("added %q, lowered %q", res.AddedPermissions, res.LimitsLowered)
	}
}

// The server lists the first 50 problems and says how many there are in problemCount. The count
// comes back with the list; a server that sends none leaves it at zero, and the list is the count.
func TestRefusedManifest_CarriesTheServersCount(t *testing.T) {
	body := refusedManifest("addon.a isn't a manifest field", "addon.b isn't a manifest field")
	body["error"].(map[string]any)["details"].(map[string]any)["problemCount"] = 60
	server := answerJSON(t, http.StatusUnprocessableEntity, body)

	_, err := NewClient(server.URL).ValidateAddon(context.Background(), []byte(`{}`), nil, nil)

	var refused *ManifestProblemsError
	if !errors.As(err, &refused) {
		t.Fatalf("error = %v, want a ManifestProblemsError", err)
	}
	if refused.Count != 60 || refused.Total() != 60 || len(refused.Problems) != 2 {
		t.Errorf("count %d, total %d, %d listed: want 60, 60 and 2", refused.Count, refused.Total(), len(refused.Problems))
	}
	if got, want := refused.Error(), "manifest.json has 60 problems: addon.a isn't a manifest field; addon.b isn't a manifest field; and 58 more"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}

	older := answerJSON(t, http.StatusUnprocessableEntity, refusedManifest("a", "b"))
	_, err = NewClient(older.URL).ValidateAddon(context.Background(), []byte(`{}`), nil, nil)
	if !errors.As(err, &refused) || refused.Count != 0 || refused.Total() != 2 {
		t.Errorf("without a count: %+v, %v", refused, err)
	}
}
