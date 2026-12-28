package commands

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/config"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/spf13/cobra"
)

var (
	serverURL string
	patToken  string
)

// authCmd represents the auth command group
var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Authentication commands",
	Long:  `Manage authentication with the Shoehorn platform.`,
}

// loginCmd represents the auth login command
var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Login to Shoehorn",
	Long: `Authenticate with the Shoehorn platform using a Personal Access Token.

Create a PAT in the Shoehorn UI under Profile > API Tokens, then run:
  shoehorn auth login --server http://localhost:8080 --token shp_your_token

In CI you don't need to log in. With SHOEHORN_SERVER and SHOEHORN_TOKEN (or SHOEHORN_TOKEN_FILE)
both set, every command uses them instead of a profile. --profile and --config go before them.`,
	RunE: runLogin,
}

// statusCmd represents the auth status command
var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show authentication status",
	Long:  `Display current authentication status and profile information.`,
	RunE:  runStatus,
}

// logoutCmd represents the auth logout command
var logoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Logout from Shoehorn",
	Long:  `Clear local credentials. Note: tokens are not revoked on the server.`,
	RunE:  runLogout,
}

func init() {
	loginCmd.Flags().StringVar(&serverURL, "server", "http://localhost:8080", "Shoehorn API server URL")
	loginCmd.Flags().StringVar(&patToken, "token", "", "Personal Access Token (shp_xxx)")

	authCmd.AddCommand(loginCmd)
	authCmd.AddCommand(statusCmd)
	authCmd.AddCommand(logoutCmd)

	rootCmd.AddCommand(authCmd)
}

func runLogin(cmd *cobra.Command, args []string) error {
	token, source, err := resolveToken(patToken)
	if err != nil {
		return err
	}
	if token == "" {
		return fmt.Errorf("a Personal Access Token is required\n\nUsage:\n  shoehorn auth login --server <url> --token <PAT>\n\nPreferred (avoids process-list exposure):\n  export SHOEHORN_TOKEN_FILE=/path/to/token\n  export SHOEHORN_TOKEN=shp_xxx")
	}
	if source == "flag" {
		fmt.Fprintln(os.Stderr, "Warning: passing tokens via --token is visible in process lists. Prefer SHOEHORN_TOKEN_FILE or SHOEHORN_TOKEN env var instead.")
	}
	if env := os.Getenv(config.EnvServer); env != "" && !cmd.Flags().Changed("server") {
		serverURL = env
	}
	serverURL = config.NormalizeServerURL(serverURL)
	if err := config.CheckServerURL(serverURL); err != nil {
		return err
	}
	return runLoginWithPAT(cmd.Context(), serverURL, token)
}

// resolveToken determines the token to log in with: the --token flag, else the environment
// (config.TokenFromEnv). It returns the token, its source ("flag", "file", "env" or "none"), and
// an error when a source that was set can't be read.
func resolveToken(flagValue string) (token, source string, err error) {
	if flagValue != "" {
		return flagValue, "flag", nil
	}
	return config.TokenFromEnv()
}

// runLoginWithPAT authenticates using a Personal Access Token
func runLoginWithPAT(ctx context.Context, server, token string) error {
	client := api.NewClient(server)
	client.SetToken(token)

	// Verify token by calling /me
	result, err := tui.RunSpinner("Verifying token...", func() (any, error) {
		return client.GetMe(ctx)
	})
	if err != nil {
		return fmt.Errorf("authentication failed: %w", err)
	}

	me := result.(*api.MeResponse)

	// Save config
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	currentProfile := cfg.Profiles[cfg.CurrentProfile]
	if currentProfile == nil {
		currentProfile = &config.Profile{Name: cfg.CurrentProfile}
		cfg.Profiles[cfg.CurrentProfile] = currentProfile
	}

	currentProfile.Server = server
	currentProfile.Auth = &config.Auth{
		ProviderType: "pat",
		Issuer:       server,
		AccessToken:  token,
		User: &config.User{
			Email:    me.Email,
			Name:     me.Name,
			TenantID: me.TenantID,
		},
	}

	if err := cfg.Save(); err != nil {
		return fmt.Errorf("save config: %w", err)
	}

	// Success panel
	var lines []string
	if me.Name != "" {
		lines = append(lines, fmt.Sprintf("%s  %s", tui.LabelStyle.Render("Name"), me.Name))
	}
	if me.Email != "" {
		lines = append(lines, fmt.Sprintf("%s  %s", tui.LabelStyle.Render("Email"), me.Email))
	}
	if me.Name == "" && me.Email == "" {
		lines = append(lines, fmt.Sprintf("%s  %s", tui.LabelStyle.Render("Account"), "Service Account (PAT)"))
	}
	lines = append(lines, fmt.Sprintf("%s  %s", tui.LabelStyle.Render("Tenant"), me.TenantID))
	lines = append(lines, fmt.Sprintf("%s  %s", tui.LabelStyle.Render("Server"), server))
	if len(me.Roles) > 0 {
		lines = append(lines, fmt.Sprintf("%s  %s", tui.LabelStyle.Render("Roles"), strings.Join(me.Roles, ", ")))
	}
	fmt.Println(tui.SuccessBox("Authenticated with PAT", strings.Join(lines, "\n")))
	return nil
}

func runStatus(cmd *cobra.Command, args []string) error {
	fromEnv, ok, err := config.CredentialsFromEnv()
	if err != nil {
		return err
	}
	if ok {
		fmt.Printf("Profile: none, %s and %s are set\n", config.EnvServer, fromEnv.TokenVariable)
		fmt.Printf("Server:  %s\n", fromEnv.Server)
		printServerStatus(cmd.Context(), fromEnv.Server, fromEnv.Token)
		return nil
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	currentProfile, err := cfg.GetCurrentProfile()
	if err != nil {
		return err
	}

	fmt.Printf("Profile: %s\n", cfg.CurrentProfile)
	fmt.Printf("Server:  %s\n", currentProfile.Server)

	if !cfg.IsAuthenticated() {
		fmt.Println("Status:  Not authenticated")
		fmt.Println()
		fmt.Println("Run 'shoehorn auth login --token <PAT>' to authenticate")
		return nil
	}

	if cfg.IsPATAuth() {
		fmt.Println("Status:  Authenticated (PAT)")
	} else {
		fmt.Println("Status:  Authenticated")
	}

	if currentProfile.Auth.User != nil {
		if currentProfile.Auth.User.Email != "" {
			fmt.Printf("Email:   %s\n", currentProfile.Auth.User.Email)
		}
		if currentProfile.Auth.User.Name != "" {
			fmt.Printf("Name:    %s\n", currentProfile.Auth.User.Name)
		}
		if currentProfile.Auth.User.Email == "" && currentProfile.Auth.User.Name == "" {
			fmt.Println("Account: Service Account (PAT)")
		}
		if currentProfile.Auth.User.TenantID != "" {
			fmt.Printf("Tenant:  %s\n", currentProfile.Auth.User.TenantID)
		}
	}

	if cfg.IsTokenExpired() {
		fmt.Println("Token:   Expired (use 'shoehorn auth login' to refresh)")
	} else if cfg.IsPATAuth() {
		fmt.Println("Token:   Valid (PAT, no expiry)")
	} else {
		timeUntilExpiry := time.Until(currentProfile.Auth.ExpiresAt)
		fmt.Printf("Token:   Valid (expires in %s)\n", formatDuration(timeUntilExpiry))
	}

	// Verify with server
	if currentProfile.Auth.AccessToken != "" && !cfg.IsTokenExpired() {
		printServerStatus(cmd.Context(), currentProfile.Server, currentProfile.Auth.AccessToken)
	}

	return nil
}

// printServerStatus asks the server whether it takes the token.
func printServerStatus(ctx context.Context, server, token string) {
	client := api.NewClient(server)
	client.SetToken(token)
	status, err := client.GetAuthStatus(ctx)
	switch {
	case err != nil:
		fmt.Println("Server:  Unable to verify (offline or token invalid)")
	case status.Authenticated:
		fmt.Println("Server:  Token verified with server")
	default:
		fmt.Println("Server:  Token rejected by server")
	}
}

func runLogout(cmd *cobra.Command, args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	currentProfile, err := cfg.GetCurrentProfile()
	if err != nil {
		return err
	}

	currentProfile.Auth = nil

	if err := cfg.Save(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	fmt.Printf("Logged out from profile: %s\n", cfg.CurrentProfile)
	fmt.Println("Note: Tokens are not revoked on the server. They will expire naturally.")
	return nil
}

func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}
