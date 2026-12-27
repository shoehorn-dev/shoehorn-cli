package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestListInstalledAddons_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/marketplace/installed" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Method != http.MethodGet {
			t.Errorf("unexpected method: %s", r.Method)
		}
		json.NewEncoder(w).Encode(map[string]any{
			"installations": []map[string]any{
				{"itemSlug": "jira-sync", "itemKind": "addon", "itemVersion": "1.0.0", "enabled": true, "addonStatus": "running"},
				{"itemSlug": "pagerduty", "itemKind": "addon", "itemVersion": "2.1.0", "enabled": false, "addonStatus": "stopped"},
			},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	addons, err := client.ListInstalledAddons(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(addons) != 2 {
		t.Fatalf("expected 2 addons, got %d", len(addons))
	}
	if addons[0].Slug != "jira-sync" {
		t.Errorf("expected slug jira-sync, got %s", addons[0].Slug)
	}
	if !addons[0].Enabled {
		t.Error("expected first addon to be enabled")
	}
	if addons[1].AddonStatus != "stopped" {
		t.Errorf("expected status stopped, got %s", addons[1].AddonStatus)
	}
}

func TestListInstalledAddons_Empty(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"installations": []any{},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	addons, err := client.ListInstalledAddons(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(addons) != 0 {
		t.Fatalf("expected 0 addons, got %d", len(addons))
	}
}

func TestGetAddonStatus_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/addons/jira-sync/status" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{
			"slug":          "jira-sync",
			"status":        "active",
			"enabled":       true,
			"execCount":     42,
			"errorCount":    3,
			"vmMemoryBytes": 1048576,
		})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	status, err := client.GetAddonStatus(context.Background(), "jira-sync")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status.Slug != "jira-sync" {
		t.Errorf("expected slug jira-sync, got %s", status.Slug)
	}
	if status.ExecCount != 42 {
		t.Errorf("expected 42 execs, got %d", status.ExecCount)
	}
	if status.VMMemory != 1048576 {
		t.Errorf("expected 1MB memory, got %d", status.VMMemory)
	}
}

func TestInstallAddon_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/marketplace/install" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}

		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if body["slug"] != "my-addon" {
			t.Errorf("expected slug my-addon, got %s", body["slug"])
		}

		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{
			"itemSlug": "my-addon", "itemKind": "addon", "enabled": true,
		})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	addon, err := client.InstallAddon(context.Background(), "my-addon")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if addon.Slug != "my-addon" {
		t.Errorf("expected slug my-addon, got %s", addon.Slug)
	}
}

func TestUninstallAddon_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/marketplace/my-addon/uninstall" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Method != http.MethodDelete {
			t.Errorf("expected DELETE, got %s", r.Method)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := NewClient(server.URL)
	err := client.UninstallAddon(context.Background(), "my-addon")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestEnableAddon_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/marketplace/my-addon/enable" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := NewClient(server.URL)
	_, err := client.EnableAddon(context.Background(), "my-addon")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDisableAddon_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/marketplace/my-addon/disable" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := NewClient(server.URL)
	err := client.DisableAddon(context.Background(), "my-addon")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGetAddonLogs_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/addons/jira-sync/logs" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Get("limit") != "50" {
			t.Errorf("expected limit=50, got %s", r.URL.Query().Get("limit"))
		}
		json.NewEncoder(w).Encode(map[string]any{
			"entries": []map[string]any{
				{"timestamp": "2026-03-15T10:00:00Z", "level": "info", "message": "Sync started"},
				{"timestamp": "2026-03-15T10:00:01Z", "level": "error", "message": "Connection refused"},
			},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	entries, err := client.GetAddonLogs(context.Background(), "jira-sync", 50)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 log entries, got %d", len(entries))
	}
	if entries[0].Level != "info" {
		t.Errorf("expected level info, got %s", entries[0].Level)
	}
	if entries[1].Message != "Connection refused" {
		t.Errorf("unexpected message: %s", entries[1].Message)
	}
}

func TestGetAddonLogs_DefaultLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("limit") != "100" {
			t.Errorf("expected default limit=100, got %s", r.URL.Query().Get("limit"))
		}
		json.NewEncoder(w).Encode(map[string]any{"entries": []any{}})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	_, err := client.GetAddonLogs(context.Background(), "test", 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// Shoehorn before 0.8.0 ignores ?limit= and answers every line it keeps. The limit still holds:
// the client keeps the newest ones itself. The lines come oldest first.
func TestGetAddonLogs_KeepsTheNewestWhenTheServerIgnoresTheLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"entries": []map[string]any{
				{"level": "info", "message": "line 1"},
				{"level": "info", "message": "line 2"},
				{"level": "info", "message": "line 3"},
				{"level": "info", "message": "line 4"},
			},
		})
	}))
	defer server.Close()
	client := NewClient(server.URL)

	for _, tc := range []struct {
		limit int
		want  []string
	}{
		{1, []string{"line 4"}},
		{2, []string{"line 3", "line 4"}},
		{4, []string{"line 1", "line 2", "line 3", "line 4"}},
		{50, []string{"line 1", "line 2", "line 3", "line 4"}},
		{0, []string{"line 1", "line 2", "line 3", "line 4"}},
	} {
		entries, err := client.GetAddonLogs(context.Background(), "old-server", tc.limit)
		if err != nil {
			t.Fatalf("limit %d: unexpected error: %v", tc.limit, err)
		}
		got := make([]string, 0, len(entries))
		for _, e := range entries {
			got = append(got, e.Message)
		}
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("limit %d: got %v, want %v", tc.limit, got, tc.want)
		}
	}
}

func TestListMarketplaceItems_WithKindFilter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("kind") != "addon" {
			t.Errorf("expected kind=addon, got %s", r.URL.Query().Get("kind"))
		}
		json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{"slug": "jira-sync", "kind": "addon", "name": "Jira Sync", "version": "1.0.0"},
			},
			"pagination": map[string]any{"total": 1, "limit": 50, "offset": 0},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	items, err := client.ListMarketplaceItems(context.Background(), "addon")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	if items[0].Slug != "jira-sync" {
		t.Errorf("expected slug jira-sync, got %s", items[0].Slug)
	}
}

func TestPublishAddonManifest_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/marketplace/import-manifest" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{
			"slug": "my-addon", "name": "My Addon", "created": true,
		})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	result, err := client.PublishAddonManifest(context.Background(), map[string]any{
		"schemaVersion": 1, "kind": "addon",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Slug != "my-addon" {
		t.Errorf("expected slug my-addon, got %s", result.Slug)
	}
	if !result.Created {
		t.Error("expected created=true")
	}
}

func TestInstallAddon_APIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"code":    "NOT_FOUND",
				"message": "Marketplace item not found",
			},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	_, err := client.InstallAddon(context.Background(), "nonexistent")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// -o yaml prints a field under the name -o json gives it. yaml.v3 lower-cases a field without a
// tag, so `addon status -o yaml` said lastsyncerrorcode where JSON said lastSyncErrorCode
// (API-14). Every field of every type an addon command prints has both names, and they agree.
func TestAddonTypes_YAMLNamesAreTheJSONNames(t *testing.T) {
	for _, v := range []any{
		Addon{}, AddonLoad{}, AddonRun{}, AddonSync{}, AddonStatus{}, AddonLimits{}, AddonLogEntry{},
		MarketplaceItem{}, ReloadResult{}, AddonPublishResult{}, AddonValidateResult{},
	} {
		typ := reflect.TypeOf(v)
		for i := range typ.NumField() {
			field := typ.Field(i)
			if field.Anonymous {
				if got := field.Tag.Get("yaml"); got != ",inline" {
					t.Errorf("%s.%s: yaml %q, want an embedded type inlined as JSON does", typ.Name(), field.Name, got)
				}
				continue
			}
			if j, y := field.Tag.Get("json"), field.Tag.Get("yaml"); j == "" || j != y {
				t.Errorf("%s.%s: json %q, yaml %q", typ.Name(), field.Name, j, y)
			}
		}
	}
}

// What a script reads for "nothing": an empty list.
func TestAddonLists_AreNeverNil(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	client := NewClient(server.URL)

	if got, err := client.ListInstalledAddons(context.Background()); err != nil || got == nil || len(got) != 0 {
		t.Errorf("ListInstalledAddons = %v, %v", got, err)
	}
	if got, err := client.GetAddonLogs(context.Background(), "probe", 0); err != nil || got == nil || len(got) != 0 {
		t.Errorf("GetAddonLogs = %v, %v", got, err)
	}
	if got, err := client.ListMarketplaceItems(context.Background(), "addon"); err != nil || got == nil || len(got) != 0 {
		t.Errorf("ListMarketplaceItems = %v, %v", got, err)
	}
}

// A server that keeps saying there is more gets a bounded number of questions.
func TestListMarketplaceItems_StopsAtItsPageBudget(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"slug":"again"}],"pagination":{"total":1000000}}`))
	}))
	defer server.Close()

	got, err := NewClient(server.URL).ListMarketplaceItems(context.Background(), "")
	if err != nil || calls != marketplaceMaxPages || len(got) != marketplaceMaxPages {
		t.Errorf("%d calls and %d items, %v: want %d of each", calls, len(got), err, marketplaceMaxPages)
	}
}
