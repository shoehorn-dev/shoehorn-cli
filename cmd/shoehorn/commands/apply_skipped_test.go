package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
)

const (
	aManifest    = "service:\n  id: %ID\n  name: x\n  type: service\n"
	aTypo        = "Service:\n  id: typo\n"
	onlyComments = "# nothing here yet\n"
)

// writeManifests writes files into a new directory. %ID in a file is its name without the ending.
func writeManifests(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		content = strings.ReplaceAll(content, "%ID", strings.TrimSuffix(name, ".yaml"))
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A YAML file that isn't a manifest doesn't stop the others, and isn't left out without a word.
func TestApply_NamesWhatItSkips(t *testing.T) {
	dir := writeManifests(t, map[string]string{"new.yaml": aManifest, "typo.yaml": aManifest + "---\n" + aTypo, "empty.yaml": onlyComments})
	stdout, stderr, err := runApplyIn(t, "", dir)
	if err != nil {
		t.Errorf("err = %v, want the manifests applied", err)
	}
	if want := "skipped " + filepath.Join(dir, "typo.yaml") + ", document 2: it has no service, so it isn't a manifest\n"; !strings.Contains(stderr, want) {
		t.Errorf("no line %q in:\n%s", want, stderr)
	}
	if strings.Count(stderr, "skipped ") != 1 || strings.Contains(stdout, "skipped ") {
		t.Errorf("want the one line, on stderr:\n%s\n%s", stderr, stdout)
	}
	if !strings.Contains(stderr, "[2/2] created typo") {
		t.Errorf("the manifest next to it wasn't applied:\n%s", stderr)
	}
}

// When nothing that is there is a manifest, something is wrong with the files. Nothing at all is fine.
func TestApplyAndDiff_NothingToApply(t *testing.T) {
	for name, run := range map[string]func(*testing.T, string, string) (string, string, error){"apply": runApplyIn, "diff": runDiffIn} {
		for _, format := range []string{"", "json", "yaml"} {
			t.Run(name+" "+format, func(t *testing.T) {
				typo := writeManifests(t, map[string]string{"typo.yaml": aTypo})
				stdout, _, err := run(t, format, typo)
				if err == nil || !strings.Contains(err.Error(), "no manifest in "+typo) {
					t.Errorf("err = %v, want one that says there is no manifest", err)
				}
				empty, _, emptyErr := run(t, format, writeManifests(t, map[string]string{"empty.yaml": onlyComments}))
				if emptyErr != nil {
					t.Errorf("err = %v for a file without a document", emptyErr)
				}
				if format == "" {
					if !strings.Contains(empty, "No resources found") {
						t.Errorf("printed %q", empty)
					}
					return
				}
				for _, printed := range []string{stdout, empty} {
					if strings.TrimSpace(printed) != "[]" {
						t.Errorf("printed %q, want an empty list", printed)
					}
				}
			})
		}
	}
}

// A login that runs out half way leaves what was applied before it, and a script has to know what.
func TestApply_ALoginThatRanOutHalfWay(t *testing.T) {
	stdout, _, err := runApplyOn(t, "json", "a-new", "expired", "later")
	if !api.IsNotAuthenticated(err) || !strings.Contains(err.Error(), "1 resource(s) weren't tried") {
		t.Errorf("err = %v, want one that says the login is refused and what is left", err)
	}
	if _, _, last := runApplyOn(t, "json", "a-new", "expired"); last == nil || strings.Contains(last.Error(), "weren't tried") {
		t.Errorf("err = %v, and nothing was left", last)
	}
	var rows []applyResult
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil {
		t.Fatalf("%v in:\n%s", err, stdout)
	}
	if len(rows) != 2 || rows[0].Action != applyCreated || rows[1].Action != applyFailed || rows[1].Err == nil {
		t.Errorf("rows = %+v, want the one that was created and the one that failed", rows)
	}
}
