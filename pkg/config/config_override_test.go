package config

import (
	"os"
	"path/filepath"
	"testing"
)

// isolateHome points the home directory at a temp dir and clears the overrides.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(EnvConfigPath, "")
	SetPath("")
	SetProfileOverride("")
	t.Cleanup(func() {
		SetPath("")
		SetProfileOverride("")
	})
	return home
}

func TestGetConfigPath_Precedence(t *testing.T) {
	home := isolateHome(t)
	def := filepath.Join(home, ".shoehorn", "config.yaml")
	envPath := filepath.Join(t.TempDir(), "env.yaml")
	flagPath := filepath.Join(t.TempDir(), "flag.yaml")

	tests := []struct {
		name string
		env  string
		flag string
		want string
	}{
		{"default is under the home directory", "", "", def},
		{"environment variable replaces the default", envPath, "", envPath},
		{"flag replaces the default", "", flagPath, flagPath},
		{"flag wins over the environment variable", envPath, flagPath, flagPath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(EnvConfigPath, tt.env)
			SetPath(tt.flag)
			defer SetPath("")
			got, err := GetConfigPath()
			if err != nil {
				t.Fatalf("GetConfigPath() error: %v", err)
			}
			if got != tt.want {
				t.Errorf("GetConfigPath() = %q, want %q", got, tt.want)
			}
		})
	}
}

// Regression: `shoehorn --config other.yaml auth login` wrote the token into
// ~/.shoehorn/config.yaml and replaced the profile that was there.
func TestSave_WithPathOverride_LeavesHomeConfigAlone(t *testing.T) {
	home := isolateHome(t)

	original := &Config{Version: "1.0", CurrentProfile: "default", Profiles: map[string]*Profile{
		"default": {Name: "Default", Server: "http://localhost:8080", Auth: &Auth{ProviderType: "pat", AccessToken: "shp_local"}},
	}}
	if err := original.Save(); err != nil {
		t.Fatalf("seed Save() error: %v", err)
	}
	homeFile := filepath.Join(home, ".shoehorn", "config.yaml")
	before, err := os.ReadFile(homeFile)
	if err != nil {
		t.Fatalf("read seeded config: %v", err)
	}

	other := filepath.Join(t.TempDir(), "nested", "other.yaml")
	SetPath(other)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.IsAuthenticated() {
		t.Fatal("Load() with a path override read the home config's token")
	}
	cfg.SetProfile("default", &Profile{Name: "Default", Server: "https://qa.example.com", Auth: &Auth{ProviderType: "pat", AccessToken: "shp_other"}})
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save() error: %v", err)
	}

	after, err := os.ReadFile(homeFile)
	if err != nil {
		t.Fatalf("read home config after save: %v", err)
	}
	if string(after) != string(before) {
		t.Errorf("home config changed:\nbefore: %s\nafter:  %s", before, after)
	}

	reloaded, err := Load()
	if err != nil {
		t.Fatalf("reload error: %v", err)
	}
	p, err := reloaded.GetCurrentProfile()
	if err != nil {
		t.Fatalf("GetCurrentProfile() error: %v", err)
	}
	if p.Server != "https://qa.example.com" || p.Auth == nil || p.Auth.AccessToken != "shp_other" {
		t.Errorf("override file holds %+v, want the profile just saved", p)
	}
}

func TestProfileOverride_SelectsWithoutSwitchingTheDefault(t *testing.T) {
	isolateHome(t)

	seed := &Config{Version: "1.0", CurrentProfile: "default", Profiles: map[string]*Profile{
		"default": {Name: "Default", Server: "http://localhost:8080"},
		"qa":      {Name: "qa", Server: "https://qa.example.com"},
	}}
	if err := seed.Save(); err != nil {
		t.Fatalf("seed Save() error: %v", err)
	}

	SetProfileOverride("qa")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	p, err := cfg.GetCurrentProfile()
	if err != nil {
		t.Fatalf("GetCurrentProfile() error: %v", err)
	}
	if p.Server != "https://qa.example.com" {
		t.Errorf("selected server %q, want the qa profile", p.Server)
	}

	// Saving while a profile is selected for one command keeps the file's default.
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	SetProfileOverride("")
	plain, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if plain.CurrentProfile != "default" {
		t.Errorf("current_profile on disk = %q, want %q", plain.CurrentProfile, "default")
	}
}

func TestProfileOverride_UnknownProfileIsAnError(t *testing.T) {
	isolateHome(t)
	SetProfileOverride("nope")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if _, err := cfg.GetCurrentProfile(); err == nil {
		t.Error("GetCurrentProfile() with an unknown profile returned no error")
	}
}
