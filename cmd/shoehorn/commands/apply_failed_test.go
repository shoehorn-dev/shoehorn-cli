package commands

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// runApplyOn applies one manifest per id, in the order of their names.
func runApplyOn(t *testing.T, format string, ids ...string) (stdout, stderr string, err error) {
	t.Helper()
	files := map[string]string{}
	for _, id := range ids {
		files[id+".yaml"] = aManifest
	}
	return runApplyIn(t, format, writeManifests(t, files))
}

func runApplyIn(t *testing.T, format, dir string) (stdout, stderr string, err error) {
	t.Helper()
	return runOnManifests(t, runApply, &applyFile, format, dir)
}

func runDiffIn(t *testing.T, format, dir string) (stdout, stderr string, err error) {
	t.Helper()
	return runOnManifests(t, runDiff, &diffFile, format, dir)
}

// runOnManifests runs apply or diff on a directory, against an API whose answer depends on what the
// entity's id starts with.
func runOnManifests(t *testing.T, run func(*cobra.Command, []string) error, file *string, format, dir string) (stdout, stderr string, err error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		answer := func(status int, body string) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
		if r.Method == http.MethodGet {
			switch id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]; {
			case strings.HasPrefix(id, "old"):
				answer(http.StatusOK, `{"entity":{"service":{"id":"`+id+`","name":"x"}}}`)
			case strings.HasPrefix(id, "expired"):
				answer(http.StatusUnauthorized, `{"error":{"code":"UNAUTHORIZED","message":"Token expired"}}`)
			case strings.HasPrefix(id, "locked"):
				answer(http.StatusForbidden, `{"error":{"code":"FORBIDDEN","message":"Not yours"}}`)
			default:
				answer(http.StatusNotFound, `{"error":{"code":"ENTITY_NOT_FOUND","message":"no"}}`)
			}
			return
		}
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(string(body), "refused"):
			answer(http.StatusBadRequest, `{"errors":[{"field":"owner","message":"At least one owner is required"}],"success":false,"valid":false}`)
		case strings.Contains(string(body), "broken"):
			answer(http.StatusInternalServerError, `{"error":{"code":"ENTITY_CREATION_ERROR","message":"Failed to create entity from manifest"}}`)
		default:
			answer(http.StatusOK, `{"success":true,"entity":{"serviceId":"x"}}`)
		}
	}))
	t.Cleanup(server.Close)
	useTestProfile(t, server.URL)

	oldFile, oldFormat, oldErr := *file, outputFormat, os.Stderr
	t.Cleanup(func() { *file, outputFormat, os.Stderr = oldFile, oldFormat, oldErr })
	*file, outputFormat = dir, format
	lines, createErr := os.Create(filepath.Join(t.TempDir(), "err"))
	if createErr != nil {
		t.Fatal(createErr)
	}
	os.Stderr = lines
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())

	stdout = captureStdout(t, func() { err = run(cmd, nil) })
	os.Stderr = oldErr
	_ = lines.Close()
	printed, readErr := os.ReadFile(lines.Name())
	if readErr != nil {
		t.Fatal(readErr)
	}
	return stdout, string(printed), err
}

// A manifest that is refused has failed, whatever was tried: its line says so and why.
func TestApply_AFailedLineSaysFailed(t *testing.T) {
	_, stderr, err := runApplyOn(t, "", "old-refused", "refused")
	if err == nil {
		t.Error("apply says it went well")
	}
	for _, want := range []string{
		"[1/2] failed old-refused: owner: At least one owner is required\n",
		"[2/2] failed refused: owner: At least one owner is required\n",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("no line %q in:\n%s", want, stderr)
		}
	}
	for _, no := range []string{"created", "updated", "{"} {
		if strings.Contains(stderr, no) {
			t.Errorf("the lines have %q:\n%s", no, stderr)
		}
	}
}

// What isn't about the manifest keeps its status and code: that is what a person looks up.
func TestApply_AnotherFailureKeepsItsCode(t *testing.T) {
	_, stderr, _ := runApplyOn(t, "", "broken", "locked")
	for _, want := range []string{"failed broken: ", "500/ENTITY_CREATION_ERROR", "failed locked: ", "403/FORBIDDEN"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("no %q in:\n%s", want, stderr)
		}
	}
}

func TestApply_TheSummarySaysHowItWent(t *testing.T) {
	for name, tc := range map[string]struct {
		ids       []string
		title, no string
		fails     bool
	}{
		"all went through": {[]string{"new", "old"}, "✓ Apply Complete", "Failed", false},
		"some failed":      {[]string{"new", "refused"}, "✗ Applied with errors", "✓", true},
		"all failed":       {[]string{"locked", "refused"}, "✗ Apply failed", "✓", true},
	} {
		t.Run(name, func(t *testing.T) {
			stdout, _, err := runApplyOn(t, "", tc.ids...)
			if !strings.Contains(stdout, tc.title) || strings.Contains(stdout, tc.no) {
				t.Errorf("the summary should say %q and not %q:\n%s", tc.title, tc.no, stdout)
			}
			if (err != nil) != tc.fails {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// A script that reads JSON or YAML gets the reason and the same exit code as a person.
func TestApply_MachineOutputHasTheReasonAndFails(t *testing.T) {
	type row struct {
		ServiceID string  `json:"ServiceID" yaml:"serviceid"`
		Action    string  `json:"Action" yaml:"action"`
		Err       *string `json:"Err" yaml:"err"`
	}
	for format, decode := range map[string]func([]byte, any) error{"json": json.Unmarshal, "yaml": yaml.Unmarshal} {
		t.Run(format, func(t *testing.T) {
			stdout, _, err := runApplyOn(t, format, "locked", "new", "refused")
			if err == nil || !strings.Contains(err.Error(), "2 resource(s) failed") {
				t.Errorf("err = %v, want one that says two failed", err)
			}
			var rows []row
			if err := decode([]byte(stdout), &rows); err != nil || len(rows) != 3 {
				t.Fatalf("%d rows, err %v:\n%s", len(rows), err, stdout)
			}
			if locked := rows[0]; locked.Action != "failed" || locked.Err == nil || !strings.Contains(*locked.Err, "Not yours") {
				t.Errorf("locked = %+v", locked)
			}
			if fresh := rows[1]; fresh.Action != "created" || fresh.Err != nil {
				t.Errorf("new = %+v", fresh)
			}
			if refused := rows[2]; refused.Action != "failed" || refused.Err == nil || *refused.Err != "owner: At least one owner is required" {
				t.Errorf("refused = %+v", refused)
			}
			if _, _, err := runApplyOn(t, format, "new"); err != nil {
				t.Errorf("nothing failed, but err = %v", err)
			}
		})
	}
}

// A login that ran out fails every manifest that is left, so the first one ends the run.
func TestApply_StopsWhenTheLoginRanOut(t *testing.T) {
	_, stderr, err := runApplyOn(t, "", "expired", "new")
	if !api.IsNotAuthenticated(err) {
		t.Errorf("err = %v, want one that says the login is refused", err)
	}
	if strings.Contains(stderr, "[2/2]") {
		t.Errorf("went on after a refused login:\n%s", stderr)
	}
}
