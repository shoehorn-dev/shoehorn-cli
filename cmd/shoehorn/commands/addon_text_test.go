package commands

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/spf13/pflag"
)

// Text an addon wrote reaches a terminal through these commands: a log line, what a sync said, its
// last error. An addon often copies it from the system it talks to. A terminal acts on escape
// sequences in it: it rewrites what is on screen, moves the cursor, or (OSC 52) writes the
// clipboard. The security review of 2026-12-26 found these printed as they came (SEC-5).

// hostile has an OSC 52 clipboard write, a clear-screen, a C1 control (CSI in one byte), a
// right-to-left override, a line separator and a line break, around words that have to stay.
const hostile = "first\x1b]52;c;ZXZpbA==\x07 second\x1b[2J\x1b[H third\u009b31m fourth\u202egnp.exe fifth\u2028sixth\nseventh"

var mustNotPrint = []string{"\x1b", "\x07", "\u009b", "\u202e", "\u2028"}

func assertPlain(t *testing.T, what, printed string) {
	t.Helper()
	for _, bad := range mustNotPrint {
		if strings.Contains(printed, bad) {
			t.Errorf("%s printed %q: it has %q in it", what, printed, bad)
		}
	}
	for _, word := range []string{"first", "second", "third", "fourth", "fifth", "sixth", "seventh"} {
		if !strings.Contains(printed, word) {
			t.Errorf("%s printed %q: %q is gone", what, printed, word)
		}
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestAddonLine(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"plain text stays", "Synced 12 issues from PROJ", "Synced 12 issues from PROJ"},
		{"other scripts and emoji stay", "Übersicht 概要 ✅ naïve", "Übersicht 概要 ✅ naïve"},
		{"a line break is a space", "one\ntwo\r\nthree\tfour", "one two  three four"},
		{"an escape sequence loses its escape", "a\x1b[31mred\x1b[0m", "a[31mred[0m"},
		{"a clipboard write loses both ends", "\x1b]52;c;ZXZpbA==\x07", "]52;c;ZXZpbA=="},
		{"C1 controls go", "a\u009bb\u0085c\u009dd", "abcd"},
		{"NUL and DEL go", "a\x00b\x7fc", "abc"},
		{"bidi overrides and other invisible marks go", "a\u202eb\u200fc\u2066d\ufeffe", "abcde"},
		{"line and paragraph separators go", "a\u2028b\u2029c", "abc"},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := addonLine(tc.in); got != tc.want {
				t.Errorf("addonLine(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestAddonLogs_AreOnePlainLineEach(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/addons/probe/logs?limit=100", 200, asJSON(t, map[string]any{
		"entries": []map[string]string{
			{"timestamp": "2026-12-26T22:22:39Z\x1b[2J", "level": "info", "message": hostile},
			{"timestamp": "2026-12-26T22:22:40Z", "level": "odd\x1b[31m", "message": "fine"},
		},
	}))

	out, err := runAddonCommand(t, "logs", "probe", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}

	assertPlain(t, "addon logs", out)
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 {
		t.Errorf("printed %d lines for 2 entries: %q", len(lines), out)
	}
}

func TestAddonLogs_JSONKeepsWhatTheAddonWrote(t *testing.T) {
	t.Cleanup(func() { _ = rootCmd.PersistentFlags().Set("output", "table") })
	addonServer(t, http.MethodGet, "/api/v1/addons/probe/logs?limit=100", 200, asJSON(t, map[string]any{
		"entries": []map[string]string{{"timestamp": "2026-12-26T22:22:39Z", "level": "info", "message": hostile}},
	}))

	out, err := runAddonCommand(t, "logs", "probe", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}

	var entries []struct{ Message string }
	if err := json.Unmarshal([]byte(out), &entries); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(entries) != 1 || entries[0].Message != hostile {
		t.Errorf("JSON output changed the message: %q", out)
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("JSON output has a raw escape in it: %q", out)
	}
}

func TestAddonRuns_AreOnePlainLineEach(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/probe/runs?limit=20", 200, asJSON(t, map[string]any{
		"runs": []map[string]any{{
			"id": "r1", "startedBy": "manual", "requestedBy": "ann\x1b[2J", "startedAt": "2026-12-26T22:22:39Z",
			"durationMs": 12, "outcome": "failed", "error": hostile, "reason": "threw\x1b[1m", "errorCode": "UPSTREAM\x07",
		}},
	}))

	out, err := runAddonCommand(t, "runs", "probe", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}

	for _, bad := range mustNotPrint {
		if strings.Contains(out, bad) {
			t.Errorf("addon runs printed %q: it has %q in it", out, bad)
		}
	}
	// The table shows the first line of what the run said.
	for _, word := range []string{"first", "second", "third", "fourth", "threw", "UPSTREAM", "ann"} {
		if !strings.Contains(out, word) {
			t.Errorf("addon runs printed %q: %q is gone", out, word)
		}
	}
}

func TestAddonSync_SaysWhatTheAddonSaidAsPlainText(t *testing.T) {
	t.Run("a sync that failed", func(t *testing.T) {
		addonServer(t, http.MethodPost, "/api/v1/marketplace/probe/sync", 200, asJSON(t, map[string]any{
			"id": "r1", "outcome": "failed", "durationMs": 12, "error": hostile, "reason": "reported\x1b[1m",
		}))

		_, err := runAddonCommand(t, "sync", "probe", "--no-interactive")

		if err == nil {
			t.Fatal("a failed sync has to fail the command")
		}
		assertPlain(t, "addon sync's error", err.Error())
	})
	t.Run("a sync that worked", func(t *testing.T) {
		addonServer(t, http.MethodPost, "/api/v1/marketplace/probe/sync", 200, asJSON(t, map[string]any{
			"id": "r1", "outcome": "ok", "durationMs": 12, "message": hostile,
		}))

		out, err := runAddonCommand(t, "sync", "probe", "--no-interactive")

		if err != nil {
			t.Fatal(err)
		}
		assertPlain(t, "addon sync", out)
	})
}

func TestAddonStatus_ShowsTheLastErrorAsPlainText(t *testing.T) {
	addonRoutes(t, map[string]route{
		"/api/v1/addons/probe/status": {200, asJSON(t, map[string]any{
			"slug": "probe", "status": "ready", "addonStatus": "error\x1b[2J", "enabled": true, "lastError": hostile,
			"lastSyncAt": "2026-12-26T22:22:39Z\x1b[H", "syncStatus": "failed",
		})},
		"/api/v1/marketplace/installed/probe": {200, asJSON(t, map[string]any{
			"itemSlug": "probe", "itemKind": "addon", "itemVersion": "1.0.0\x1b[2J", "enabled": true,
			"name": "Probe\x1b]52;c;ZXZpbA==\x07", "schedule": "0 * * * *\x1b[2J", "syncStatus": "failed",
			"lastSyncReason": "threw\x1b[1m", "lastSyncErrorCode": "UPSTREAM\x07",
		})},
	})

	out, err := runAddonCommand(t, "status", "probe", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}

	// The command colours its own labels, and those escapes are its own. What must not be there
	// is an escape that came from the server: the clipboard write, the clear-screen, the bell.
	for _, bad := range []string{"\x1b]52", "\x1b[2J", "\x1b[H", "\x07", "\u009b", "\u202e", "\u2028"} {
		if strings.Contains(out, bad) {
			t.Errorf("addon status printed %q: it has %q in it", out, bad)
		}
	}
	for _, word := range []string{"first", "seventh", "Probe", "1.0.0", "0 * * * *", "threw", "UPSTREAM"} {
		if !strings.Contains(out, word) {
			t.Errorf("addon status printed %q: %q is gone", out, word)
		}
	}
}

func TestAddonList_ShowsEachAddonAsPlainText(t *testing.T) {
	addonRoutes(t, map[string]route{
		"/api/v1/marketplace/installed": {200, asJSON(t, map[string]any{
			"installations": []map[string]any{{
				"itemSlug": "probe\x1b[2J", "itemKind": "addon\x1b[H", "itemVersion": "1.0.0\x1b]52;c;ZXZpbA==\x07", "enabled": true,
				"addonStatus": "running\u202e", "syncStatus": "failed", "lastSyncReason": "threw\x1b[1m", "lastSyncErrorCode": "UPSTREAM\u009b",
			}},
		})},
	})

	out, err := runAddonCommand(t, "list", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}

	for _, bad := range mustNotPrint {
		if strings.Contains(out, bad) {
			t.Errorf("addon list printed %q: it has %q in it", out, bad)
		}
	}
	// What is left of an escape sequence once its escape is gone is ordinary text: "[1m".
	for _, word := range []string{"probe", "addon", "1.0.0", "running", "failed (threw[1m, UPSTREAM)"} {
		if !strings.Contains(out, word) {
			t.Errorf("addon list printed %q: %q is gone", out, word)
		}
	}
}

// Why an addon didn't load can be what its own top-level code threw. Four commands print it, and
// they printed it as it came (CR-10): the commands above were cleaned, these were missed.
func TestAddonLoadError_IsOnePlainLine(t *testing.T) {
	load := asJSON(t, map[string]any{"loaded": false, "loadError": hostile})
	for _, tc := range []struct {
		name, method, path string
		status             int
		body               string
		args               []string
	}{
		{"install", http.MethodPost, "/api/v1/marketplace/install", 201, asJSON(t, map[string]any{"itemSlug": "probe", "loaded": false, "loadError": hostile}), []string{"install", "probe"}},
		{"enable", http.MethodPost, "/api/v1/marketplace/probe/enable", 200, load, []string{"enable", "probe"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addonServer(t, tc.method, tc.path, tc.status, tc.body)

			_, err := runAddonCommand(t, append(tc.args, "--no-interactive")...)

			if err == nil {
				t.Fatal("an addon that didn't load has to fail the command")
			}
			assertPlain(t, "addon "+tc.name+"'s error", err.Error())
		})
	}

	t.Run("config", func(t *testing.T) {
		resetAddonConfigFlags(t)
		// Saving config reads what is saved first, then writes.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPut {
				_, _ = io.WriteString(w, load)
				return
			}
			_, _ = io.WriteString(w, `{"itemSlug":"probe","enabled":true,"config":{}}`)
		}))
		t.Cleanup(server.Close)
		useTestProfile(t, server.URL)

		_, err := runAddonCommand(t, "config", "probe", "--set", "region=eu")

		if err == nil {
			t.Fatal("an addon that didn't load has to fail the command")
		}
		assertPlain(t, "addon config's error", err.Error())
	})

	t.Run("reload", func(t *testing.T) {
		// A slug is the server's too. A Shoehorn that is someone else's, or an older one, can send anything.
		addonServer(t, http.MethodPost, "/api/v1/marketplace/reload", 200, asJSON(t, map[string]any{
			"reloaded": []string{"fi\x1b[2Jne"}, "failed": map[string]string{"pro\x1b[2Jbe": hostile},
		}))

		out, err := runAddonCommand(t, "reload", "--no-interactive")
		if err == nil {
			t.Fatal("an addon that didn't load has to fail the command")
		}
		// The error names the addon, in the same plain text as the line above it.
		if got := err.Error(); got != "1 of 2 addons didn't load: pro[2Jbe" {
			t.Errorf("error = %q", got)
		}

		assertPlain(t, "addon reload", out)
		for _, slug := range []string{"fi[2Jne reloaded", "pro[2Jbe failed"} {
			if !strings.Contains(out, slug) {
				t.Errorf("addon reload printed %q: %q is gone", out, slug)
			}
		}
		if lines := strings.Split(strings.TrimRight(out, "\n"), "\n"); len(lines) != 2 {
			t.Errorf("printed %d lines for 2 addons: %q", len(lines), out)
		}
	})

	t.Run("reload as JSON keeps what the server sent", func(t *testing.T) {
		t.Cleanup(func() { _ = rootCmd.PersistentFlags().Set("output", "table") })
		addonServer(t, http.MethodPost, "/api/v1/marketplace/reload", 200, asJSON(t, map[string]any{
			"reloaded": []string{}, "failed": map[string]string{"probe": hostile},
		}))

		out, err := runAddonCommand(t, "reload", "-o", "json")
		if err == nil {
			t.Fatal("an addon that didn't load has to fail the command, in JSON too")
		}

		var got struct{ Failed map[string]string }
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, out)
		}
		if got.Failed["probe"] != hostile {
			t.Errorf("JSON output changed the reason: %q", out)
		}
	})
}

// What a publish prints comes from the manifest and from the addon's own code (P-SEC-3).
func TestAddonPublish_PrintsNoControls(t *testing.T) {
	var out strings.Builder
	printPublishResult(&out, &api.AddonPublishResult{Slug: "s", Name: hostile, Version: "1.0.0", LoadError: hostile,
		AddedPermissions: []string{hostile}, LimitsLowered: []string{hostile}})
	if n := strings.Count(out.String(), "seventh"); n != 4 {
		t.Errorf("printed %d of the 4 texts: %q", n, out.String())
	}
	assertPlain(t, "the result", out.String())

	resetPublishState(t, nil)
	_, err := confirmAddedPermissions(io.Discard, []string{hostile})
	if err == nil {
		t.Fatal("no error without a terminal")
	}
	assertPlain(t, "the error without a terminal", err.Error())

	resetPublishState(t, strings.NewReader("n\n"))
	out.Reset()
	if _, err := confirmAddedPermissions(&out, []string{hostile}); err != nil {
		t.Fatal(err)
	}
	assertPlain(t, "the question", out.String())
}

// What the error says to pass to --accept-permissions reads back as the same permissions.
func TestAcceptValue_ReadsBack(t *testing.T) {
	want := []string{"entities:write", "https://api.example.com/a,b/*", `https://api.example.com/"c"/*`}
	var got []string
	flags := pflag.NewFlagSet("t", pflag.ContinueOnError)
	flags.StringSliceVar(&got, "accept-permissions", nil, "")
	if err := flags.Parse([]string{"--accept-permissions", acceptValue(want)}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("read back %q, want %q", got, want)
	}
	if got := acceptValue([]string{"a:b", "c:d"}); got != "a:b,c:d" {
		t.Errorf("acceptValue = %q", got)
	}
}

// What validate prints to paste into a pipeline is read back as the same permissions (P-API-1).
func TestPrintValidateResult_IsPlainAndPastes(t *testing.T) {
	var out strings.Builder
	printValidateResult(&out,
		&api.AddonValidateResult{Slug: "jira-sync", Version: "1.0.0", LimitsLowered: []string{hostile}},
		&api.PermissionsAddedError{Added: []string{`secret:"a key" api.example.com`, "https://api.example.com/a,b/*", hostile}})
	assertPlain(t, "validate", out.String())
	if want := `--accept-permissions '"secret:""a key"" api.example.com","https://api.example.com/a,b/*",`; !strings.Contains(out.String(), want) {
		t.Errorf("validate printed %q, want %q in it", out.String(), want)
	}
}
