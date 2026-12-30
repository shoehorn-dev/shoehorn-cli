package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCredentialsFromEnv(t *testing.T) {
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("shp_from_file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, server, token, tokenFile, profile, path string
		want                                          EnvCredentials
		wantOK, wantErr                               bool
	}{
		{name: "nothing set"},
		{name: "both", server: "https://idp.example.com", token: "shp_a", wantOK: true,
			want: EnvCredentials{Server: "https://idp.example.com", Token: "shp_a", TokenVariable: EnvToken}},
		{name: "a bare host name", server: "idp.example.com/", token: "shp_a", wantOK: true,
			want: EnvCredentials{Server: "https://idp.example.com", Token: "shp_a", TokenVariable: EnvToken}},
		{name: "the file goes first", server: "https://idp.example.com", token: "shp_a", tokenFile: file, wantOK: true,
			want: EnvCredentials{Server: "https://idp.example.com", Token: "shp_from_file", TokenVariable: EnvTokenFile}},
		{name: "a token alone isn't sent to the profile's server", token: "shp_a"},
		{name: "a server alone doesn't fall back to the profile's", server: "https://idp.example.com", wantErr: true},
		{name: "a server alone, with --profile", server: "https://idp.example.com", profile: "staging"},
		{name: "--profile goes first", server: "https://idp.example.com", token: "shp_a", profile: "staging"},
		{name: "--config goes first", server: "https://idp.example.com", token: "shp_a", path: "other.yaml"},
		{name: "plain HTTP to another machine", server: "http://idp.example.com", token: "shp_a", wantErr: true},
		{name: "a file that isn't there", server: "https://idp.example.com", tokenFile: file + ".missing", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(EnvServer, tc.server)
			t.Setenv(EnvToken, tc.token)
			t.Setenv(EnvTokenFile, tc.tokenFile)
			SetProfileOverride(tc.profile)
			SetPath(tc.path)
			t.Cleanup(func() { SetProfileOverride(""); SetPath("") })

			got, ok, err := CredentialsFromEnv()
			if got != tc.want || ok != tc.wantOK || (err != nil) != tc.wantErr {
				t.Errorf("CredentialsFromEnv() = %+v, %v, %v", got, ok, err)
			}
		})
	}
}

// TestHasScheme tests scheme detection.
func TestHasScheme_TableDriven(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"http://localhost", true},
		{"https://api.example.com", true},
		{"api.example.com", false},
		{"ftp://other", false},
		{"", false},
		{"http://", true},
		{"h", false},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := hasScheme(tt.input)
			if got != tt.want {
				t.Errorf("hasScheme(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}
