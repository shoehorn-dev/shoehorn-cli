package commands

import (
	"bytes"
	"strings"
	"testing"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
)

// A manifest with more problems than the server lists: the count is all of them, and the list
// says how many it leaves out (API-12). The count used to be the length of the list, whose last
// entry was itself a count.
func TestPrintManifestProblems_CountsTheOnesNotListed(t *testing.T) {
	var out bytes.Buffer
	refused := &api.ManifestProblemsError{Problems: []string{"addon.a isn't a manifest field", "addon.b isn't a manifest field"}, Count: 60}

	summary := printManifestProblems(&out, refused)

	if summary != "manifest.json has 60 problems" {
		t.Errorf("summary = %q", summary)
	}
	if want := "manifest.json has 60 problems:\n  - addon.a isn't a manifest field\n  - addon.b isn't a manifest field\n  and 58 more\n"; out.String() != want {
		t.Errorf("printed\n%q\nwant\n%q", out.String(), want)
	}
	if got := refused.Error(); !strings.HasPrefix(got, "manifest.json has 60 problems: addon.a") || !strings.HasSuffix(got, "; and 58 more") {
		t.Errorf("error text = %q", got)
	}
}

func TestPrintManifestProblems_WhenAllAreListed(t *testing.T) {
	for name, refused := range map[string]*api.ManifestProblemsError{
		"the server counted":       {Problems: []string{"one", "two"}, Count: 2},
		"a server that counts not": {Problems: []string{"one", "two"}},
		"a count below the list":   {Problems: []string{"one", "two"}, Count: 1},
	} {
		var out bytes.Buffer
		if summary := printManifestProblems(&out, refused); summary != "manifest.json has 2 problems" {
			t.Errorf("%s: summary = %q", name, summary)
		}
		if strings.Contains(out.String(), "more") {
			t.Errorf("%s: printed %q", name, out.String())
		}
	}
	var out bytes.Buffer
	if summary := printManifestProblems(&out, &api.ManifestProblemsError{Problems: []string{"one"}, Count: 1}); summary != "manifest.json has 1 problem" {
		t.Errorf("summary = %q", summary)
	}
}
