package commands

import (
	"fmt"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/config"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
)

var whoamiCmd = &cobra.Command{
	Use:   "whoami",
	Short: "Show current user info",
	Long:  `Display full information about the currently authenticated user.`,
	RunE:  runWhoami,
}

func init() {
	rootCmd.AddCommand(whoamiCmd)
}

func runWhoami(cmd *cobra.Command, args []string) error {
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}
	ctx := cmd.Context()

	result, spinErr := tui.RunSpinner("Fetching user info...", func() (any, error) {
		return client.GetMe(ctx)
	})
	if spinErr != nil {
		return fmt.Errorf("fetch user: %w", spinErr)
	}

	me := result.(*api.MeResponse)

	mode := ui.DetectMode(interactive, noInteractive, outputFormat)
	if mode == ui.ModeJSON {
		return ui.RenderJSON(me)
	}
	if mode == ui.ModeYAML {
		return ui.RenderYAML(me)
	}

	panel := tui.RenderDetail(whoamiTitle(), []tui.DetailSection{
		{
			Fields: []tui.Field{
				{Label: "Username", Value: me.Username},
				{Label: "Email", Value: me.Email},
				{Label: "Tenant", Value: me.TenantID},
				{Label: "User ID", Value: me.ID},
			},
		},
	})

	fmt.Println(panel)
	return nil
}

// whoamiTitle says which server the command talked to and how it signed in, the way
// `gh auth status` does: "am I pointed at prod or staging" is the question at a glance.
func whoamiTitle() string {
	if fromEnv, ok, _ := config.CredentialsFromEnv(); ok {
		return fmt.Sprintf("Signed in to %s (%s)", fromEnv.Server, fromEnv.TokenVariable)
	}
	cfg, err := config.Load()
	if err != nil {
		return "Signed in"
	}
	profile, err := cfg.GetCurrentProfile()
	if err != nil || profile == nil || profile.Server == "" {
		return "Signed in"
	}
	authKind := "session"
	if cfg.IsPATAuth() {
		authKind = "PAT"
	}
	return fmt.Sprintf("Signed in to %s (%s)", profile.Server, authKind)
}
