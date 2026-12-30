package commands

import (
	"context"
	"fmt"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
)

var addonRetireCmd = &cobra.Command{
	Use:   "retire <slug>",
	Short: "Take an addon out of the marketplace",
	Long: `Takes an addon out of the marketplace, so nobody can install it. Where it is installed it
keeps running, and you can still publish fixes to it. Its slug stays taken.

Bring it back with: shoehorn addon restore <slug>`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runItemState(cmd, args[0], "Retiring", "retired. Nobody can install it, and it keeps running where it is installed",
			(*api.Client).RetireItem)
	},
}

var addonRestoreCmd = &cobra.Command{
	Use:   "restore <slug>",
	Short: "Bring a retired addon back to the marketplace",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runItemState(cmd, args[0], "Restoring", "in the marketplace again", (*api.Client).RestoreItem)
	},
}

func runItemState(cmd *cobra.Command, slug, doing, done string, call func(*api.Client, context.Context, string) (*api.ItemState, error)) error {
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}
	result, spinErr := tui.RunSpinner(fmt.Sprintf("%s %q...", doing, slug), func() (any, error) {
		return call(client, cmd.Context(), slug)
	})
	if spinErr != nil {
		return addonRunsError(spinErr)
	}
	state := result.(*api.ItemState)
	switch ui.DetectMode(Interactive(), NoInteractive(), OutputFormat()) {
	case ui.ModeJSON:
		return ui.RenderJSON(state)
	case ui.ModeYAML:
		return ui.RenderYAML(state)
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Addon %q is %s.\n", slug, done)
	return nil
}

func init() {
	addonCmd.AddCommand(addonRetireCmd, addonRestoreCmd)
}
