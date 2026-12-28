package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// addonHandler serves the test profile's API with h.
func addonHandler(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	useTestProfile(t, server.URL)
}

func answerJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// asTable resets the output flag after a test that asked for JSON or YAML: tests share one
// command tree.
func asTable(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { _ = rootCmd.PersistentFlags().Set("output", "table") })
}

// A publish stores the version also when its code then doesn't load, and the old version keeps
// running, or none does. The command printed that and exited 0, so a pipeline was green over an
// addon that didn't run (API-2). install, enable and config --set already fail for the same.
func TestAddonPublish_FailsWhenTheVersionDidNotLoad(t *testing.T) {
	resetPublishState(t, nil)
	addonHandler(t, func(w http.ResponseWriter, _ *http.Request) {
		answerJSON(w, http.StatusOK, `{"slug":"test-addon","name":"Test Addon","version":"0.1.1","created":false,
			"installed":true,"loaded":false,"loadError":"ReferenceError: jira is not defined\u001b[2J"}`)
	})
	dir := writeTestAddonDir(t, "test-addon")

	out, err := runRoot(t, "addon", "publish", "--dir", dir)

	if err == nil || !strings.Contains(err.Error(), `"test-addon" is published, but it didn't load: ReferenceError: jira is not defined`) {
		t.Fatalf("error = %v, want it to say the version is published and didn't load", err)
	}
	if strings.Contains(err.Error(), "\x1b") {
		t.Errorf("the error carries a raw escape: %q", err.Error())
	}
	if !strings.Contains(out, `Addon "test-addon" updated (version 0.1.1).`) || !strings.Contains(out, "It didn't load") {
		t.Errorf("printed %q, want the publish and that it didn't load", out)
	}
}

func TestAddonPublish_SucceedsWhenTheVersionLoaded(t *testing.T) {
	resetPublishState(t, nil)
	addonHandler(t, func(w http.ResponseWriter, _ *http.Request) { answerPublished(w, false, nil) })
	dir := writeTestAddonDir(t, "test-addon")

	if out, err := runRoot(t, "addon", "publish", "--dir", dir); err != nil || !strings.Contains(out, "Running this version.") {
		t.Fatalf("out %q, error %v", out, err)
	}
}

// For a script: publish and validate print their result as JSON when asked, as every other addon
// command does (API-14).
func TestAddonPublish_JSON(t *testing.T) {
	asTable(t)
	resetPublishState(t, nil)
	addonHandler(t, func(w http.ResponseWriter, _ *http.Request) {
		answerJSON(w, http.StatusOK, `{"slug":"test-addon","name":"Test Addon","version":"0.1.1","created":false,"installed":true,"loaded":false,"loadError":"bad build"}`)
	})
	dir := writeTestAddonDir(t, "test-addon")

	var out string
	var err error
	printed := captureStdout(t, func() { out, err = runRoot(t, "addon", "publish", "--dir", dir, "-o", "json") })

	if err == nil {
		t.Error("a version that didn't load is an error in JSON too")
	}
	var got map[string]any
	if jsonErr := json.Unmarshal([]byte(printed), &got); jsonErr != nil {
		t.Fatalf("stdout isn't one JSON document: %v\n%q (other output: %q)", jsonErr, printed, out)
	}
	if got["slug"] != "test-addon" || got["version"] != "0.1.1" || got["loaded"] != false || got["loadError"] != "bad build" {
		t.Errorf("JSON = %v", got)
	}
}

// A reload answers 200 also when some addons didn't load.
func TestAddonReload_FailsWhenAnAddonDidNotLoad(t *testing.T) {
	addonHandler(t, func(w http.ResponseWriter, _ *http.Request) {
		answerJSON(w, http.StatusOK, `{"reloaded":["jira-sync"],"failed":{"broken":"bad build","older":"needs Shoehorn 0.9.0"}}`)
	})

	out, err := runAddonCommand(t, "reload", "--no-interactive")

	if err == nil || !strings.Contains(err.Error(), "2 of 3 addons didn't load: broken, older") {
		t.Fatalf("error = %v, want it to count and name the addons that didn't load", err)
	}
	for _, want := range []string{"jira-sync reloaded", "broken failed", "bad build"} {
		if !strings.Contains(out, want) {
			t.Errorf("printed %q, want %q in it", out, want)
		}
	}
}

func TestAddonReload_SucceedsWhenAllLoaded(t *testing.T) {
	addonHandler(t, func(w http.ResponseWriter, _ *http.Request) {
		answerJSON(w, http.StatusOK, `{"reloaded":["jira-sync"]}`)
	})
	if _, err := runAddonCommand(t, "reload", "--no-interactive"); err != nil {
		t.Fatal(err)
	}
}

// The status route answers 200 "not_loaded" for a slug nobody installed. The command printed that
// and exited 0, so a typo read as an addon that is installed and not running (API-11).
func TestAddonStatus_OfAnAddonThatIsNotInstalled(t *testing.T) {
	const notLoaded = `{"slug":"jira-snyc","status":"not_loaded","enabled":false}`
	cases := []struct {
		name      string
		installed route
		wantErr   string
	}{
		{"not installed", route{404, `{"error":{"code":"NOT_FOUND","message":"Item is not installed"}}`}, `addon "jira-snyc" isn't installed`},
		{"a key that may not read installations", route{403, `{"error":{"code":"FORBIDDEN","message":"no"}}`}, ""},
		{"a Shoehorn without the route", route{404, `404 page not found`}, ""},
		{"installed", route{200, `{"itemSlug":"jira-snyc","itemKind":"addon","itemVersion":"1.0.0","enabled":true}`}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			addonRoutes(t, map[string]route{
				"/api/v1/addons/jira-snyc/status":         {200, notLoaded},
				"/api/v1/marketplace/installed/jira-snyc": tc.installed,
			})
			out, err := runAddonCommand(t, "status", "jira-snyc", "--no-interactive")
			if tc.wantErr == "" {
				if err != nil || !strings.Contains(out, "jira-snyc") {
					t.Fatalf("out %q, error %v: want the status shown", out, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
			if strings.Contains(out, "not_loaded") {
				t.Errorf("printed a status for an addon that isn't installed: %q", out)
			}
		})
	}
}

// syncThenRuns answers the sync with 202 and the id of its run, and the runs list with what
// listed gives for each call.
func syncThenRuns(t *testing.T, listed func(call int32) string) *atomic.Int32 {
	t.Helper()
	var lists atomic.Int32
	addonHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/marketplace/jira-sync/sync":
			answerJSON(w, http.StatusAccepted, `{"running":true,"id":"run-9","startedAt":"2026-12-27T04:00:00Z"}`)
		case "GET /api/v1/marketplace/jira-sync/runs":
			answerJSON(w, http.StatusOK, listed(lists.Add(1)))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
		}
	})
	return &lists
}

func fastSyncWait(t *testing.T, every, atMost time.Duration) {
	t.Helper()
	prevEvery, prevFor := syncPollEvery, syncPollFor
	syncPollEvery, syncPollFor = every, atMost
	t.Cleanup(func() { syncPollEvery, syncPollFor = prevEvery, prevFor })
}

// A sync that is still going after 20 seconds answers 202. The command printed "still running" and
// exited 0, whatever the sync then did, so the docs' "fails when the sync fails" held only for a
// short sync (API-6). The answer names the run now, and the command waits for it.
func TestAddonSync_WaitsForASyncThatIsStillRunning(t *testing.T) {
	const other = `{"id":"run-8","startedBy":"schedule","startedAt":"2026-12-27T03:55:00Z","durationMs":900,"outcome":"ok","itemsSynced":3}`
	run := func(rest string) string {
		return `{"runs":[{"id":"run-9","startedBy":"manual","startedAt":"2026-12-27T04:00:00Z","durationMs":25000,` + rest + `},` + other + `]}`
	}
	cases := []struct {
		name    string
		ended   string
		want    string
		wantErr string
	}{
		{"it ends ok", run(`"outcome":"ok","itemsSynced":120`), "synced in 25s", ""},
		{"it fails", run(`"outcome":"failed","error":"HTTP 401","reason":"reported"`), "", `sync of "jira-sync" failed (reported): HTTP 401`},
		{"it throws", run(`"outcome":"failed","error":"Error: no answer","reason":"threw","errorCode":"UPSTREAM"`), "", `sync of "jira-sync" failed (threw, UPSTREAM): Error: no answer`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fastSyncWait(t, time.Millisecond, 5*time.Second)
			lists := syncThenRuns(t, func(call int32) string {
				if call < 3 {
					return `{"runs":[` + other + `]}` // another run is there; the one that was started isn't yet
				}
				return tc.ended
			})

			out, err := runAddonCommand(t, "sync", "jira-sync", "--no-interactive")

			if tc.wantErr == "" && err != nil {
				t.Fatalf("error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("printed %q, want %q in it", out, tc.want)
			}
			if tc.want != "" && !strings.Contains(out, "Items: 120") {
				t.Errorf("printed %q, want the run that was started and not the scheduled one", out)
			}
			if lists.Load() != 3 {
				t.Errorf("asked for the runs %d times, want until the run was there (3)", lists.Load())
			}
		})
	}
}

// A sync whose run never shows up isn't a sync that went well.
func TestAddonSync_FailsWhenTheRunNeverShowsUp(t *testing.T) {
	fastSyncWait(t, time.Millisecond, 30*time.Millisecond)
	lists := syncThenRuns(t, func(int32) string { return `{"runs":[]}` })

	out, err := runAddonCommand(t, "sync", "jira-sync", "--no-interactive")

	// It may also have been stopped: a reload, a disable or a restart ends a sync without a record,
	// and "hasn't ended yet" was untrue for those (EH-13).
	for _, want := range []string{`the sync of "jira-sync" has no outcome yet (run run-9)`, "still going", "went down while it ran", "shoehorn addon runs jira-sync"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v (printed %q), want %q in it", err, out, want)
		}
	}
	if lists.Load() < 2 {
		t.Errorf("asked for the runs %d times, want more than once", lists.Load())
	}
}

func TestAddonSync_FailsWhenTheRunsCannotBeRead(t *testing.T) {
	fastSyncWait(t, time.Millisecond, 5*time.Second)
	addonHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			answerJSON(w, http.StatusAccepted, `{"running":true,"id":"run-9","startedAt":"2026-12-27T04:00:00Z"}`)
			return
		}
		answerJSON(w, http.StatusForbidden, `{"error":{"code":"FORBIDDEN","message":"This key can't read runs."}}`)
	})

	_, err := runAddonCommand(t, "sync", "jira-sync", "--no-interactive")

	for _, want := range []string{"This key can't read runs.", `the sync of "jira-sync" was started (run run-9)`, "shoehorn addon runs jira-sync"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want %q in it", err, want)
		}
	}
}

// With nothing to list, JSON output is an empty list and not null: `jq '.[]'` fails on null
// (API-14).
func TestAddonLists_AreEmptyListsInJSON(t *testing.T) {
	asTable(t)
	cases := []struct {
		name, path, body string
		args             []string
	}{
		{"list", "/api/v1/marketplace/installed", `{"installations":[]}`, []string{"list"}},
		{"list, from a server that says null", "/api/v1/marketplace/installed", `{"installations":null}`, []string{"list"}},
		{"logs", "/api/v1/addons/probe/logs?limit=100", `{"entries":[]}`, []string{"logs", "probe"}},
		{"browse", "/api/v1/marketplace?kind=addon&limit=100&offset=0", `{"items":[],"pagination":{"total":0,"limit":100,"offset":0}}`, []string{"browse"}},
		{"runs", "/api/v1/marketplace/probe/runs?limit=20", `{"runs":[]}`, []string{"runs", "probe"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			addonServer(t, http.MethodGet, tc.path, 200, tc.body)
			out, err := runAddonCommand(t, append(tc.args, "-o", "json")...)
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(out) != "[]" {
				t.Errorf("printed %q, want []", out)
			}
		})
	}
}

// A line's fields are shown after its message, as plain text (API-9).
func TestAddonLogs_ShowTheFieldsOfALine(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/addons/probe/logs?limit=100", 200, asJSON(t, map[string]any{
		"entries": []map[string]any{
			{"timestamp": "2026-12-27T04:00:00Z", "level": "error", "message": "request failed",
				"fields": map[string]any{"url": "https://api.example.com/x", "status": 503, "note": hostile}},
			{"timestamp": "2026-12-27T04:00:01Z", "level": "warn", "message": "a cycle", "fieldsLeftOut": true},
			{"timestamp": "2026-12-27T04:00:02Z", "level": "info", "message": "plain"},
		},
	}))

	out, err := runAddonCommand(t, "logs", "probe", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}

	assertPlain(t, "addon logs", out)
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("printed %d lines for 3 entries: %q", len(lines), out)
	}
	for _, want := range []string{`request failed  `, `"status":503`, `"url":"https://api.example.com/x"`} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("line %q, want %q in it", lines[0], want)
		}
	}
	if !strings.Contains(lines[1], "a cycle  (its fields couldn't be written)") {
		t.Errorf("line %q, want it to say the fields were left out", lines[1])
	}
	if !strings.HasSuffix(lines[2], "plain") {
		t.Errorf("line %q: a line without fields ends with its message", lines[2])
	}
}

func TestAddonLogs_JSONKeepsTheFields(t *testing.T) {
	asTable(t)
	addonServer(t, http.MethodGet, "/api/v1/addons/probe/logs?limit=100", 200,
		`{"entries":[{"timestamp":"2026-12-27T04:00:00Z","level":"error","message":"request failed","fields":{"status":503}},
		{"timestamp":"2026-12-27T04:00:01Z","level":"warn","message":"a cycle","fieldsLeftOut":true}]}`)

	out, err := runAddonCommand(t, "logs", "probe", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(out), &entries); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(entries) != 2 || fmt.Sprint(entries[0]["fields"]) != "map[status:503]" || entries[1]["fieldsLeftOut"] != true {
		t.Errorf("JSON = %v", entries)
	}
	if _, has := entries[1]["fields"]; has {
		t.Errorf("a line without fields has a fields key: %v", entries[1])
	}
}

// A line names the sync run or the request that wrote it (Shoehorn 0.8.0). JSON and YAML keep the
// two names, so the lines of one run can be picked out; the plain lines stay as they are.
func TestAddonLogs_JSONKeepsWhichRunWroteALine(t *testing.T) {
	asTable(t)
	addonServer(t, http.MethodGet, "/api/v1/addons/probe/logs?limit=100", 200,
		`{"entries":[{"timestamp":"2026-12-27T04:00:00Z","level":"warn","message":"from the sync","runId":"72340754-df79-4aa2-98f9-31a30b056815"},
		{"timestamp":"2026-12-27T04:00:01Z","level":"info","message":"from a route","requestId":"req_734e65f7"},
		{"timestamp":"2026-12-27T04:00:02Z","level":"warn","message":"from the load"}]}`)

	out, err := runAddonCommand(t, "logs", "probe", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(out), &entries); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(entries) != 3 || entries[0]["runId"] != "72340754-df79-4aa2-98f9-31a30b056815" || entries[1]["requestId"] != "req_734e65f7" {
		t.Errorf("JSON = %v", entries)
	}
	for _, name := range []string{"runId", "requestId"} {
		if _, has := entries[2][name]; has {
			t.Errorf("a line from outside a run has %s: %v", name, entries[2])
		}
	}
	if _, has := entries[0]["requestId"]; has {
		t.Errorf("a sync's line has a request id: %v", entries[0])
	}

	plain, err := runAddonCommand(t, "logs", "probe")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain, "72340754") || strings.Contains(plain, "req_734e65f7") {
		t.Errorf("the plain lines carry ids:\n%s", plain)
	}
}

// The marketplace answers a page at a time. browse read the first and showed it as all there is
// (API-8).
func TestAddonBrowse_ReadsEveryPage(t *testing.T) {
	asTable(t)
	var asked []string
	addonHandler(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RawQuery)
		item := func(n int) string {
			return fmt.Sprintf(`{"slug":"addon-%03d","name":"Addon %d","kind":"addon","version":"1.0.0"}`, n, n)
		}
		var items []string
		switch r.URL.Query().Get("offset") {
		case "0":
			for n := range 100 {
				items = append(items, item(n))
			}
		case "100":
			for n := 100; n < 130; n++ {
				items = append(items, item(n))
			}
		}
		answerJSON(w, http.StatusOK, `{"items":[`+strings.Join(items, ",")+`],"pagination":{"total":130,"limit":100,"offset":`+r.URL.Query().Get("offset")+`}}`)
	})

	out, err := runAddonCommand(t, "browse", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if len(items) != 130 || items[129]["slug"] != "addon-129" {
		t.Errorf("listed %d addons, want all 130", len(items))
	}
	if want := []string{"kind=addon&limit=100&offset=0", "kind=addon&limit=100&offset=100"}; fmt.Sprint(asked) != fmt.Sprint(want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
}

// A Shoehorn before 0.8.0 reports the limit it was sent and may give fewer items than that. The
// pages are followed by what came back, and a page with nothing ends the list.
func TestAddonBrowse_StopsWhenAPageIsEmpty(t *testing.T) {
	asTable(t)
	calls := 0
	addonHandler(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("offset") == "0" {
			answerJSON(w, http.StatusOK, `{"items":[{"slug":"a","name":"A"}],"pagination":{"total":9,"limit":100,"offset":0}}`)
			return
		}
		answerJSON(w, http.StatusOK, `{"items":[],"pagination":{"total":9,"limit":100,"offset":1}}`)
	})

	out, err := runAddonCommand(t, "browse", "-o", "json")
	if err != nil || calls != 2 {
		t.Fatalf("%d calls, error %v, out %q", calls, err, out)
	}
}

func TestAddonBrowse_ShowsNamesAsPlainText(t *testing.T) {
	addonHandler(t, func(w http.ResponseWriter, _ *http.Request) {
		answerJSON(w, http.StatusOK, asJSON(t, map[string]any{
			"items":      []map[string]string{{"slug": "probe", "name": hostile, "version": "1.0.0", "category": hostile, "tier": "free"}},
			"pagination": map[string]int{"total": 1, "limit": 100, "offset": 0},
		}))
	})
	out, err := runAddonCommand(t, "browse", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}
	assertPlain(t, "addon browse", out)
}
