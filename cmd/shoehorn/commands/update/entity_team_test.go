package update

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

// A team manifest whose team wasn't written still saves its entity, so the command succeeds and
// says on stderr what didn't happen. JSON readers find it in the answer.
func TestUpdateEntity_SaysWhatBecameOfTheTeam(t *testing.T) {
	for name, tc := range map[string]struct{ team, stdout, stderr string }{
		"written":         {`,"team":{"status":"updated"}`, "updated", ""},
		"skipped":         {`,"team":{"status":"skipped","reason":"name_taken"}`, "", "The team wasn't changed: another team has this name"},
		"an older server": {"", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"success":true,"entity":{"serviceId":"ledger","name":"Ledger","type":"team"}`+tc.team+`}`)
			}))
			t.Cleanup(server.Close)
			t.Setenv("SHOEHORN_SERVER", server.URL)
			t.Setenv("SHOEHORN_TOKEN", "shp_test")
			updateEntityFile = filepath.Join(t.TempDir(), "team.yaml")
			t.Cleanup(func() { updateEntityFile = "" })
			if err := os.WriteFile(updateEntityFile, []byte("schemaVersion: 1\nservice:\n  id: ledger\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := &cobra.Command{}
			cmd.SetContext(context.Background())

			stdout, stderr, err := captured(t, func() error { return runUpdateEntity(cmd, []string{"ledger"}) })
			if err != nil {
				t.Fatal(err)
			}
			if hasTeam := strings.Contains(stdout, "Team"); hasTeam != (tc.stdout != "") || !strings.Contains(stdout, tc.stdout) {
				t.Errorf("stdout = %q, want the team as %q", stdout, tc.stdout)
			}
			if got := strings.TrimSpace(stderr); !strings.HasSuffix(got, tc.stderr) || (tc.stderr == "" && strings.Contains(got, "team")) {
				t.Errorf("stderr = %q, want %q", got, tc.stderr)
			}
		})
	}
}

// captured runs fn and returns what it printed.
func captured(t *testing.T, fn func() error) (stdout, stderr string, err error) {
	t.Helper()
	dir := t.TempDir()
	open := func(name string) *os.File {
		f, openErr := os.Create(filepath.Join(dir, name))
		if openErr != nil {
			t.Fatal(openErr)
		}
		return f
	}
	outFile, errFile := open("out"), open("err")
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outFile, errFile
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	err = fn()
	_ = outFile.Close()
	_ = errFile.Close()
	out, _ := os.ReadFile(outFile.Name())
	errOut, _ := os.ReadFile(errFile.Name())
	return string(out), string(errOut), err
}
