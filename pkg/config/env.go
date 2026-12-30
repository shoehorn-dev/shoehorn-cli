package config

import (
	"fmt"
	"net/url"
	"os"
	"strings"
)

// The environment variables that log the CLI in without a profile (CredentialsFromEnv).
const (
	EnvServer    = "SHOEHORN_SERVER"
	EnvToken     = "SHOEHORN_TOKEN"
	EnvTokenFile = "SHOEHORN_TOKEN_FILE"
)

// maxTokenFileSize is the maximum allowed token file size (64 KiB).
const maxTokenFileSize = 1 << 16

// EnvCredentials are a server and the token for it, both from the environment.
type EnvCredentials struct {
	Server string
	Token  string
	// TokenVariable is the variable the token came from.
	TokenVariable string
}

// CredentialsFromEnv returns the credentials to use instead of the profile. ok is false unless
// both a server and a token are set: a token alone is never sent to a profile's server, which
// may be another Shoehorn. A server alone is an error: a command meant for it would run against the
// profile's. --profile and --config go before the environment.
func CredentialsFromEnv() (creds EnvCredentials, ok bool, err error) {
	server := NormalizeServerURL(os.Getenv(EnvServer))
	if server == "" || profileOverride != "" || pathOverride != "" {
		return EnvCredentials{}, false, nil
	}
	token, source, err := TokenFromEnv()
	if err != nil {
		return EnvCredentials{}, false, err
	}
	if token == "" {
		return EnvCredentials{}, false, fmt.Errorf("%s is set to %s without a token. Set %s too, or unset %s to use your profile",
			EnvServer, server, EnvToken, EnvServer)
	}
	if err := CheckServerURL(server); err != nil {
		return EnvCredentials{}, false, fmt.Errorf("%s: %w", EnvServer, err)
	}
	variable := EnvToken
	if source == "file" {
		variable = EnvTokenFile
	}
	return EnvCredentials{Server: server, Token: token, TokenVariable: variable}, true, nil
}

// TokenFromEnv reads the token from the file SHOEHORN_TOKEN_FILE names, else from SHOEHORN_TOKEN.
// Its source is "file", "env" or "none". A file that is set and can't be read is an error.
func TokenFromEnv() (token, source string, err error) {
	if tokenFile := os.Getenv(EnvTokenFile); tokenFile != "" {
		info, statErr := os.Stat(tokenFile)
		if statErr != nil {
			return "", "file", fmt.Errorf("SHOEHORN_TOKEN_FILE: %w", statErr)
		}
		if info.IsDir() {
			return "", "file", fmt.Errorf("SHOEHORN_TOKEN_FILE %q is a directory, not a file", tokenFile)
		}
		if info.Size() > maxTokenFileSize {
			return "", "file", fmt.Errorf("SHOEHORN_TOKEN_FILE %q is %d bytes (max %d)", tokenFile, info.Size(), maxTokenFileSize)
		}
		data, readErr := os.ReadFile(tokenFile)
		if readErr != nil {
			return "", "file", fmt.Errorf("SHOEHORN_TOKEN_FILE: %w", readErr)
		}
		t := strings.TrimSpace(string(data))
		if t == "" {
			return "", "file", fmt.Errorf("SHOEHORN_TOKEN_FILE %q is empty", tokenFile)
		}
		return t, "file", nil
	}
	if envToken := os.Getenv(EnvToken); envToken != "" {
		return envToken, "env", nil
	}
	return "", "none", nil
}

// CheckServerURL checks that non-localhost servers use HTTPS.
// HTTP is only allowed for localhost/127.0.0.1/[::1] (development).
func CheckServerURL(serverURL string) error {
	if serverURL == "" {
		return nil
	}
	u, err := url.Parse(serverURL)
	if err != nil {
		return fmt.Errorf("invalid server URL: %w", err)
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme != "http" {
		return fmt.Errorf("unsupported URL scheme %q: use https:// for remote servers or http://localhost for local development", u.Scheme)
	}
	host := u.Hostname()
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return nil // HTTP is fine for local development
	}
	return fmt.Errorf("refusing plaintext HTTP connection to %q — your token would be sent unencrypted.\nUse HTTPS: %s",
		host, strings.Replace(serverURL, "http://", "https://", 1))
}

// NormalizeServerURL ensures the URL has an HTTP(S) scheme and no trailing
// slashes. A bare hostname such as "api.example.com" is prefixed with "https://".
// The function returns the cleaned URL suitable for use as a Client base URL.
func NormalizeServerURL(url string) string {
	if url != "" && !hasScheme(url) {
		url = "https://" + url
	}
	for len(url) > 0 && url[len(url)-1] == '/' {
		url = url[:len(url)-1]
	}
	return url
}

func hasScheme(rawURL string) bool {
	return strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://")
}
