package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// EnvConfigPath names the environment variable that sets the config file path.
const EnvConfigPath = "SHOEHORN_CONFIG"

// pathOverride is the --config flag; profileOverride is the --profile flag.
var (
	pathOverride    string
	profileOverride string
)

// SetPath makes every later Load and Save use this file. Empty clears it.
func SetPath(path string) { pathOverride = path }

// SetProfileOverride selects a profile for this process without changing the
// file's current_profile. Empty clears it.
func SetProfileOverride(name string) { profileOverride = name }

// ProfileOverride returns the --profile value, empty when the flag is unset.
func ProfileOverride() string { return profileOverride }

// Config represents the CLI configuration
type Config struct {
	Version        string              `yaml:"version"`
	CurrentProfile string              `yaml:"current_profile"`
	Profiles       map[string]*Profile `yaml:"profiles"`

	// storedCurrentProfile is current_profile as the file has it, kept so a
	// --profile selection is not written back as the new default.
	storedCurrentProfile string
	// profileSelected is set when --profile picked the profile for this command.
	profileSelected bool
}

// Profile represents an authentication profile
type Profile struct {
	Name   string `yaml:"name"`
	Server string `yaml:"server"`
	Auth   *Auth  `yaml:"auth,omitempty"`
}

// Auth contains authentication credentials
type Auth struct {
	ProviderType string    `yaml:"provider_type"`
	Issuer       string    `yaml:"issuer"`
	ClientID     string    `yaml:"client_id"`
	AccessToken  string    `yaml:"access_token,omitempty"`
	RefreshToken string    `yaml:"refresh_token,omitempty"`
	TokenType    string    `yaml:"token_type,omitempty"`
	ExpiresAt    time.Time `yaml:"expires_at,omitempty"`
	User         *User     `yaml:"user,omitempty"`
}

// User contains user information from token
type User struct {
	Email    string `yaml:"email"`
	Name     string `yaml:"name,omitempty"`
	TenantID string `yaml:"tenant_id,omitempty"`
}

// PathSource says where the config path comes from: flag, env or default.
func PathSource() string {
	if pathOverride != "" {
		return "flag"
	}
	if os.Getenv(EnvConfigPath) != "" {
		return "env"
	}
	return "default"
}

// GetConfigPath returns the path to the config file
func GetConfigPath() (string, error) {
	if pathOverride != "" {
		return pathOverride, nil
	}
	if env := os.Getenv(EnvConfigPath); env != "" {
		return env, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("get home dir: %w", err)
	}
	return filepath.Join(home, ".shoehorn", "config.yaml"), nil
}

// EnsureConfigDir creates the config directory if it doesn't exist
func EnsureConfigDir() error {
	configPath, err := GetConfigPath()
	if err != nil {
		return err
	}
	return os.MkdirAll(filepath.Dir(configPath), 0700)
}

// Load reads the config file
func Load() (*Config, error) {
	configPath, err := GetConfigPath()
	if err != nil {
		return nil, err
	}

	// If config doesn't exist, return default config
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		cfg := &Config{
			Version:        "1.0",
			CurrentProfile: "default",
			Profiles: map[string]*Profile{
				"default": {
					Name:   "Default",
					Server: "http://localhost:8080",
				},
			},
		}
		cfg.selectProfile()
		return cfg, nil
	}

	if info, err := os.Stat(configPath); err == nil && info.IsDir() {
		return nil, fmt.Errorf("%s is a directory: --config and %s take the path to a file", configPath, EnvConfigPath)
	}

	// Check file permissions - warn if world/group-readable (contains tokens)
	warnLoosePermissions(configPath)

	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", configPath, err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", configPath, err)
	}

	if cfg.Profiles == nil {
		cfg.Profiles = make(map[string]*Profile)
	}

	cfg.selectProfile()
	return &cfg, nil
}

// selectProfile applies the --profile override in memory and remembers what
// the file said.
func (c *Config) selectProfile() {
	c.storedCurrentProfile = c.CurrentProfile
	if profileOverride != "" {
		c.CurrentProfile = profileOverride
		c.profileSelected = true
	}
}

// Save writes the config file atomically (write-to-temp-then-rename)
// to prevent corruption if the process is interrupted mid-write.
func (c *Config) Save() error {
	if err := EnsureConfigDir(); err != nil {
		return fmt.Errorf("ensure config dir: %w", err)
	}

	configPath, err := GetConfigPath()
	if err != nil {
		return fmt.Errorf("get config path: %w", err)
	}

	onDisk := *c
	if c.profileSelected {
		onDisk.CurrentProfile = c.storedCurrentProfile
	}
	data, err := yaml.Marshal(&onDisk)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}

	// Temp file in the same directory, then rename for atomicity. The name is
	// random and the create exclusive: --config can point at a shared directory.
	tmp, err := os.CreateTemp(filepath.Dir(configPath), ".shoehorn-config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpPath := tmp.Name()
	if err := writeTempConfig(tmp, data); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, configPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("rename config: %w", err)
	}
	return nil
}

func writeTempConfig(tmp *os.File, data []byte) error {
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return fmt.Errorf("restrict temp config: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config: %w", err)
	}
	return nil
}

// GetCurrentProfile returns the current active profile
func (c *Config) GetCurrentProfile() (*Profile, error) {
	profile, ok := c.Profiles[c.CurrentProfile]
	if !ok {
		names := make([]string, 0, len(c.Profiles))
		for name := range c.Profiles {
			names = append(names, name)
		}
		sort.Strings(names)
		return nil, fmt.Errorf("profile %q isn't in %s. Profiles: %s", c.CurrentProfile, configPathForMessage(), strings.Join(names, ", "))
	}
	return profile, nil
}

// configPathForMessage is the config path for an error message.
func configPathForMessage() string {
	path, err := GetConfigPath()
	if err != nil {
		return "the config file"
	}
	return path
}

// Path returns the config file path for messages.
func Path() string {
	return configPathForMessage()
}

// SetProfile updates or creates a profile
func (c *Config) SetProfile(name string, profile *Profile) {
	if c.Profiles == nil {
		c.Profiles = make(map[string]*Profile)
	}
	c.Profiles[name] = profile
}

// IsAuthenticated checks if the current profile has valid auth
func (c *Config) IsAuthenticated() bool {
	profile, err := c.GetCurrentProfile()
	if err != nil {
		return false
	}
	return profile.Auth != nil && profile.Auth.AccessToken != ""
}

// IsPATAuth returns true if the current profile uses a Personal Access Token
func (c *Config) IsPATAuth() bool {
	profile, err := c.GetCurrentProfile()
	if err != nil {
		return false
	}
	return profile != nil && profile.Auth != nil && profile.Auth.ProviderType == "pat"
}

// IsTokenExpired checks if the access token is expired.
// PAT tokens never expire like JWTs, so always return false for PAT auth.
func (c *Config) IsTokenExpired() bool {
	if c.IsPATAuth() {
		return false
	}
	profile, err := c.GetCurrentProfile()
	if err != nil {
		return true
	}
	if profile.Auth == nil {
		return true
	}
	// Zero time means no expiry set (treat as non-expired)
	if profile.Auth.ExpiresAt.IsZero() {
		return false
	}
	return time.Now().After(profile.Auth.ExpiresAt)
}
