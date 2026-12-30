package commands

import (
	"os"
	"testing"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/config"
)

// TestMain drops the login in the environment of whoever runs the tests.
func TestMain(m *testing.M) {
	for _, name := range []string{config.EnvServer, config.EnvToken, config.EnvTokenFile} {
		if err := os.Unsetenv(name); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}
