package commands

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// apply saves every manifest and says which teams it left alone, in its lines and in its JSON.
func TestApply_SaysWhichTeamsWereLeftAlone(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet { // the ledger is there, the treasury is new
			if strings.HasSuffix(r.URL.Path, "/treasury") {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"error":{"code":"ENTITY_NOT_FOUND","message":"no"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"entity":{"service":{"id":"ledger","name":"Ledger"}}}`)
			return
		}
		team := `{"status":"created"}`
		if r.Method == http.MethodPut {
			team = `{"status":"skipped","reason":"managed_elsewhere"}`
		}
		_, _ = io.WriteString(w, `{"success":true,"entity":{"serviceId":"x"},"team":`+team+`}`)
	}))
	t.Cleanup(server.Close)
	useTestProfile(t, server.URL)
	dir := t.TempDir()
	for _, id := range []string{"ledger", "treasury"} {
		manifest := "schemaVersion: 1\nservice:\n  id: " + id + "\n  name: " + id + "\n  type: team\n"
		if err := os.WriteFile(filepath.Join(dir, id+".yaml"), []byte(manifest), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oldFile, oldFormat, oldErr := applyFile, outputFormat, os.Stderr
	applyFile, outputFormat = dir, "json"
	stderr, err := os.Create(filepath.Join(t.TempDir(), "err"))
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = stderr
	t.Cleanup(func() { applyFile, outputFormat, os.Stderr = oldFile, oldFormat, oldErr })
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())

	stdout := captureStdout(t, func() {
		if err := runApply(cmd, nil); err != nil {
			t.Errorf("a team that is managed elsewhere is no failure: %v", err)
		}
	})
	os.Stderr = oldErr
	_ = stderr.Close()

	printed, _ := os.ReadFile(stderr.Name())
	if got := strings.Count(string(printed), "the team wasn't changed: it is managed in the UI, in Terraform or by your identity provider"); got != 1 {
		t.Errorf("printed the reason %d times, want once:\n%s", got, printed)
	}
	for _, want := range []string{`"managed_elsewhere"`, `"created"`} {
		if !strings.Contains(stdout, want) {
			t.Errorf("JSON has no %s: %s", want, stdout)
		}
	}
}
