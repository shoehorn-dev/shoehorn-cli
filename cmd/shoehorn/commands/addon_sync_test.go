package commands

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// addonServer answers one route with one body and counts the calls. An empty body is what
// servers older than 0.8.0 answer enable and config with: 204.
func addonServer(t *testing.T, method, path string, status int, body string) *int {
	t.Helper()
	calls := new(int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.RequestURI() != path {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
		}
		*calls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	useTestProfile(t, server.URL)
	return calls
}

// runAddonCommand executes the command and returns all it printed.
func runAddonCommand(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out string
	var err error
	printed := captureStdout(t, func() { out, err = runRoot(t, append([]string{"addon"}, args...)...) })
	return printed + out, err
}

// Enabling and installing save the change even when the addon then doesn't load. The command
// fails with the reason, so a script notices.
func TestAddonEnableAndInstall_SayWhenItDoesNotLoad(t *testing.T) {
	const enable, install = "/api/v1/marketplace/jira-sync/enable", "/api/v1/marketplace/install"
	cases := []struct {
		name, path string
		status     int
		body       string
		args       []string
		want       string
		wantErr    string
	}{
		{"enable, loaded", enable, 200, `{"loaded":true}`, []string{"enable", "jira-sync"}, "enabled", ""},
		{"enable, older server", enable, 204, ``, []string{"enable", "jira-sync"}, "enabled", ""},
		{"enable, broken", enable, 200, `{"loaded":false,"loadError":"bad build"}`, []string{"enable", "jira-sync"}, "", `"jira-sync" is enabled, but it didn't load: bad build`},
		{"install, loaded", install, 201, `{"itemSlug":"jira-sync","loaded":true}`, []string{"install", "jira-sync"}, "installed", ""},
		{"install, older server", install, 201, `{"itemSlug":"jira-sync"}`, []string{"install", "jira-sync"}, "installed", ""},
		{"install, broken", install, 201, `{"itemSlug":"jira-sync","loaded":false,"loadError":"bad build"}`, []string{"install", "jira-sync"}, "", `"jira-sync" is installed, but it didn't load: bad build`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := addonServer(t, http.MethodPost, tc.path, tc.status, tc.body)
			out, err := runAddonCommand(t, tc.args...)
			if tc.wantErr == "" && err != nil {
				t.Fatalf("error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
			if !strings.Contains(out, tc.want) || *calls != 1 {
				t.Errorf("printed %q after %d calls, want %q after one", out, *calls, tc.want)
			}
		})
	}
}

func TestAddonSync(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		want    []string
		wantErr string
	}{
		{"ok", 200, `{"id":"r1","outcome":"ok","durationMs":1234,"itemsSynced":0,"message":"done"}`,
			[]string{"synced in 1.2s", "Items: 0", "done"}, ""},
		{"ok without a count", 200, `{"id":"r1","outcome":"ok","durationMs":40}`, []string{"synced in 40ms"}, ""},
		{"failed", 200, `{"id":"r1","outcome":"failed","durationMs":40,"error":"HTTP 401"}`, nil, `sync of "jira-sync" failed: HTTP 401`},
		{"still running", 202, `{"running":true}`, []string{"still running", "shoehorn addon runs jira-sync"}, ""},
		{"refused", 409, `{"error":{"code":"ADDON_SWITCHED_OFF","message":"This addon is switched off."}}`, nil, "This addon is switched off."},
		{"older server", 404, `404 page not found`, nil, "needs Shoehorn 0.8.0"},
		{"not installed", 404, `{"error":{"code":"NOT_FOUND","message":"Addon is not installed"}}`, nil, "Addon is not installed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := addonServer(t, http.MethodPost, "/api/v1/marketplace/jira-sync/sync", tc.status, tc.body)
			out, err := runAddonCommand(t, "sync", "jira-sync")
			if tc.wantErr == "" && err != nil {
				t.Fatalf("error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("printed %q, want %q in it", out, want)
				}
			}
			if *calls != 1 {
				t.Errorf("%d calls, want one", *calls)
			}
		})
	}
}

const twoRuns = `{"runs":[
	{"id":"r2","startedBy":"manual","requestedBy":"ada@example.com","startedAt":"2026-12-23T10:05:00.896543Z","durationMs":40,"outcome":"failed","error":"HTTP 401\nsecond line"},
	{"id":"r1","startedBy":"schedule","startedAt":"2026-12-23T10:00:00Z","durationMs":1234,"outcome":"ok","itemsSynced":7}]}`

func TestAddonRuns_Table(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/runs?limit=20", 200, twoRuns)
	out, err := runAddonCommand(t, "runs", "jira-sync", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2026-12-23T10:05:00Z ", "ada@example.com", "failed", "HTTP 401", "schedule", "1.2s", "7"} {
		if !strings.Contains(out, want) {
			t.Errorf("printed %q, want %q in it", out, want)
		}
	}
	if strings.Contains(out, "second line") {
		t.Errorf("a row should be one line: %q", out)
	}
}

func TestAddonRuns_JSONAndLimit(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/runs?limit=2", 200, twoRuns)
	t.Cleanup(func() { addonRunsLimit = defaultAddonRuns; _ = rootCmd.PersistentFlags().Set("output", "table") })
	out, err := runAddonCommand(t, "runs", "jira-sync", "--limit", "2", "--output", "json")
	if err != nil {
		t.Fatal(err)
	}
	var runs []map[string]any
	if err := json.Unmarshal([]byte(out), &runs); err != nil || len(runs) != 2 || runs[0]["error"] != "HTTP 401\nsecond line" {
		t.Errorf("runs = %v, %v", runs, err)
	}
}

func TestAddonRuns_None(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/runs?limit=20", 200, `{"runs":[]}`)
	out, err := runAddonCommand(t, "runs", "jira-sync", "--no-interactive")
	if err != nil || !strings.Contains(out, "hasn't synced yet") {
		t.Errorf("printed %q, %v", out, err)
	}
}

func TestAddonStatus_SaysItIsSwitchedOff(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/addons/jira-sync/status", 200,
		`{"slug":"jira-sync","status":"ready","enabled":true,"autoDisabled":true,"consecutiveErrors":5,"lastError":"boom"}`)
	out, err := runAddonCommand(t, "status", "jira-sync", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"switched off", "5 syncs in a row", "shoehorn addon enable jira-sync", "boom"} {
		if !strings.Contains(out, want) {
			t.Errorf("printed %q, want %q in it", out, want)
		}
	}
}

func TestAddonStatus_LimitsAndAddonsOff(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/addons/jira-sync/status", 200,
		`{"slug":"jira-sync","status":"running","enabled":true,"limits":{"memoryMb":128,"routeSeconds":5,"httpPerMinute":200}}`)
	out, err := runAddonCommand(t, "status", "jira-sync", "--no-interactive")
	if err != nil || !strings.Contains(out, "128 MB, 5 s a call, 200 HTTP requests a minute") || strings.Contains(out, "turned off") {
		t.Errorf("printed %q, %v", out, err)
	}

	addonServer(t, http.MethodGet, "/api/v1/addons/jira-sync/status", 200,
		`{"slug":"jira-sync","status":"stopped","enabled":true,"addonsOff":true}`)
	out, err = runAddonCommand(t, "status", "jira-sync", "--no-interactive")
	if err != nil || !strings.Contains(out, "Addons are turned off on this Shoehorn") || strings.Contains(out, "Limits") {
		t.Errorf("printed %q, %v", out, err)
	}
}

func TestAddonConfigSet_SaysWhenItDoesNotLoad(t *testing.T) {
	resetAddonConfigFlags(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut {
			_, _ = io.WriteString(w, `{"loaded":false,"loadError":"bad build"}`)
			return
		}
		_, _ = io.WriteString(w, `{"itemSlug":"jira-sync","enabled":true,"config":{}}`)
	}))
	t.Cleanup(server.Close)
	useTestProfile(t, server.URL)

	_, err := runAddonCommand(t, "config", "jira-sync", "--set", "mode=x")
	if err == nil || !strings.Contains(err.Error(), "is saved, but the addon didn't load with it: bad build") {
		t.Errorf("error = %v", err)
	}
}
