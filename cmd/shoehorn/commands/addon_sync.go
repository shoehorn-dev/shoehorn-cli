package commands

import (
	"context"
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
		sync, err := client.SyncAddon(cmd.Context(), slug)
		if err != nil {
			return nil, syncCutOff(slug, err)
		}
		return waitForSync(cmd.Context(), slug, sync, func(ctx context.Context) ([]api.AddonRun, error) {
			return client.ListAddonRuns(ctx, slug, maxAddonRuns)
		})
	})
	if spinErr != nil {
		return addonRunsError(spinErr)
	}
	sync := result.(*api.AddonSync)
	if sync.Running {
		// Its outcome isn't known, and a pipeline can't go on as if it were good. Shoehorn lists a
		// sync it went down in as failed (lost), unless it couldn't store that the sync started.
		cmd.SilenceUsage = true
		return fmt.Errorf("the sync of %q has no outcome yet%s: it is still going, or Shoehorn went down while it ran. See its runs with: shoehorn addon runs %s",
			slug, runName(sync.ID), slug)
	}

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
		said := sync.Error
		if said == "" {
			said = "the addon gave no reason"
		}
		how := ""
		if reason := runReason(sync.AddonRun); reason != "" {
			how = " (" + reason + ")"
		}
		return fmt.Errorf("sync of %q failed%s: %s", slug, how, strings.TrimSpace(addonLine(said)))
	}
	if sync.Outcome != api.AddonRunOK {
		cmd.SilenceUsage = true
		if sync.Outcome == "" {
			return fmt.Errorf("the sync of %q%s has no outcome. See its runs with: shoehorn addon runs %s", slug, runName(sync.ID), slug)
		}
		return fmt.Errorf("the sync of %q%s ended as %q, which this CLI doesn't know. Update the CLI, or see its runs with: shoehorn addon runs %s",
			slug, runName(sync.ID), addonLine(sync.Outcome), slug)
	}
	return nil
}

// syncCutOff says what may have become of a sync whose request broke off: Shoehorn starts it before it
// answers. That is a request that went out and got no answer, or a proxy's failure, which has none of
// Shoehorn's codes. Any other error, and that of a command someone stopped, comes back as it is.
func syncCutOff(slug string, err error) error {
	var apiErr *api.APIError
	var unanswered *api.UnansweredError
	proxys := errors.As(err, &apiErr) && apiErr.Code == "" && apiErr.StatusCode >= http.StatusInternalServerError
	if !proxys && !errors.As(err, &unanswered) || errors.Is(err, context.Canceled) {
		return err
	}
	return fmt.Errorf("the connection to Shoehorn broke before the sync of %q ended. It may still be going. See its runs with: shoehorn addon runs %s (%w)", slug, slug, err)
}

// How a sync that is still running is waited for. Shoehorn answers after 20 seconds, ends a sync
// within 40 of its start and gives one up as lost after 60, so how it ended is in the list inside
// syncPollFor. Tests shorten both.
var (
	syncPollEvery = 2 * time.Second
	syncPollFor   = 45 * time.Second
)

// maxAddonRuns is how many runs Shoehorn keeps for an addon, and the most one request lists.
const maxAddonRuns = 50

// waitForSync returns sync when it has ended. One that is still running is waited for: Shoehorn
// named its run, and the addon's list says how it ended. A sync that isn't listed after syncPollFor,
// or is still listed as running, comes back as it is, still running. One listed with an outcome this
// CLI doesn't know may not have ended: it is waited for too, and then comes back as it was listed.
//
// A poll that fails for a reason that passes is asked again until the time is up: the sync goes
// on whatever happens to the listing, and an API that restarts in the middle is back within the
// wait (EH-13). When the outcome can't be read at all, the error says that the sync was started.
func waitForSync(ctx context.Context, slug string, sync *api.AddonSync, runs func(context.Context) ([]api.AddonRun, error)) (*api.AddonSync, error) {
	if !sync.Running || sync.ID == "" {
		return sync, nil
	}
	unread := func(err error) error {
		return fmt.Errorf("the sync of %q was started%s, but how it went couldn't be read: %w. See its runs with: shoehorn addon runs %s",
			slug, runName(sync.ID), err, slug)
	}
	ctx, cancel := context.WithTimeout(ctx, syncPollFor)
	defer cancel()
	tick := time.NewTicker(syncPollEvery)
	defer tick.Stop()
	var lastErr error
	seen := sync
	for {
		listed, err := runs(ctx)
		switch {
		case err == nil:
			lastErr = nil
		case ctx.Err() != nil:
			// The wait is over, or the command was interrupted: not this poll's failure.
		case !mayPass(err):
			return nil, unread(err)
		default:
			lastErr = err
		}
		for _, run := range listed {
			if run.ID != sync.ID || run.Outcome == api.AddonRunRunning {
				continue
			}
			seen = &api.AddonSync{AddonRun: run}
			if run.Outcome == api.AddonRunOK || run.Outcome == api.AddonRunFailed {
				return seen, nil
			}
		}
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return nil, unread(lastErr)
			}
			return seen, nil
		case <-tick.C:
		}
	}
}

// mayPass reports whether a failed request is worth sending again: Shoehorn failed or was out of
// reach, as opposed to refusing the request.
func mayPass(err error) bool {
	var apiErr *api.APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode >= http.StatusInternalServerError || apiErr.StatusCode == http.StatusTooManyRequests
	}
	return true
}

// runName is a run's id as it goes into a sentence, or nothing for a run without one.
func runName(id string) string {
	if id == "" {
		return ""
	}
	return " (run " + addonLine(id) + ")"
}

func printAddonSync(cmd *cobra.Command, slug string, sync *api.AddonSync) {
	out := cmd.OutOrStdout()
	if sync.Outcome == api.AddonRunOK {
		_, _ = fmt.Fprintf(out, "Addon %q synced in %s.\n", slug, runDuration(sync.DurationMs))
		if sync.ItemsSynced != nil {
			_, _ = fmt.Fprintf(out, "  Items: %d\n", *sync.ItemsSynced)
		}
		if sync.Message != "" {
			_, _ = fmt.Fprintf(out, "  %s\n", addonLine(sync.Message))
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
		reason := runReason(run)
		if reason == "" {
			reason = "-"
		}
		duration := runDuration(run.DurationMs)
		if run.Reason == api.AddonRunLost {
			duration = "-"
		}
		rows[i] = []string{addonLine(toSeconds(run.StartedAt)), addonLine(startedBy), addonLine(run.Outcome), reason, duration, items, addonLine(firstLine(details))}
	}
	ui.RenderTable([]string{"Started", "By", "Outcome", "Reason", "Duration", "Items", "Details"}, rows)
	return nil
}

// runReason is how a run failed, in the server's fixed words: the reason, and the kind of the
// error it threw when there is one. Empty for a run that was ok, and for one from a server that
// doesn't say.
func runReason(run api.AddonRun) string {
	reason, code := addonLine(run.Reason), addonLine(run.ErrorCode)
	switch {
	case reason != "" && code != "":
		return reason + ", " + code
	case reason != "":
		return reason
	}
	return code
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
	addonRunsCmd.Flags().IntVar(&addonRunsLimit, "limit", defaultAddonRuns, fmt.Sprintf("number of runs to list, up to %d", maxAddonRuns))
	addonCmd.AddCommand(addonSyncCmd)
	addonCmd.AddCommand(addonRunsCmd)
}
