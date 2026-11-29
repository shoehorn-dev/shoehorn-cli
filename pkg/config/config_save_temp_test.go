package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Save must not write through a file someone else left at a guessable name
// next to the config. With --config the config can sit in a shared directory.
func TestSave_LeavesAPreExistingTmpFileAlone(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "shoehorn.yaml")
	SetPath(path)

	planted := path + ".tmp"
	if err := os.WriteFile(planted, []byte("planted"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &Config{CurrentProfile: "default", Profiles: map[string]*Profile{"default": {}}}
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := os.ReadFile(planted)
	if err != nil {
		t.Fatalf("the planted file is gone: %v", err)
	}
	if string(got) != "planted" {
		t.Errorf("Save wrote through the planted file: %q", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config not written: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("Save left temp files behind: %v", names)
	}
}

// A config file with no current_profile key must not get the --profile value
// written in as its default.
func TestProfileOverride_FileWithoutCurrentProfileKeepsItsDefault(t *testing.T) {
	isolateHome(t)
	path := filepath.Join(t.TempDir(), "shoehorn.yaml")
	SetPath(path)
	body := "version: \"1.0\"\nprofiles:\n  default:\n    name: default\n  qa:\n    name: qa\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	SetProfileOverride("qa")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	SetProfileOverride("")
	plain, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if plain.CurrentProfile == "qa" {
		t.Error("--profile became the file's current_profile")
	}
}

func TestGetCurrentProfile_UnknownProfileNamesTheFileAndTheProfiles(t *testing.T) {
	isolateHome(t)
	path := filepath.Join(t.TempDir(), "shoehorn.yaml")
	SetPath(path)
	cfg := &Config{CurrentProfile: "prdo", Profiles: map[string]*Profile{"prod": {}, "default": {}}}

	_, err := cfg.GetCurrentProfile()
	if err == nil {
		t.Fatal("no error for an unknown profile")
	}
	for _, want := range []string{`"prdo"`, path, "default, prod"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

func TestLoad_DirectoryAsConfigPath(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	SetPath(dir)

	_, err := Load()
	// The OS says "is a directory" on its own on Linux; the hint is ours.
	if err == nil || !strings.Contains(err.Error(), "is a directory") || !strings.Contains(err.Error(), EnvConfigPath) {
		t.Errorf("Load() error = %v, want one that says the path is a directory and names %s", err, EnvConfigPath)
	}
}

func TestPathSource(t *testing.T) {
	isolateHome(t)
	if got := PathSource(); got != "default" {
		t.Errorf("PathSource() = %q, want default", got)
	}
	t.Setenv(EnvConfigPath, filepath.Join(t.TempDir(), "env.yaml"))
	if got := PathSource(); got != "env" {
		t.Errorf("PathSource() = %q, want env", got)
	}
	SetPath(filepath.Join(t.TempDir(), "flag.yaml"))
	if got := PathSource(); got != "flag" {
		t.Errorf("PathSource() = %q, want flag", got)
	}
}
