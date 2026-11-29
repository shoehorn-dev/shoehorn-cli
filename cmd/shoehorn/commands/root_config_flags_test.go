package commands

import (
	"path/filepath"
	"testing"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/config"
)

// The global flags were bound and never read: --config and --profile changed nothing.
func TestRootFlags_ConfigAndProfileReachTheConfigPackage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(config.EnvConfigPath, "")
	t.Cleanup(func() {
		config.SetPath("")
		config.SetProfileOverride("")
		// pflag keeps a flag's value and its Changed bit between Execute calls.
		for _, name := range []string{"config", "profile"} {
			f := rootCmd.PersistentFlags().Lookup(name)
			if err := f.Value.Set(""); err != nil {
				t.Errorf("reset --%s: %v", name, err)
			}
			f.Changed = false
		}
		rootCmd.SetArgs(nil)
	})

	custom := filepath.Join(t.TempDir(), "custom.yaml")
	seed := &config.Config{Version: "1.0", CurrentProfile: "default", Profiles: map[string]*config.Profile{
		"default": {Name: "Default", Server: "http://localhost:8080"},
		"qa":      {Name: "qa", Server: "https://qa.example.com"},
	}}
	config.SetPath(custom)
	if err := seed.Save(); err != nil {
		t.Fatalf("seed Save() error: %v", err)
	}
	config.SetPath("")

	rootCmd.SetArgs([]string{"--config", custom, "--profile", "qa", "version"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("Execute() error: %v", err)
	}

	got, err := config.GetConfigPath()
	if err != nil {
		t.Fatalf("GetConfigPath() error: %v", err)
	}
	if got != custom {
		t.Errorf("config path = %q, want %q", got, custom)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	p, err := cfg.GetCurrentProfile()
	if err != nil {
		t.Fatalf("GetCurrentProfile() error: %v", err)
	}
	if p.Server != "https://qa.example.com" {
		t.Errorf("selected server %q, want the qa profile's", p.Server)
	}

	// A later command without --profile must not keep the earlier selection.
	rootCmd.PersistentFlags().Lookup("profile").Changed = false
	rootCmd.SetArgs([]string{"--config", custom, "version"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("second Execute() error: %v", err)
	}
	if got := config.ProfileOverride(); got != "" {
		t.Errorf("profile override = %q after a command without --profile, want none", got)
	}
}
