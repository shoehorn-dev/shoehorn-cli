package commands

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/addon"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
)

// writeTestAddonDir creates a minimal addon project directory on disk (a
// manifest.json plus built dist/ bundles) for runAddonPublish to read.
func writeTestAddonDir(t *testing.T, slug string) string {
	t.Helper()
	dir := t.TempDir()
	manifest := map[string]any{
		"schemaVersion": 1,
		"kind":          "addon",
		"metadata":      map[string]any{"slug": slug, "name": "Test Addon", "version": "0.1.0"},
		"addon":         map[string]any{"tier": "scripted", "runtime": "quickjs"},
	}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), manifestBytes, 0o644); err != nil {
		t.Fatalf("write manifest.json: %v", err)
	}
	distDir := filepath.Join(dir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "addon.js"), []byte("var __addon__={};"), 0o644); err != nil {
		t.Fatalf("write addon.js: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "frontend.js"), []byte("export const widgets=[];"), 0o644); err != nil {
		t.Fatalf("write frontend.js: %v", err)
	}
	return dir
}

// TestAddonPublish_EnablesAfterBundleUpload is the regression test for a bug
// found by actually running `shoehorn addon publish` against a real local
// stack: the server auto-installs a brand-new addon as part of publishing
// its manifest, before any bundle exists (bundles are a separate, later
// step), so that install's attempt to load the addon into the runtime
// always failed with "no backend bundle uploaded" -- silently, since the
// server swallows that failure and still reports the item as published.
// The fix: after uploading the bundle, if this was a fresh publish, retry
// loading the addon via the enable endpoint. This test asserts the actual
// request order the server sees, not just that publish returns no error.
// Since 0.8.0 this is the path for an older server, which has no publish endpoint.
func TestAddonPublish_EnablesAfterBundleUpload(t *testing.T) {
	var gotPaths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/marketplace/publish":
			w.WriteHeader(http.StatusMethodNotAllowed)
		case r.URL.Path == "/api/v1/marketplace/import-manifest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"slug": "test-addon", "name": "Test Addon", "created": true, "installed": true,
			})
		case r.URL.Path == "/api/v1/marketplace/test-addon/bundle":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"slug": "test-addon", "uploaded": map[string]int{"backend": 10, "frontend": 20},
			})
		case r.URL.Path == "/api/v1/marketplace/test-addon/enable":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("{}"))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	useTestProfile(t, server.URL)

	dir := writeTestAddonDir(t, "test-addon")
	_, err := runRoot(t, "addon", "publish", "--dir", dir)
	if err != nil {
		t.Fatalf("addon publish: %v", err)
	}

	want := []string{
		"POST /api/v1/marketplace/publish",
		"POST /api/v1/marketplace/import-manifest",
		"POST /api/v1/marketplace/test-addon/bundle",
		"POST /api/v1/marketplace/test-addon/enable",
	}
	if len(gotPaths) != len(want) {
		t.Fatalf("request sequence = %v, want %v", gotPaths, want)
	}
	for i, p := range want {
		if gotPaths[i] != p {
			t.Errorf("request[%d] = %q, want %q (full sequence: %v)", i, gotPaths[i], p, gotPaths)
		}
	}
}

// TestAddonPublish_DoesNotEnableOnRepublish confirms the retry only fires on
// a fresh publish (created=true) -- republishing an existing addon (a
// version bump, say) must not call enable on every single publish.
// An older server, as above.
func TestAddonPublish_DoesNotEnableOnRepublish(t *testing.T) {
	var gotPaths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/marketplace/publish":
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/api/v1/marketplace/import-manifest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"slug": "test-addon", "name": "Test Addon", "created": false, "installed": false,
			})
		case r.URL.Path == "/api/v1/marketplace/test-addon/bundle":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"slug": "test-addon", "uploaded": map[string]int{"backend": 10, "frontend": 20},
			})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	useTestProfile(t, server.URL)

	dir := writeTestAddonDir(t, "test-addon")
	_, err := runRoot(t, "addon", "publish", "--dir", dir)
	if err != nil {
		t.Fatalf("addon publish: %v", err)
	}

	for _, p := range gotPaths {
		if p == "POST /api/v1/marketplace/test-addon/enable" {
			t.Errorf("enable was called on a republish of an already-existing addon; requests: %v", gotPaths)
		}
	}
}

// resetPublishState gives a test a clean --accept-permissions value and the prompt input it
// wants (nil: no terminal), and puts both back afterwards.
func resetPublishState(t *testing.T, prompt io.Reader) {
	t.Helper()
	prevAccept, prevPrompt := addonPublishAccept, publishPromptInput
	addonPublishAccept = nil
	publishPromptInput = func() io.Reader { return prompt }
	t.Cleanup(func() {
		addonPublishAccept = prevAccept
		publishPromptInput = prevPrompt
	})
}

func answerPublished(w http.ResponseWriter, created bool, added []string) {
	w.Header().Set("Content-Type", "application/json")
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"slug": "test-addon", "name": "Test Addon", "version": "0.1.0", "created": created,
		"installed": true, "addedPermissions": added, "loaded": true,
	})
}

func answerPermissionsAdded(w http.ResponseWriter, added ...string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
		"code": "PERMISSIONS_ADDED", "message": "This version asks for permissions the published one doesn't have.",
		"details": map[string]any{"added": added},
	}})
}

// On a 0.8.0 server publishing is one call with the manifest and the code. The preview doesn't
// load addon UI, so dist/frontend.js stays behind and the CLI says so (W6.1).
func TestAddonPublish_OneCallOnACurrentServer(t *testing.T) {
	const note = "dist/frontend.js wasn't uploaded: the SDK preview doesn't load addon UI."
	for _, withUI := range []bool{true, false} {
		t.Run(fmt.Sprintf("with UI %v", withUI), func(t *testing.T) {
			resetPublishState(t, nil)
			var gotPaths, fileFields []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPaths = append(gotPaths, r.Method+" "+r.URL.Path)
				if err := r.ParseMultipartForm(1 << 20); err != nil {
					t.Errorf("parse: %v", err)
				} else {
					for field := range r.MultipartForm.File {
						fileFields = append(fileFields, field)
					}
				}
				answerPublished(w, true, []string{"entities:read"})
			}))
			defer server.Close()
			useTestProfile(t, server.URL)
			dir := writeTestAddonDir(t, "test-addon")
			if !withUI {
				if err := os.Remove(filepath.Join(dir, "dist", "frontend.js")); err != nil {
					t.Fatalf("remove frontend.js: %v", err)
				}
			}

			out, err := runRoot(t, "addon", "publish", "--dir", dir)
			if err != nil {
				t.Fatalf("addon publish: %v", err)
			}

			if want := []string{"POST /api/v1/marketplace/publish"}; !slices.Equal(gotPaths, want) {
				t.Errorf("requests = %v, want %v", gotPaths, want)
			}
			if slices.Contains(fileFields, "frontend") || !slices.Contains(fileFields, "backend") {
				t.Errorf("the publish carried files %v, want the backend and no frontend", fileFields)
			}
			if got := strings.Contains(out, note); got != withUI {
				t.Errorf("output says the UI was left out = %v, want %v\n%s", got, withUI, out)
			}
		})
	}
}

// Without a terminal, as in CI, a version that adds permissions stops with the list and the flag
// that accepts them. Nothing else is sent.
func TestAddonPublish_AddedPermissionsWithoutATerminal(t *testing.T) {
	resetPublishState(t, nil)
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/api/v1/marketplace/publish" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		answerPermissionsAdded(w, "entities:write", "https://api.example.com/*")
	}))
	defer server.Close()
	useTestProfile(t, server.URL)

	_, err := runRoot(t, "addon", "publish", "--dir", writeTestAddonDir(t, "test-addon"))

	if err == nil {
		t.Fatal("addon publish succeeded, want it to stop on the added permissions")
	}
	for _, want := range []string{"entities:write", "https://api.example.com/*", "--accept-permissions"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	if calls != 1 {
		t.Errorf("requests = %d, want 1", calls)
	}
}

// --accept-permissions names the additions up front, as a CI job does. A network line with
// methods (Shoehorn 0.8.0) holds spaces, not commas, so it stays one value.
func TestAddonPublish_AcceptPermissionsFlag(t *testing.T) {
	cases := []struct {
		name string
		flag string
		want []string
	}{
		{"scope and URL", "entities:write,https://api.example.com/*", []string{"entities:write", "https://api.example.com/*"}},
		{"URL with methods", "entities:write,https://api.example.com/* GET POST", []string{"entities:write", "https://api.example.com/* GET POST"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetPublishState(t, nil)
			var published bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/marketplace/publish":
					published = true
					if err := r.ParseMultipartForm(1 << 20); err != nil {
						t.Fatalf("parse: %v", err)
					}
					got := r.MultipartForm.Value["acceptPermissions"]
					if !slices.Equal(got, tc.want) {
						t.Errorf("acceptPermissions = %q, want %q", got, tc.want)
					}
					answerPublished(w, false, got)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			useTestProfile(t, server.URL)

			_, err := runRoot(t, "addon", "publish", "--dir", writeTestAddonDir(t, "test-addon"),
				"--accept-permissions", tc.flag)

			if err != nil {
				t.Fatalf("addon publish: %v", err)
			}
			if !published {
				t.Error("the publish endpoint was never called")
			}
		})
	}
}

// On a terminal the CLI shows the additions and asks. Yes publishes again with each one named;
// anything else publishes nothing.
func TestAddonPublish_AsksOnATerminal(t *testing.T) {
	cases := []struct {
		answer    string
		wantCalls int
		wantErr   bool
	}{
		{"y\n", 2, false},
		{"n\n", 1, true},
		{"", 1, true},
	}
	for _, tc := range cases {
		t.Run(strings.TrimSpace(tc.answer), func(t *testing.T) {
			resetPublishState(t, strings.NewReader(tc.answer))
			var calls int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/marketplace/publish" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				calls++
				if calls == 1 {
					answerPermissionsAdded(w, "entities:write", "https://api.example.com/*")
					return
				}
				if err := r.ParseMultipartForm(1 << 20); err != nil {
					t.Fatalf("parse: %v", err)
				}
				if got := r.MultipartForm.Value["acceptPermissions"]; !slices.Equal(got, []string{"entities:write", "https://api.example.com/*"}) {
					t.Errorf("second publish acceptPermissions = %q", got)
				}
				answerPublished(w, false, []string{"entities:write", "https://api.example.com/*"})
			}))
			defer server.Close()
			useTestProfile(t, server.URL)

			_, err := runRoot(t, "addon", "publish", "--dir", writeTestAddonDir(t, "test-addon"))

			if (err != nil) != tc.wantErr {
				t.Fatalf("addon publish error = %v, want error %v", err, tc.wantErr)
			}
			if calls != tc.wantCalls {
				t.Errorf("publish calls = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}

// Sizes are checked before anything is sent. Before, the manifest was published first and the
// oversized bundle was refused after it.
func TestAddonPublish_OversizedBundleSendsNothing(t *testing.T) {
	resetPublishState(t, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	useTestProfile(t, server.URL)
	dir := writeTestAddonDir(t, "test-addon")
	if err := os.WriteFile(filepath.Join(dir, "dist", "addon.js"), bytes.Repeat([]byte("x"), addon.MaxBundleSize+1), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := runRoot(t, "addon", "publish", "--dir", dir)

	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("addon publish error = %v, want the size refusal", err)
	}
}

// A first publish installs the addon and asks nothing, so it says what the addon may do.
func TestPrintPublishResult_Permissions(t *testing.T) {
	const docs = "    - docs:write (write documents that everyone who can sign in can read)\n    - entities:read\n"
	for name, tc := range map[string]struct {
		created bool
		added   []string
		want    string
	}{
		"a new addon":               {true, []string{"docs:write", "entities:read"}, "  It may use:\n" + docs},
		"an update":                 {false, []string{"docs:write", "entities:read"}, "  New permissions:\n" + docs},
		"a new one, asking nothing": {true, []string{}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			printPublishResult(&out, &api.AddonPublishResult{Slug: "wiki", Name: "Wiki", Version: "1.0.0", Created: tc.created, AddedPermissions: tc.added, Loaded: true})
			_, after, _ := strings.Cut(out.String(), "  Name: Wiki\n")
			got, _, _ := strings.Cut(after, "  Running this version.")
			if got != tc.want {
				t.Errorf("printed %q, want %q", got, tc.want)
			}
		})
	}
}

// An addon that asks for more than the install allows is published and runs with less (W3.6).
func TestPrintPublishResult_LimitsLowered(t *testing.T) {
	var out bytes.Buffer
	printPublishResult(&out, &api.AddonPublishResult{
		Slug: "jira-sync", Version: "1.0.0", Created: true, Loaded: true,
		LimitsLowered: []string{"memoryMb: the addon asks for 256, this Shoehorn allows 128"},
	})
	if want := "  Lowered limit, memoryMb: the addon asks for 256, this Shoehorn allows 128\n"; !strings.Contains(out.String(), want) {
		t.Errorf("output = %q, want it to contain %q", out.String(), want)
	}

	out.Reset()
	printPublishResult(&out, &api.AddonPublishResult{Slug: "jira-sync", Version: "1.0.0", Loaded: true})
	if strings.Contains(out.String(), "limit") {
		t.Errorf("output mentions limits when none were lowered: %q", out.String())
	}
}

func TestAddonLimitsText(t *testing.T) {
	got := addonLimitsText(&api.AddonLimits{MemoryMB: 128, RouteSeconds: 5, HTTPPerMinute: 200})
	if want := "128 MB, 5 s a call, 200 HTTP requests a minute"; got != want {
		t.Errorf("addonLimitsText() = %q, want %q", got, want)
	}
}
