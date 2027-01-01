package commands

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
)

const fourChanges = `{"changes":[
	{"id":"c4","change":"uninstalled","at":"2026-12-28T10:03:00Z","by":"ada@example.com","byType":"user","slug":"jira-sync","entitiesRemoved":42,"documentsRemoved":7,"secretsRemoved":1},
	{"id":"c3","change":"secret_set","at":"2026-12-28T10:02:00Z","by":"ci@example.com","byType":"api","slug":"jira-sync","secretKey":"api_token"},
	{"id":"c2","change":"configured","at":"2026-12-28T10:01:00Z","by":"ada@example.com","byType":"user","slug":"jira-sync","configKeys":["url","project"],"moreConfigKeys":3},
	{"id":"c1","change":"published","at":"2026-12-28T10:00:00.123Z","by":"ada@example.com","byType":"user","slug":"jira-sync","version":"1.1.0","previousVersion":"1.0.0",
	 "codeSha256":"0123456789abcdef0123","previousCodeSha256":"ffff","addedPermissions":["entities:write"]}]}`

func TestAddonChanges_Table(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/changes?limit=20", 200, fourChanges)
	out, err := runAddonCommand(t, "changes", "jira-sync", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2026-12-28T10:00:00Z", "published", "1.0.0 to 1.1.0; code 0123456789ab; adds entities:write",
		"url, project and 3 more", "secret set", "ci@example.com (API key)", "api_token", "entities removed: 42; documents removed: 7; secrets removed: 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("printed %q, want %q in it", out, want)
		}
	}
	if strings.Contains(out, "0123456789abc") {
		t.Errorf("the table has more than the start of a hash: %q", out)
	}
}

func TestAddonChanges_JSONAndLimit(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/changes?limit=4", 200, fourChanges)
	t.Cleanup(func() {
		addonChangesLimit = defaultAddonChanges
		_ = rootCmd.PersistentFlags().Set("output", "table")
	})
	out, err := runAddonCommand(t, "changes", "jira-sync", "--limit", "4", "--output", "json")
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 4 || got[3]["codeSha256"] != "0123456789abcdef0123" || got[1]["secretKey"] != "api_token" {
		t.Errorf("changes = %v, %v", got, err)
	}
}

func TestMoreChanges(t *testing.T) {
	if got := moreChanges(20); !strings.Contains(got, "newest 20") || !strings.Contains(got, "--limit, up to 100") {
		t.Errorf("20 shown: %q", got)
	}
	if got := moreChanges(maxAddonChanges); strings.Contains(got, "--limit") {
		t.Errorf("no larger limit to point at: %q", got)
	}
}

func TestAddonChanges_SaysWhenThereAreMore(t *testing.T) {
	for body, want := range map[string]bool{
		strings.TrimSuffix(fourChanges, "}") + `,"hasMore":true}`:  true,
		strings.TrimSuffix(fourChanges, "}") + `,"hasMore":false}`: false,
	} {
		addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/changes?limit=20", 200, body)
		out, err := runAddonCommand(t, "changes", "jira-sync", "--no-interactive")
		if err != nil || strings.Contains(out, "These are the newest 4 changes") != want {
			t.Errorf("more %v: printed %q, %v", want, out, err)
		}
	}
}

func TestAddonChanges_NoneAndAnOlderServer(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/changes?limit=20", 200, `{"changes":[]}`)
	out, err := runAddonCommand(t, "changes", "jira-sync", "--no-interactive")
	if err != nil || !strings.Contains(out, `No recorded changes to "jira-sync"`) {
		t.Errorf("printed %q, %v", out, err)
	}
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/changes?limit=20", 404, `404 page not found`)
	if _, err := runAddonCommand(t, "changes", "jira-sync", "--no-interactive"); err == nil || !strings.Contains(err.Error(), "needs Shoehorn 0.8.0") {
		t.Errorf("an older server: %v", err)
	}
}

func TestChangeDetails(t *testing.T) {
	for want, c := range map[string]api.ItemChange{
		"-":                         {},
		"1.0.0":                     {Version: "1.0.0", PreviousVersion: "1.0.0"},
		"1.0.0; code abc":           {Version: "1.0.0", CodeSHA256: "abc"},
		"1.1.0; frontend abc":       {Version: "1.1.0", FrontendSHA256: "abc"},
		"1.2.0":                     {Version: "1.2.0", FrontendSHA256: "abc", PreviousFrontend: "abc"},
		"1.0.0 to 1.1.0":            {Version: "1.1.0", PreviousVersion: "1.0.0", CodeSHA256: "same", PreviousCodeSHA256: "same"},
		"adds entities:read, users": {AddedPermissions: []string{"entities:read", "users"}},
	} {
		if got := changeDetails(c); got != want {
			t.Errorf("%+v: %q, want %q", c, got, want)
		}
	}
}
