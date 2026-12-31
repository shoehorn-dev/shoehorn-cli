package commands

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// resetUninstallState gives a test the prompt input it wants (nil: no terminal) and a clear
// --yes, and puts both back afterwards.
func resetUninstallState(t *testing.T, prompt io.Reader) {
	t.Helper()
	prevPrompt, prevYes := uninstallPromptInput, yesFlag
	uninstallPromptInput = func() io.Reader { return prompt }
	yesFlag = false
	t.Cleanup(func() {
		uninstallPromptInput = prevPrompt
		yesFlag = prevYes
	})
}

func uninstallServer(t *testing.T, calls *int) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/api/v1/marketplace/jira-sync/uninstall" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		*calls++
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	useTestProfile(t, server.URL)
	return server
}

// Uninstalling deletes the addon's secrets and the entities and documents it wrote (platform W2.3),
// so the CLI asks first, like its other deletes, and --yes skips the question.
func TestAddonUninstall_AsksFirst(t *testing.T) {
	cases := []struct {
		name      string
		prompt    io.Reader
		args      []string
		wantCalls int
		wantErr   string
	}{
		{"yes on a terminal", strings.NewReader("y\n"), nil, 1, ""},
		{"no on a terminal", strings.NewReader("n\n"), nil, 0, ""},
		{"--yes skips the question", nil, []string{"--yes"}, 1, ""},
		{"no terminal and no --yes", nil, nil, 0, "--yes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetUninstallState(t, tc.prompt)
			var calls int
			uninstallServer(t, &calls)

			_, err := runRoot(t, append([]string{"addon", "uninstall", "jira-sync"}, tc.args...)...)

			if tc.wantErr == "" && err != nil {
				t.Fatalf("addon uninstall: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("addon uninstall error = %v, want one mentioning %q", err, tc.wantErr)
			}
			if calls != tc.wantCalls {
				t.Errorf("uninstall requests = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}
