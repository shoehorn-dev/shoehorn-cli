package commands

import (
	"fmt"
	"strings"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
)

const (
	defaultAddonChanges = 20
	maxAddonChanges     = 100
	// shownHash is how much of a SHA-256 the table shows; JSON and YAML have all of it.
	shownHash = 12
)

var addonChangesLimit int

var addonChangesCmd = &cobra.Command{
	Use:   "changes <slug>",
	Short: "List who changed an addon",
	Long: `Lists who published, installed, configured, enabled, disabled, uninstalled, retired or restored
an addon, and who set or deleted its secrets, newest first. An uninstalled addon keeps its list.

switched_off is Shoehorn's own: it stopped the addon because its scheduled syncs kept throwing, crashing or timing out.`,
	Args: cobra.ExactArgs(1),
	RunE: runAddonChanges,
}

func runAddonChanges(cmd *cobra.Command, args []string) error {
	slug := args[0]
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}
	more := false
	result, spinErr := tui.RunSpinner("Loading changes...", func() (any, error) {
		list, hasMore, err := client.ListItemChanges(cmd.Context(), slug, addonChangesLimit)
		more = hasMore
		return list, err
	})
	if spinErr != nil {
		return addonRunsError(spinErr)
	}
	changes := result.([]api.ItemChange)
	if more {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), moreChanges(len(changes)))
	}

	switch ui.DetectMode(Interactive(), NoInteractive(), OutputFormat()) {
	case ui.ModeJSON:
		return ui.RenderJSON(changes)
	case ui.ModeYAML:
		return ui.RenderYAML(changes)
	}
	if len(changes) == 0 {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "No recorded changes to %q.\n", slug)
		return nil
	}
	rows := make([][]string, len(changes))
	for i, c := range changes {
		by := c.By
		if c.ByType == "api" {
			by += " (API key)"
		}
		rows[i] = []string{addonLine(toSeconds(c.At)), addonLine(strings.ReplaceAll(c.Change, "_", " ")), addonLine(by), addonLine(changeDetails(c))}
	}
	ui.RenderTable([]string{"When", "Change", "By", "Details"}, rows)
	return nil
}

// moreChanges says that a list was cut off. It goes to stderr, so JSON and YAML stay whole.
func moreChanges(shown int) string {
	if shown < maxAddonChanges {
		return fmt.Sprintf("These are the newest %d changes. List more with --limit, up to %d.", shown, maxAddonChanges)
	}
	return fmt.Sprintf("These are the newest %d changes. Older ones are in the audit log.", shown)
}

// changeDetails is what a change touched, in one line.
func changeDetails(c api.ItemChange) string {
	var parts []string
	switch {
	case c.PreviousVersion != "" && c.PreviousVersion != c.Version:
		parts = append(parts, c.PreviousVersion+" to "+c.Version)
	case c.Version != "":
		parts = append(parts, c.Version)
	}
	if c.CodeSHA256 != "" && c.CodeSHA256 != c.PreviousCodeSHA256 {
		parts = append(parts, "code "+shortHash(c.CodeSHA256))
	}
	if c.FrontendSHA256 != "" && c.FrontendSHA256 != c.PreviousFrontend {
		parts = append(parts, "frontend "+shortHash(c.FrontendSHA256))
	}
	if len(c.AddedPermissions) > 0 {
		parts = append(parts, "adds "+strings.Join(c.AddedPermissions, ", "))
	}
	if len(c.ConfigKeys) > 0 {
		keys := strings.Join(c.ConfigKeys, ", ")
		if c.MoreConfigKeys > 0 {
			keys += fmt.Sprintf(" and %d more", c.MoreConfigKeys)
		}
		parts = append(parts, keys)
	}
	if c.SecretKey != "" {
		parts = append(parts, c.SecretKey)
	}
	if c.EntitiesRemoved > 0 {
		parts = append(parts, fmt.Sprintf("entities removed: %d", c.EntitiesRemoved))
	}
	if c.DocumentsRemoved > 0 {
		parts = append(parts, fmt.Sprintf("documents removed: %d", c.DocumentsRemoved))
	}
	if c.SecretsRemoved > 0 {
		parts = append(parts, fmt.Sprintf("secrets removed: %d", c.SecretsRemoved))
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, "; ")
}

func shortHash(hash string) string { return hash[:min(len(hash), shownHash)] }

func init() {
	addonChangesCmd.Flags().IntVar(&addonChangesLimit, "limit", defaultAddonChanges, fmt.Sprintf("number of changes to list, up to %d", maxAddonChanges))
	addonCmd.AddCommand(addonChangesCmd)
}
