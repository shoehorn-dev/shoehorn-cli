package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/config"
)

// The title named the profile's server while the requests went to the environment's.
func TestWhoamiTitle_NamesTheServerThatAnswered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	file := "version: \"1.0\"\ncurrent_profile: prod\nprofiles:\n  prod:\n    name: prod\n    server: https://prod.example.com\n"
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHOEHORN_CONFIG", path)
	t.Setenv("SHOEHORN_TOKEN_FILE", "")
	t.Cleanup(func() { config.SetPath("") })

	t.Setenv("SHOEHORN_SERVER", "")
	t.Setenv("SHOEHORN_TOKEN", "")
	if got, want := whoamiTitle(), "Signed in to https://prod.example.com (session)"; got != want {
		t.Errorf("from the profile: %q, want %q", got, want)
	}

	t.Setenv("SHOEHORN_SERVER", "https://staging.example.com")
	t.Setenv("SHOEHORN_TOKEN", "shp_a")
	if got, want := whoamiTitle(), "Signed in to https://staging.example.com (SHOEHORN_TOKEN)"; got != want {
		t.Errorf("from the environment: %q, want %q", got, want)
	}

	config.SetPath(path) // --config
	if got, want := whoamiTitle(), "Signed in to https://prod.example.com (session)"; got != want {
		t.Errorf("with --config: %q, want %q", got, want)
	}
}
