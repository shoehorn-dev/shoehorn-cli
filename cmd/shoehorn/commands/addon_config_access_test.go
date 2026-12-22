package commands

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// resetAddonConfigFlags clears what earlier runs left in the shared flag variables.
func resetAddonConfigFlags(t *testing.T) {
	t.Helper()
	addonConfigSet, addonConfigFile = nil, ""
	t.Cleanup(func() { addonConfigSet, addonConfigFile = nil, "" })
}

// hiddenConfigServer answers like Shoehorn 0.8.0 does to a token without marketplace write: the
// installation without its config. It fails the test on any write.
func hiddenConfigServer(t *testing.T) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/marketplace/installed/jira-sync" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"itemSlug": "jira-sync", "enabled": true})
	}))
	t.Cleanup(server.Close)
	useTestProfile(t, server.URL)
}

// From 0.8.0 config goes only to people who manage addons. The CLI says what is needed instead of
// printing an empty config.
func TestAddonConfig_ShowSaysWhenConfigIsHidden(t *testing.T) {
	resetAddonConfigFlags(t)
	hiddenConfigServer(t)

	_, err := runRoot(t, "addon", "config", "jira-sync", "-I")

	if err == nil || !strings.Contains(err.Error(), "marketplace:write") {
		t.Fatalf("addon config error = %v, want one naming marketplace:write", err)
	}
}

// --set merges into the current config; with it hidden, a merge would push only the new keys and
// wipe the rest, so the CLI stops before writing.
func TestAddonConfig_SetStopsWhenConfigIsHidden(t *testing.T) {
	resetAddonConfigFlags(t)
	hiddenConfigServer(t)

	_, err := runRoot(t, "addon", "config", "jira-sync", "--set", "jira_project=PROJ")

	if err == nil || !strings.Contains(err.Error(), "marketplace:write") {
		t.Fatalf("addon config --set error = %v, want one naming marketplace:write", err)
	}
}

// A secret field refused from config points at the command that sets it.
func TestAddonConfig_SecretFieldPointsAtSecretSet(t *testing.T) {
	resetAddonConfigFlags(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"itemSlug": "jira-sync", "config": json.RawMessage(`{}`)})
		case r.Method == http.MethodPut:
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"error":{"code":"SECRET_IN_CONFIG","message":"Secret fields can't go in config: jira_api_token. Set them as secrets instead.","details":{"keys":["jira_api_token"]}}}`))
		}
	}))
	t.Cleanup(server.Close)
	useTestProfile(t, server.URL)

	_, err := runRoot(t, "addon", "config", "jira-sync", "--set", "jira_api_token=t0ken")

	if err == nil || !strings.Contains(err.Error(), "shoehorn addon secret set jira-sync") {
		t.Fatalf("addon config --set error = %v, want it to point at addon secret set", err)
	}
	if strings.Contains(err.Error(), "t0ken") {
		t.Errorf("the error repeats the secret value: %v", err)
	}
}
