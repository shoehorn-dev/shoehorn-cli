package commands

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
)

func TestAddonRetireAndRestore(t *testing.T) {
	for act, tc := range map[string]struct{ status, says string }{
		"retire":  {"deprecated", `Addon "jira-sync" is retired. Nobody can install it, and it keeps running where it is installed.`},
		"restore": {"approved", `Addon "jira-sync" is in the marketplace again.`},
	} {
		t.Run(act, func(t *testing.T) {
			calls := addonServer(t, http.MethodPost, "/api/v1/marketplace/jira-sync/"+act, 200, `{"slug":"jira-sync","status":"`+tc.status+`"}`)
			out, err := runAddonCommand(t, act, "jira-sync", "--no-interactive")
			if err != nil || !strings.Contains(out, tc.says) || *calls != 1 {
				t.Errorf("printed %q (%v, %d calls), want %q", out, err, *calls, tc.says)
			}
			if out, err = runAddonCommand(t, act, "jira-sync", "-o", "json"); err != nil || !strings.Contains(out, `"status": "`+tc.status+`"`) {
				t.Errorf("as JSON: %q (%v)", out, err)
			}
		})
	}
}

func TestAddonRetire_Refusals(t *testing.T) {
	for name, tc := range map[string]struct {
		status     int
		body, says string
	}{
		"an older server":  {404, "404 page not found", "this needs Shoehorn 0.8.0 or later"},
		"an unknown addon": {404, `{"error":{"code":"NOT_FOUND","message":"Marketplace item not found"}}`, "Marketplace item not found"},
		"no permission":    {403, `{"error":{"code":"FORBIDDEN","message":"Only administrators can retire or restore an item"}}`, "Only administrators"},
	} {
		t.Run(name, func(t *testing.T) {
			addonServer(t, http.MethodPost, "/api/v1/marketplace/jira-sync/retire", tc.status, tc.body)
			if _, err := runAddonCommand(t, "retire", "jira-sync", "--no-interactive"); err == nil || !strings.Contains(err.Error(), tc.says) {
				t.Errorf("error = %v, want %q", err, tc.says)
			}
		})
	}
}

func TestAddonBrowse_Retired(t *testing.T) {
	t.Cleanup(func() { addonBrowseRetired = false })
	const path = "/api/v1/marketplace?kind=addon&limit=100&offset=0&status=deprecated"
	for name, tc := range map[string]struct{ body, out, err string }{
		"some":          {`{"items":[{"slug":"old-sync","name":"Old","version":"1.0.0","status":"deprecated"}],"pagination":{"total":1}}`, "old-sync", ""},
		"none":          {`{"items":[],"pagination":{"total":0}}`, "No retired addons.", ""},
		"not permitted": {`{"items":[{"slug":"jira-sync","status":"approved"}],"pagination":{"total":1}}`, "", api.ErrMayNotListRetired.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			addonServer(t, http.MethodGet, path, 200, tc.body)
			out, err := runAddonCommand(t, "browse", "--retired", "--no-interactive")
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) || strings.Contains(out, "jira-sync") {
					t.Errorf("printed %q (%v), want the error %q", out, err, tc.err)
				}
				return
			}
			if err != nil || !strings.Contains(out, tc.out) {
				t.Errorf("printed %q (%v), want %q", out, err, tc.out)
			}
		})
	}
}

func TestAddonStatus_Retired(t *testing.T) {
	for retired, want := range map[string]bool{"true": true, "false": false} {
		addonRoutes(t, map[string]route{
			statusPath:    {200, `{"slug":"jira-sync","status":"ready","addonStatus":"running","enabled":true}`},
			installedPath: {200, `{"itemSlug":"jira-sync","itemKind":"addon","itemVersion":"1.0.1","enabled":true,"retired":` + retired + `}`},
		})
		out, err := runAddonCommand(t, "status", "jira-sync", "--no-interactive")
		if err != nil || strings.Contains(out, "Nobody can install it") != want {
			t.Errorf("retired %s: printed %q (%v)", retired, out, err)
		}
	}
}

// The address to give a service that signs its webhooks, for an addon that takes them.
func TestAddonStatus_WebhookAddress(t *testing.T) {
	const path = "/api/v1/webhooks/addons/jira-sync/signed"
	for _, given := range []string{"", path} {
		addonRoutes(t, map[string]route{
			statusPath:    {200, `{"slug":"jira-sync","status":"ready","addonStatus":"running","enabled":true}`},
			installedPath: {200, `{"itemSlug":"jira-sync","itemKind":"addon","itemVersion":"1.0.1","enabled":true,"webhookPath":"` + given + `"}`},
		})
		out, err := runAddonCommand(t, "status", "jira-sync", "--no-interactive")
		if err != nil || strings.Contains(out, "http://127.0.0.1") != (given != "") || strings.Contains(out, path) != (given != "") {
			t.Errorf("path %q: printed %q (%v)", given, out, err)
		}
		out, err = runAddonCommand(t, "status", "jira-sync", "-o", "json")
		if err != nil || strings.Contains(out, `"webhookPath": "`+path+`"`) != (given != "") {
			t.Errorf("path %q as JSON: printed %q (%v)", given, out, err)
		}
	}
}

func TestPrintPublishResult_Retired(t *testing.T) {
	var out bytes.Buffer
	printPublishResult(&out, &api.AddonPublishResult{Slug: "old-sync", Version: "1.0.1", Loaded: true, Retired: true})
	if !strings.Contains(out.String(), "Still retired: nobody can install it. Bring it back with: shoehorn addon restore old-sync") {
		t.Errorf("printed %q", out.String())
	}
	out.Reset()
	printPublishResult(&out, &api.AddonPublishResult{Slug: "jira-sync", Version: "1.0.1", Loaded: true})
	if strings.Contains(out.String(), "etired") {
		t.Errorf("an addon that isn't retired: %q", out.String())
	}
}
