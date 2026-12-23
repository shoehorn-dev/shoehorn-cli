package commands

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
)

// defaultAddonRuns is how many runs `addon runs` lists without --limit.
const defaultAddonRuns = 20

var addonRunsLimit int

var addonSyncCmd = &cobra.Command{
	Use:   "sync <slug>",
	Short: "Run an addon's sync now",
	Long: `Runs an addon's sync now instead of at its next scheduled time, and prints how it went.
Fails when the sync fails.`,
	Args: cobra.ExactArgs(1),
	RunE: runAddonSync,
}

func runAddonSync(cmd *cobra.Command, args []string) error {
	slug := args[0]
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	result, spinErr := tui.RunSpinner(fmt.Sprintf("Syncing %q...", slug), func() (any, error) {
		return client.SyncAddon(cmd.Context(), slug)
	})
	if spinErr != nil {
		return addonRunsError(spinErr)
	}
	sync := result.(*api.AddonSync)

	switch ui.DetectMode(Interactive(), NoInteractive(), OutputFormat()) {
	case ui.ModeJSON:
		err = ui.RenderJSON(sync)
	case ui.ModeYAML:
		err = ui.RenderYAML(sync)
	default:
		printAddonSync(cmd, slug, sync)
	}
	if err != nil {
		return err
	}
	if sync.Outcome == api.AddonRunFailed {
		reason := sync.Error
		if reason == "" {
			reason = "the addon gave no reason"
		}
		return fmt.Errorf("sync of %q failed: %s", slug, strings.TrimSpace(reason))
	}
	return nil
}

func printAddonSync(cmd *cobra.Command, slug string, sync *api.AddonSync) {
	out := cmd.OutOrStdout()
	switch {
	case sync.Running:
		_, _ = fmt.Fprintf(out, "Addon %q is still running its sync. See how it went with: shoehorn addon runs %s\n", slug, slug)
	case sync.Outcome != api.AddonRunFailed:
		_, _ = fmt.Fprintf(out, "Addon %q synced in %s.\n", slug, runDuration(sync.DurationMs))
		if sync.ItemsSynced != nil {
			_, _ = fmt.Fprintf(out, "  Items: %d\n", *sync.ItemsSynced)
		}
		if sync.Message != "" {
			_, _ = fmt.Fprintf(out, "  %s\n", sync.Message)
		}
	}
}

var addonRunsCmd = &cobra.Command{
	Use:   "runs <slug>",
	Short: "List an addon's last syncs",
	Args:  cobra.ExactArgs(1),
	RunE:  runAddonRuns,
}

func runAddonRuns(cmd *cobra.Command, args []string) error {
	slug := args[0]
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	result, spinErr := tui.RunSpinner("Loading runs...", func() (any, error) {
		return client.ListAddonRuns(cmd.Context(), slug, addonRunsLimit)
	})
	if spinErr != nil {
		return addonRunsError(spinErr)
	}
	runs := result.([]api.AddonRun)

	switch ui.DetectMode(Interactive(), NoInteractive(), OutputFormat()) {
	case ui.ModeJSON:
		return ui.RenderJSON(runs)
	case ui.ModeYAML:
		return ui.RenderYAML(runs)
	}
	if len(runs) == 0 {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Addon %q hasn't synced yet.\n", slug)
		return nil
	}
	rows := make([][]string, len(runs))
	for i, run := range runs {
		startedBy := run.StartedBy
		if run.RequestedBy != "" {
			startedBy = run.RequestedBy
		}
		items := "-"
		if run.ItemsSynced != nil {
			items = strconv.FormatInt(*run.ItemsSynced, 10)
		}
		details := run.Error
		if details == "" {
			details = run.Message
		}
		rows[i] = []string{toSeconds(run.StartedAt), startedBy, run.Outcome, runDuration(run.DurationMs), items, firstLine(details)}
	}
	ui.RenderTable([]string{"Started", "By", "Outcome", "Duration", "Items", "Details"}, rows)
	return nil
}

// addonRunsError says when the server is too old to have the route, which answers with a 404 or
// 405 that has no error code.
func addonRunsError(err error) error {
	var apiErr *api.APIError
	if errors.As(err, &apiErr) && apiErr.Code == "" &&
		(apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusMethodNotAllowed) {
		return errors.New("this needs Shoehorn 0.8.0 or later")
	}
	return err
}

func runDuration(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	if d >= time.Second {
		d = d.Round(100 * time.Millisecond)
	}
	return d.String()
}

// toSeconds drops the fraction of an RFC 3339 time.
func toSeconds(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	return t.Format(time.RFC3339)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func init() {
	addonRunsCmd.Flags().IntVar(&addonRunsLimit, "limit", defaultAddonRuns, "number of runs to list, up to 50")
	addonCmd.AddCommand(addonSyncCmd)
	addonCmd.AddCommand(addonRunsCmd)
}
