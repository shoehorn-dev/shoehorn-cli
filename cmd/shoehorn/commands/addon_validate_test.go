package commands

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// validateServer answers the validate path with answer and records what came in.
type validateServer struct {
	paths      []string
	fileFields [][]string
	accepted   [][]string
}

func (v *validateServer) start(t *testing.T, answer func(w http.ResponseWriter, call int)) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v.paths = append(v.paths, r.Method+" "+r.URL.Path)
		var files []string
		if err := r.ParseMultipartForm(1 << 20); err == nil {
			for field := range r.MultipartForm.File {
				files = append(files, field)
			}
			v.accepted = append(v.accepted, r.MultipartForm.Value["acceptPermissions"])
		}
		v.fileFields = append(v.fileFields, files)
		answer(w, len(v.paths))
	}))
	t.Cleanup(server.Close)
	useTestProfile(t, server.URL)
}

func answerValidated(w http.ResponseWriter, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func answerRefused(w http.ResponseWriter, status int, code, message string, details map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "message": message, "details": details}})
}

// A manifest and its built code that publishing would take: one request to the path that stores
// nothing, the code included, and a line that says what publishing would do.
func TestAddonValidate_ReadyToPublish(t *testing.T) {
	resetPublishState(t, nil)
	var server validateServer
	server.start(t, func(w http.ResponseWriter, _ int) {
		answerValidated(w, map[string]any{
			"slug": "test-addon", "name": "Test Addon", "version": "0.1.0", "created": true, "backendBytes": 17,
			"addedPermissions": []string{"entities:read"},
			"limitsLowered":    []string{"memoryMb: the addon asks for 512, this Shoehorn allows 128"},
		})
	})

	out, err := runRoot(t, "addon", "validate", "--dir", writeTestAddonDir(t, "test-addon"))

	if err != nil {
		t.Fatalf("addon validate: %v\n%s", err, out)
	}
	if want := []string{"POST /api/v1/marketplace/validate"}; !slices.Equal(server.paths, want) {
		t.Errorf("requests = %v, want %v", server.paths, want)
	}
	if !slices.Equal(server.fileFields[0], []string{"backend"}) {
		t.Errorf("files sent = %v, want the backend alone", server.fileFields[0])
	}
	for _, want := range []string{
		`Ready to publish: "test-addon" 0.1.0 would be a new addon.`,
		"Lowered limit, memoryMb: the addon asks for 512, this Shoehorn allows 128",
		"Nothing was stored.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "New permissions") {
		t.Errorf("a new addon has nobody to ask about its permissions:\n%s", out)
	}
}

// An update that adds permissions is ready too: the command asks again with them accepted to
// get the whole answer, and says which ones publishing will ask about. It never prompts.
func TestAddonValidate_AnUpdateThatAddsPermissions(t *testing.T) {
	resetPublishState(t, strings.NewReader("n\n"))
	var server validateServer
	server.start(t, func(w http.ResponseWriter, call int) {
		if call == 1 {
			answerPermissionsAdded(w, "entities:write", "https://api.example.com/*")
			return
		}
		answerValidated(w, map[string]any{
			"slug": "test-addon", "name": "Test Addon", "version": "0.2.0", "created": false,
			"addedPermissions": []string{"entities:write", "https://api.example.com/*"},
		})
	})

	out, err := runRoot(t, "addon", "validate", "--dir", writeTestAddonDir(t, "test-addon"))

	if err != nil {
		t.Fatalf("addon validate: %v\n%s", err, out)
	}
	if len(server.paths) != 2 || !slices.Equal(server.accepted[1], []string{"entities:write", "https://api.example.com/*"}) {
		t.Errorf("requests = %v, accepted = %v; want a second one with both permissions accepted", server.paths, server.accepted)
	}
	for _, want := range []string{
		`Ready to publish: "test-addon" 0.2.0 would replace the published version.`,
		"Publishing asks you to accept these permissions:",
		"  - entities:write",
		"  - https://api.example.com/*",
		"--accept-permissions 'entities:write,https://api.example.com/*'",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// A refused manifest: every problem on its own line, and a failing exit.
func TestAddonValidate_ListsAManifestsProblems(t *testing.T) {
	resetPublishState(t, nil)
	var server validateServer
	server.start(t, func(w http.ResponseWriter, _ int) {
		answerRefused(w, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "manifest validation failed: ...", map[string]any{
			"problems": []string{
				"addon.permisions isn't a manifest field. Did you mean addon.permissions?",
				"addon.routes does nothing: handleRoute gets every request under the addon's URL. Remove it",
			},
		})
	})

	out, err := runRoot(t, "addon", "validate", "--dir", writeTestAddonDir(t, "test-addon"))

	if err == nil {
		t.Fatalf("addon validate succeeded, want it to fail:\n%s", out)
	}
	if got, want := err.Error(), "manifest.json has 2 problems"; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
	for _, want := range []string{
		"  - addon.permisions isn't a manifest field. Did you mean addon.permissions?",
		"  - addon.routes does nothing: handleRoute gets every request under the addon's URL. Remove it",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if len(server.paths) != 1 {
		t.Errorf("requests = %v, want one", server.paths)
	}
}

// Publishing prints the same list.
func TestAddonPublish_ListsAManifestsProblems(t *testing.T) {
	resetPublishState(t, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		answerRefused(w, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "manifest validation failed: ...", map[string]any{
			"problems": []string{"metadata.slug has to be 3 to 64 characters (got 2)"},
		})
	}))
	defer server.Close()
	useTestProfile(t, server.URL)

	out, err := runRoot(t, "addon", "publish", "--dir", writeTestAddonDir(t, "test-addon"))

	if err == nil || err.Error() != "not published: manifest.json has 1 problem" {
		t.Fatalf("error = %v, want the count of problems", err)
	}
	if want := "  - metadata.slug has to be 3 to 64 characters (got 2)"; !strings.Contains(out, want) {
		t.Errorf("output lacks %q:\n%s", want, out)
	}
}

// Before the code is built there is only the manifest. The server says the addon has no code,
// which also says the manifest passed.
func TestAddonValidate_BeforeTheCodeIsBuilt(t *testing.T) {
	resetPublishState(t, nil)
	var server validateServer
	server.start(t, func(w http.ResponseWriter, _ int) {
		answerRefused(w, http.StatusUnprocessableEntity, "BACKEND_REQUIRED", "This addon runs code and has none stored yet.", nil)
	})
	dir := writeTestAddonDir(t, "test-addon")
	if err := os.Remove(filepath.Join(dir, "dist", "addon.js")); err != nil {
		t.Fatal(err)
	}

	out, err := runRoot(t, "addon", "validate", "--dir", dir)

	if err == nil {
		t.Fatalf("addon validate succeeded, want it to fail:\n%s", out)
	}
	want := "manifest.json is fine, but there is no dist/addon.js and no code is published yet. Build the addon (shoehorn addon build) and run this again"
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
	if len(server.fileFields[0]) != 0 {
		t.Errorf("files sent = %v, want none", server.fileFields[0])
	}
}

// Other refusals keep the server's words.
func TestAddonValidate_OtherRefusals(t *testing.T) {
	resetPublishState(t, nil)
	var server validateServer
	server.start(t, func(w http.ResponseWriter, _ int) {
		answerRefused(w, http.StatusUnprocessableEntity, "NEEDS_NEWER_SHOEHORN", "This addon needs Shoehorn 0.9.0 or later. This is 0.8.1.",
			map[string]any{"needs": "0.9.0", "has": "0.8.1"})
	})

	_, err := runRoot(t, "addon", "validate", "--dir", writeTestAddonDir(t, "test-addon"))

	if err == nil || !strings.Contains(err.Error(), "This addon needs Shoehorn 0.9.0 or later. This is 0.8.1.") {
		t.Fatalf("error = %v, want the server's sentence", err)
	}
}

// A Shoehorn older than 0.8.0 can't check without publishing, and the command says so instead of
// publishing.
func TestAddonValidate_OnAnOlderServer(t *testing.T) {
	resetPublishState(t, nil)
	var server validateServer
	server.start(t, func(w http.ResponseWriter, _ int) { w.WriteHeader(http.StatusMethodNotAllowed) })

	_, err := runRoot(t, "addon", "validate", "--dir", writeTestAddonDir(t, "test-addon"))

	want := "this Shoehorn can't check an addon without publishing it. That came with Shoehorn 0.8.0"
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
	if want := []string{"POST /api/v1/marketplace/validate"}; !slices.Equal(server.paths, want) {
		t.Errorf("requests = %v, want only the validate path: nothing may be published", server.paths)
	}
}

func TestAddonValidate_NeedsAManifest(t *testing.T) {
	resetPublishState(t, nil)
	var server validateServer
	server.start(t, func(http.ResponseWriter, int) {})
	empty := t.TempDir()

	_, err := runRoot(t, "addon", "validate", "--dir", empty)
	if err == nil || !strings.Contains(err.Error(), "no manifest.json found in") {
		t.Fatalf("error = %v, want it to name the missing manifest", err)
	}

	if err := os.WriteFile(filepath.Join(empty, "manifest.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = runRoot(t, "addon", "validate", "--dir", empty)
	if err == nil || !strings.Contains(err.Error(), "manifest.json isn't valid JSON") {
		t.Fatalf("error = %v, want it to say the file isn't JSON", err)
	}
	if len(server.paths) != 0 {
		t.Errorf("requests = %v, want none", server.paths)
	}
}
