package commands

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// addonRoutes answers GET requests by path, each with a status and a body, and fails the test on
// any other request.
func addonRoutes(t *testing.T, routes map[string]struct {
	status int
	body   string
}) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, ok := routes[r.URL.RequestURI()]
		if !ok || r.Method != http.MethodGet {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(route.status)
		_, _ = io.WriteString(w, route.body)
	}))
	t.Cleanup(server.Close)
	useTestProfile(t, server.URL)
}

type route = struct {
	status int
	body   string
}

const (
	statusPath    = "/api/v1/addons/jira-sync/status"
	installedPath = "/api/v1/marketplace/installed/jira-sync"
)

// The status is the stored one, in the words addon list uses, with the schedule and how the last
// sync ended. "ready" is what one API pod runs and isn't shown (W6.2, SDK-093).
func TestAddonStatus_ShowsTheStoredStatusAndTheLastSync(t *testing.T) {
	addonRoutes(t, map[string]route{
		statusPath: {200, `{"slug":"jira-sync","status":"ready","addonStatus":"running","enabled":true,"syncStatus":"failed","lastSyncAt":"2026-12-26T17:18:34Z","execCount":3}`},
		installedPath: {200, `{"itemSlug":"jira-sync","itemKind":"addon","itemVersion":"1.0.1","enabled":true,"addonStatus":"running",
			"name":"Jira sync","schedule":"0 * * * *","syncStatus":"failed","lastSyncAt":"2026-12-26T17:18:34Z",
			"lastSyncReason":"threw","lastSyncErrorCode":"UPSTREAM"}`},
	})
	out, err := runAddonCommand(t, "status", "jira-sync", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"running", "Jira sync", "1.0.1", "0 * * * *", "2026-12-26T17:18:34Z", "failed (threw, UPSTREAM)"} {
		if !strings.Contains(out, want) {
			t.Errorf("printed %q, want %q in it", out, want)
		}
	}
	if strings.Contains(out, "ready") {
		t.Errorf("printed %q: \"ready\" is one pod's word, not the addon's status", out)
	}
}

// An addon that fails says since when: the last sync that was ok. One whose newest sync was ok has
// said that already.
func TestAddonStatus_SaysWhenASyncLastSucceeded(t *testing.T) {
	const good = "2026-12-25T09:00:00Z"
	for _, tc := range []struct {
		name, status, installed string
		want                    bool
	}{
		{"it fails", `"syncStatus":"failed","lastSyncAt":"2026-12-26T17:18:34Z","lastSuccessAt":"` + good + `"`, ``, true},
		{"only the installation says", `"syncStatus":"failed","lastSyncAt":"2026-12-26T17:18:34Z"`, `,"lastSuccessAt":"` + good + `"`, true},
		{"it is ok", `"syncStatus":"ok","lastSyncAt":"` + good + `","lastSuccessAt":"` + good + `"`, ``, false},
		{"it never was", `"syncStatus":"failed","lastSyncAt":"2026-12-26T17:18:34Z"`, ``, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addonRoutes(t, map[string]route{
				statusPath:    {200, `{"slug":"jira-sync","status":"ready","addonStatus":"running","enabled":true,` + tc.status + `}`},
				installedPath: {200, `{"itemSlug":"jira-sync","itemKind":"addon","itemVersion":"1.0.1","enabled":true` + tc.installed + `}`},
			})
			out, err := runAddonCommand(t, "status", "jira-sync", "--no-interactive")
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(out, "Last OK Sync"); got != tc.want || got && !strings.Contains(out, good) {
				t.Errorf("printed %q, want the last ok sync: %v", out, tc.want)
			}
		})
	}
}

func TestAddonStatus_AnOkSyncSaysItsItems(t *testing.T) {
	addonRoutes(t, map[string]route{
		statusPath:    {200, `{"slug":"jira-sync","status":"ready","addonStatus":"running","enabled":true,"syncStatus":"ok","lastSyncAt":"2026-12-26T17:19:30Z"}`},
		installedPath: {200, `{"itemSlug":"jira-sync","itemKind":"addon","itemVersion":"1.0.1","enabled":true,"syncStatus":"ok","lastSyncItems":42}`},
	})
	out, err := runAddonCommand(t, "status", "jira-sync", "--no-interactive")
	if err != nil || !strings.Contains(out, "ok, 42 items") || strings.Contains(out, "Schedule") {
		t.Errorf("printed %q, %v; want the items and no schedule line", out, err)
	}
}

// A Shoehorn before 0.8.0 says neither the stored status nor the facts, and one that refuses the
// installed read still has a status to show. An addon that isn't installed has none
// (TestAddonStatus_OfAnAddonThatIsNotInstalled).
func TestAddonStatus_WithoutTheNewFields(t *testing.T) {
	for name, installed := range map[string]route{
		"an older Shoehorn":   {200, `{"itemSlug":"jira-sync","itemKind":"addon","itemVersion":"0.9.0","enabled":true}`},
		"the read is refused": {403, `{"error":{"code":"FORBIDDEN","message":"no"}}`},
	} {
		t.Run(name, func(t *testing.T) {
			addonRoutes(t, map[string]route{
				statusPath:    {200, `{"slug":"jira-sync","status":"ready","enabled":true,"lastSyncAt":"2026-12-20T10:00:00Z"}`},
				installedPath: installed,
			})
			out, err := runAddonCommand(t, "status", "jira-sync", "--no-interactive")
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"ready", "2026-12-20T10:00:00Z"} {
				if !strings.Contains(out, want) {
					t.Errorf("printed %q, want %q in it", out, want)
				}
			}
			for _, not := range []string{"Schedule", "failed", "FORBIDDEN", "NOT_FOUND", ", -"} {
				if strings.Contains(out, not) {
					t.Errorf("printed %q, want no %q", out, not)
				}
			}
		})
	}
}

func TestAddonStatus_SwitchedOffByItsStoredStatus(t *testing.T) {
	addonRoutes(t, map[string]route{
		statusPath:    {200, `{"slug":"jira-sync","status":"not_loaded","addonStatus":"switched_off","enabled":true,"consecutiveErrors":5}`},
		installedPath: {200, `{"itemSlug":"jira-sync","itemKind":"addon","itemVersion":"1.0.1","enabled":true,"addonStatus":"switched_off","syncStatus":"failed","lastSyncAt":"2026-12-26T16:00:30Z","lastSyncReason":"timed_out"}`},
	})
	out, err := runAddonCommand(t, "status", "jira-sync", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"switched off", "5 syncs in a row", "shoehorn addon enable jira-sync", "failed (timed_out)"} {
		if !strings.Contains(out, want) {
			t.Errorf("printed %q, want %q in it", out, want)
		}
	}
	if strings.Contains(out, "not_loaded") {
		t.Errorf("printed %q: the pod's word shows next to the stored status", out)
	}
}

// One document for a script: the status with the facts of the installation in it.
func TestAddonStatus_JSONCarriesTheFacts(t *testing.T) {
	addonRoutes(t, map[string]route{
		statusPath: {200, `{"slug":"jira-sync","status":"ready","addonStatus":"running","enabled":true,"syncStatus":"failed"}`},
		installedPath: {200, `{"itemSlug":"jira-sync","itemKind":"addon","itemVersion":"1.0.1","enabled":true,"name":"Jira sync",
			"schedule":"0 * * * *","lastSyncReason":"threw","lastSyncErrorCode":"UPSTREAM","lastSyncItems":0,"retired":true}`},
	})
	// The flag's value outlives a run: tests share one command tree.
	t.Cleanup(func() { _ = rootCmd.PersistentFlags().Set("output", "table") })
	out, err := runAddonCommand(t, "status", "jira-sync", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &got); err != nil {
		t.Fatalf("not JSON: %q: %v", out, err)
	}
	for key, want := range map[string]any{
		"status": "ready", "addonStatus": "running", "name": "Jira sync", "version": "1.0.1",
		"schedule": "0 * * * *", "lastSyncReason": "threw", "lastSyncErrorCode": "UPSTREAM", "lastSyncItems": 0.0, "retired": true,
	} {
		if got[key] != want {
			t.Errorf("%s = %v, want %v (%v)", key, got[key], want, got)
		}
	}
}

func TestAddonList_SaysHowTheLastSyncEnded(t *testing.T) {
	addonRoutes(t, map[string]route{
		"/api/v1/marketplace/installed": {200, `{"installations":[
			{"itemSlug":"jira-sync","itemKind":"addon","itemVersion":"1.2.0","enabled":true,"addonStatus":"running","syncStatus":"failed","lastSyncReason":"threw","lastSyncErrorCode":"UPSTREAM"},
			{"itemSlug":"tracker","itemKind":"addon","itemVersion":"1.0.1","enabled":true,"addonStatus":"running","syncStatus":"ok","lastSyncItems":42},
			{"itemSlug":"cost","itemKind":"addon","itemVersion":"1.1.0","enabled":true,"addonStatus":"switched_off","syncStatus":"failed","lastSyncReason":"timed_out"},
			{"itemSlug":"fresh","itemKind":"addon","itemVersion":"0.1.0","enabled":true,"addonStatus":"running","syncStatus":"pending"},
			{"itemSlug":"oncall","itemKind":"widget","itemVersion":"2.0.0","enabled":true}
		]}`},
	})
	out, err := runAddonCommand(t, "list", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}
	lines := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			lines[fields[0]] = line
		}
	}
	if !strings.Contains(lines["SLUG"], "LAST SYNC") {
		t.Errorf("header %q has no LAST SYNC column", lines["SLUG"])
	}
	for slug, want := range map[string]string{
		"jira-sync": "failed (threw, UPSTREAM)",
		"tracker":   "ok, 42 items",
		"cost":      "failed (timed_out)",
	} {
		if !strings.Contains(lines[slug], want) {
			t.Errorf("row %q, want %q in it", lines[slug], want)
		}
	}
	for _, slug := range []string{"fresh", "oncall"} {
		if !strings.HasSuffix(strings.TrimSpace(lines[slug]), "-") {
			t.Errorf("row %q: nothing has synced, want a dash in the last column", lines[slug])
		}
	}
}

func TestLastSyncText(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	for _, tc := range []struct {
		status, reason, code string
		items                *int64
		want                 string
	}{
		{"", "", "", nil, "-"},
		{"pending", "", "", nil, "-"},
		{"ok", "", "", nil, "ok"},
		{"ok", "", "", n(0), "ok, 0 items"},
		{"ok", "", "", n(1), "ok, 1 item"},
		{"ok", "", "", n(42), "ok, 42 items"},
		{"failed", "", "", nil, "failed"},
		{"failed", "reported", "", nil, "failed (reported)"},
		{"failed", "threw", "UPSTREAM", nil, "failed (threw, UPSTREAM)"},
		{"failed", "", "UPSTREAM", nil, "failed (UPSTREAM)"},
		{"failed", "threw", "", n(3), "failed (threw)"},
		{"partial", "", "", n(3), "partial"}, // from a later Shoehorn
	} {
		if got := lastSyncText(tc.status, tc.reason, tc.code, tc.items); got != tc.want {
			t.Errorf("lastSyncText(%q, %q, %q, %v) = %q, want %q", tc.status, tc.reason, tc.code, tc.items, got, tc.want)
		}
	}
}

// A status answer without the stored status takes it from the installation, which has had it
// longer.
func TestAddonStatus_StoredStatusFromTheInstallation(t *testing.T) {
	addonRoutes(t, map[string]route{
		statusPath:    {200, `{"slug":"jira-sync","status":"ready","enabled":true}`},
		installedPath: {200, `{"itemSlug":"jira-sync","itemKind":"addon","itemVersion":"1.1.0","enabled":true,"addonStatus":"error"}`},
	})
	out, err := runAddonCommand(t, "status", "jira-sync", "--no-interactive")
	if err != nil || !strings.Contains(out, "error") || strings.Contains(out, "ready") {
		t.Errorf("printed %q, %v; want the installation's status and not the pod's", out, err)
	}
}
