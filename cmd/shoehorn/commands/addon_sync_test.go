package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
)

// addonServer answers one route with one body and counts the calls. An empty body is what
// servers older than 0.8.0 answer enable and config with: 204.
func addonServer(t *testing.T, method, path string, status int, body string) *int {
	t.Helper()
	calls := new(int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// An install asks first what the addon may do. A server before 0.8.0 doesn't say.
		if path == "/api/v1/marketplace/install" && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"kind":"addon"}`)
			return
		}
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
		{"failed, and the server says how", 200, `{"id":"r1","outcome":"failed","durationMs":40,"error":"Error: no answer","reason":"threw","errorCode":"UPSTREAM"}`,
			nil, `sync of "jira-sync" failed (threw, UPSTREAM): Error: no answer`},
		{"failed by running out of time", 200, `{"id":"r1","outcome":"failed","durationMs":30000,"error":"execution timeout of 30s","reason":"timed_out"}`,
			nil, `sync of "jira-sync" failed (timed_out): execution timeout of 30s`},
		// A later Shoehorn can answer an outcome this CLI has never heard of. A pipeline doesn't go on.
		{"an outcome nobody knows", 200, `{"id":"r1","outcome":"partial","durationMs":40}`, nil, `the sync of "jira-sync" (run r1) ended as "partial", which this CLI doesn't know`},
		{"no outcome", 200, `{"id":"r1","durationMs":40}`, nil, `the sync of "jira-sync" (run r1) has no outcome`},
		// A 202 that doesn't name its run can't be waited for, and isn't a sync that went well.
		{"still running, and the run isn't named", 202, `{"running":true}`, nil, `the sync of "jira-sync" has no outcome yet: it is still going, or Shoehorn went down while it ran. See its runs with: shoehorn addon runs jira-sync`},
		{"refused", 409, `{"error":{"code":"ADDON_SWITCHED_OFF","message":"This addon is switched off."}}`, nil, "This addon is switched off."},
		// The proxy's own page: Shoehorn went away while it ran the sync.
		{"cut off by a proxy", 502, "<html>\n<h1>502 Bad Gateway</h1>\n</html>", nil,
			`the connection to Shoehorn broke before the sync of "jira-sync" ended. It may still be going. See its runs with: shoehorn addon runs jira-sync (sync addon: API error (502)`},
		{"no room, says Shoehorn itself", 503, `{"error":{"code":"ADDON_BUSY","message":"No room for it."}}`, nil, "sync addon: API error (503/ADDON_BUSY): No room for it."},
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

// Without a proxy in between, the connection itself breaks. One that was never made started nothing,
// and neither did one that Shoehorn's certificate stopped.
func TestSyncCutOff(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer ts.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	defer untrusted.Close()
	for _, tc := range []struct {
		name, server string
		cutOff       bool
	}{{"broke", ts.URL, true}, {"never made", closed.URL, false}, {"not trusted", untrusted.URL, false}} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := api.NewClient(tc.server).SyncAddon(context.Background(), "jira-sync")
			if err == nil {
				t.Fatal("no error")
			}
			got := syncCutOff("jira-sync", err)
			if said := strings.Contains(got.Error(), "broke before the sync"); said != tc.cutOff || !errors.Is(got, err) {
				t.Fatalf("syncCutOff = %v, want cut off %v and the cause kept", got, tc.cutOff)
			}
		})
	}
}

// Whoever stopped the command knows that it was stopped.
func TestSyncCutOff_AnInterruptIsNoBrokenConnection(t *testing.T) {
	err := fmt.Errorf("sync addon: %w", &api.UnansweredError{Err: context.Canceled})
	if got := syncCutOff("jira-sync", err); got.Error() != err.Error() {
		t.Fatalf("syncCutOff = %v, want the error as it is", got)
	}
}

// A later Shoehorn can list a run before it has ended. That one isn't the answer yet.
func TestWaitForSync_WaitsForAnOutcomeItKnows(t *testing.T) {
	fastSyncWait(t, time.Millisecond, 5*time.Second)
	outcomes := []string{"running", "", "ok"}
	polls := 0
	runs := func(context.Context) ([]api.AddonRun, error) {
		outcome := outcomes[min(polls, len(outcomes)-1)]
		polls++
		return []api.AddonRun{{ID: "r1", Outcome: outcome}}, nil
	}
	got, err := waitForSync(context.Background(), "jira-sync", &api.AddonSync{AddonRun: api.AddonRun{ID: "r1"}, Running: true}, runs)
	if err != nil || got.Outcome != "ok" || polls != 3 {
		t.Fatalf("waitForSync = %+v, %v after %d polls, want ok after 3", got, err, polls)
	}
}

// One that is still listed as running when the wait is over has no outcome yet. "Ended as running" would
// be nonsense, and so would a failure.
func TestWaitForSync_StillListedAsRunning(t *testing.T) {
	fastSyncWait(t, time.Millisecond, 30*time.Millisecond)
	runs := func(context.Context) ([]api.AddonRun, error) {
		return []api.AddonRun{{ID: "r1", Outcome: api.AddonRunRunning, DurationMs: 61000}}, nil
	}
	got, err := waitForSync(context.Background(), "jira-sync", &api.AddonSync{AddonRun: api.AddonRun{ID: "r1"}, Running: true}, runs)
	if err != nil || !got.Running || got.Outcome != "" {
		t.Fatalf("waitForSync = %+v, %v, want the sync as it was, still running", got, err)
	}
}

// One that never gets an outcome this CLI knows comes back as it was listed.
func TestWaitForSync_GivesTheOutcomeItDoesNotKnow(t *testing.T) {
	fastSyncWait(t, time.Millisecond, 30*time.Millisecond)
	runs := func(context.Context) ([]api.AddonRun, error) {
		return []api.AddonRun{{ID: "r1", Outcome: "partial"}}, nil
	}
	got, err := waitForSync(context.Background(), "jira-sync", &api.AddonSync{AddonRun: api.AddonRun{ID: "r1"}, Running: true}, runs)
	if err != nil || got.Running || got.Outcome != "partial" {
		t.Fatalf("waitForSync = %+v, %v, want the run as it was listed", got, err)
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

// A run says how it failed in fixed words, next to what the addon said (Shoehorn 0.8.0). A run
// from a server that doesn't say, and a run that was ok, show a dash.
func TestAddonRuns_TableSaysHowARunFailed(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/runs?limit=20", 200, `{"runs":[
	{"id":"r4","startedBy":"schedule","startedAt":"2026-12-26T10:15:00Z","durationMs":812,"outcome":"failed","error":"Error: no answer","reason":"threw","errorCode":"UPSTREAM"},
	{"id":"r3","startedBy":"schedule","startedAt":"2026-12-26T10:10:00Z","durationMs":40,"outcome":"failed","error":"Jira said 401","reason":"reported"},
	{"id":"r2","startedBy":"schedule","startedAt":"2026-12-26T10:05:00Z","durationMs":40,"outcome":"failed","error":"from an older server"},
	{"id":"r1","startedBy":"schedule","startedAt":"2026-12-26T10:00:00Z","durationMs":1234,"outcome":"ok","itemsSynced":7}]}`)
	out, err := runAddonCommand(t, "runs", "jira-sync", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out, "\n")
	row := func(started string) string {
		for _, line := range lines {
			if strings.Contains(line, started) {
				return line
			}
		}
		t.Fatalf("no row for %s in %q", started, out)
		return ""
	}
	if !strings.Contains(strings.ToLower(out), "reason") {
		t.Errorf("no Reason column: %q", out)
	}
	for started, want := range map[string]string{
		"10:15:00Z": "threw, UPSTREAM",
		"10:10:00Z": "reported",
	} {
		if !strings.Contains(row(started), want) {
			t.Errorf("row %s = %q, want %q in it", started, row(started), want)
		}
	}
	// Without a reason the cell holds a dash, between the outcome and the duration.
	for started, cells := range map[string]*regexp.Regexp{
		"10:05:00Z": regexp.MustCompile(`failed\s+-\s+40ms`),
		"10:00:00Z": regexp.MustCompile(`ok\s+-\s+1\.2s`),
	} {
		if !cells.MatchString(row(started)) {
			t.Errorf("row %s = %q, want it to match %s", started, row(started), cells)
		}
	}
	for _, started := range []string{"10:05:00Z", "10:00:00Z"} {
		for _, word := range []string{"threw", "reported", "timed_out", "crashed", "UPSTREAM"} {
			if strings.Contains(row(started), word) {
				t.Errorf("row %s = %q: it has no reason, but says %q", started, row(started), word)
			}
		}
	}
}

// Nobody knows when a lost run ended, so "0s" would be made up. A running one has the time it has taken so far.
func TestAddonRuns_TableOfARunningAndALostRun(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/runs?limit=20", 200, `{"runs":[
	{"id":"r2","startedBy":"schedule","startedAt":"2026-12-26T10:15:00Z","durationMs":12400,"outcome":"running"},
	{"id":"r1","startedBy":"schedule","startedAt":"2026-12-26T10:10:00Z","durationMs":0,"outcome":"failed","error":"Shoehorn went down while this sync ran, or couldn't save how it ended.","reason":"lost"}]}`)
	out, err := runAddonCommand(t, "runs", "jira-sync", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []*regexp.Regexp{
		regexp.MustCompile(`10:15:00Z\s+schedule\s+running\s+-\s+12\.4s`),
		regexp.MustCompile(`10:10:00Z\s+schedule\s+failed\s+lost\s+-\s+-\s+Shoehorn went down`),
	} {
		if !want.MatchString(out) {
			t.Errorf("printed %q, want it to match %s", out, want)
		}
	}
}

func TestRunReason(t *testing.T) {
	for want, run := range map[string]api.AddonRun{
		"threw, UPSTREAM": {Reason: "threw", ErrorCode: "UPSTREAM"},
		"timed_out":       {Reason: "timed_out"},
		"UPSTREAM":        {ErrorCode: "UPSTREAM"},
		"":                {},
	} {
		if got := runReason(run); got != want {
			t.Errorf("runReason(%+v) = %q, want %q", run, got, want)
		}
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

// --output json passes on the reason and the code as the server sent them.
func TestAddonRuns_JSONCarriesTheReasonAndTheCode(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/runs?limit=20", 200,
		`{"runs":[{"id":"r4","startedBy":"schedule","startedAt":"2026-12-26T10:15:00Z","durationMs":812,"outcome":"failed","error":"Error: no answer","reason":"threw","errorCode":"UPSTREAM"}]}`)
	t.Cleanup(func() { _ = rootCmd.PersistentFlags().Set("output", "table") })
	out, err := runAddonCommand(t, "runs", "jira-sync", "--output", "json")
	if err != nil {
		t.Fatal(err)
	}
	var runs []map[string]any
	if err := json.Unmarshal([]byte(out), &runs); err != nil || len(runs) != 1 || runs[0]["reason"] != "threw" || runs[0]["errorCode"] != "UPSTREAM" {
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
	addonRoutes(t, map[string]route{
		statusPath:    {200, `{"slug":"jira-sync","status":"ready","enabled":true,"autoDisabled":true,"consecutiveErrors":5,"lastError":"boom"}`},
		installedPath: {200, `{"itemSlug":"jira-sync","itemKind":"addon","itemVersion":"1.0.0","enabled":true}`},
	})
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
	installed := route{200, `{"itemSlug":"jira-sync","itemKind":"addon","itemVersion":"1.0.0","enabled":true}`}
	addonRoutes(t, map[string]route{
		statusPath:    {200, `{"slug":"jira-sync","status":"running","enabled":true,"limits":{"memoryMb":128,"routeSeconds":5,"httpPerMinute":200}}`},
		installedPath: installed,
	})
	out, err := runAddonCommand(t, "status", "jira-sync", "--no-interactive")
	if err != nil || !strings.Contains(out, "128 MB, 5 s a call, 200 HTTP requests a minute") || strings.Contains(out, "turned off") {
		t.Errorf("printed %q, %v", out, err)
	}

	addonRoutes(t, map[string]route{
		statusPath:    {200, `{"slug":"jira-sync","status":"stopped","enabled":true,"addonsOff":true}`},
		installedPath: installed,
	})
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
