package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/table"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/addon"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"golang.org/x/term"
)

// addonCmd is the parent command for all addon subcommands.
var addonCmd = &cobra.Command{
	Use:   "addon",
	Short: "Manage addons",
	Long:  `List, install, manage, and develop addons for the Shoehorn platform.`,
}

// ─── addon list ─────────────────────────────────────────────────────────────

var addonListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls"},
	Short:   "List installed addons",
	RunE:    runAddonList,
}

func runAddonList(cmd *cobra.Command, _ []string) error {
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	result, spinErr := tui.RunSpinner("Loading addons...", func() (any, error) {
		return client.ListInstalledAddons(cmd.Context())
	})
	if spinErr != nil {
		return fmt.Errorf("list addons: %w", spinErr)
	}

	addons := result.([]*api.Addon)

	mode := ui.DetectMode(Interactive(), NoInteractive(), OutputFormat())
	if mode == ui.ModeJSON {
		return ui.RenderJSON(addons)
	}
	if mode == ui.ModeYAML {
		return ui.RenderYAML(addons)
	}

	if len(addons) == 0 {
		fmt.Println("No addons installed.")
		fmt.Println("  Install one with: shoehorn addon install <slug>")
		return nil
	}

	colNames := []string{"Slug", "Kind", "Version", "Enabled", "Status", "Last sync"}
	rows := make([][]string, len(addons))
	for i, a := range addons {
		enabled := "yes"
		if !a.Enabled {
			enabled = "no"
		}
		status := addonLine(a.AddonStatus)
		if status == "" {
			status = "-"
		}
		rows[i] = []string{addonLine(a.Slug), addonLine(a.Kind), addonLine(a.Version), enabled, status,
			lastSyncText(a.SyncStatus, a.LastSyncReason, a.LastSyncErrorCode, a.LastSyncItems)}
	}

	if mode == ui.ModeInteractive {
		tuiCols := []table.Column{
			{Title: "Slug", Width: 24},
			{Title: "Kind", Width: 12},
			{Title: "Version", Width: 10},
			{Title: "Enabled", Width: 8},
			{Title: "Status", Width: 12},
			{Title: "Last sync", Width: 30},
		}
		tuiRows := make([]table.Row, len(rows))
		for i, r := range rows {
			tuiRows[i] = table.Row(r)
		}
		_, err = tui.RunTable(tui.TableConfig{
			Title:   fmt.Sprintf("Installed Addons (%d)", len(addons)),
			Columns: tuiCols,
			Rows:    tuiRows,
		})
		return err
	}

	ui.RenderTable(colNames, rows)
	return nil
}

// lastSyncText says how an addon's last sync ended: "ok, 42 items", "failed (threw, UPSTREAM)",
// or a dash when nothing has synced or the server doesn't say.
func lastSyncText(syncStatus, reason, code string, items *int64) string {
	switch syncStatus {
	case "", "pending":
		return "-"
	case api.AddonRunOK:
		if items == nil {
			return "ok"
		}
		if *items == 1 {
			return "ok, 1 item"
		}
		return fmt.Sprintf("ok, %d items", *items)
	case api.AddonRunFailed:
		if how := runReason(api.AddonRun{Reason: reason, ErrorCode: code}); how != "" {
			return "failed (" + how + ")"
		}
		return "failed"
	}
	return addonLine(syncStatus)
}

// errAddonNotInstalled is the status of an addon nobody installed. The status route answers such
// a slug with 200 and "not_loaded", which read as an installed addon that isn't running.
type errAddonNotInstalled struct{ slug string }

func (e *errAddonNotInstalled) Error() string {
	return fmt.Sprintf("addon %q isn't installed", e.slug)
}

// addStoredFacts adds what the addon's installation says to its status: name, version, schedule
// and how the last sync ended. A Shoehorn before 0.8.0 has none of it, and a caller who may not
// read the installation still gets the status, so a failed read only shows with --debug. The one
// answer that isn't passed over is the server saying the addon isn't installed.
func addStoredFacts(ctx context.Context, client *api.Client, slug string, status *api.AddonStatus) error {
	inst, err := client.GetInstalledAddon(ctx, slug)
	var apiErr *api.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound && apiErr.Code == "NOT_FOUND" {
		return &errAddonNotInstalled{slug: slug}
	}
	if err != nil {
		Logger.Debug("addon status shown without its installation", zap.String("slug", slug), zap.Error(err))
		return nil
	}
	status.Name, status.Version, status.Schedule = inst.Name, inst.Version, inst.Schedule
	status.Retired, status.WebhookPath = inst.Retired, inst.WebhookPath
	status.LastSyncReason, status.LastSyncErrorCode, status.LastSyncItems = inst.LastSyncReason, inst.LastSyncErrorCode, inst.LastSyncItems
	if status.AddonStatus == "" {
		status.AddonStatus = inst.AddonStatus
	}
	if status.SyncStatus == "" {
		status.SyncStatus = inst.SyncStatus
	}
	if status.LastSyncAt == "" {
		status.LastSyncAt = inst.LastSyncAt
	}
	if status.LastSuccessAt == "" {
		status.LastSuccessAt = inst.LastSuccessAt
	}
	return nil
}

func addonLimitsText(l *api.AddonLimits) string {
	return fmt.Sprintf("%d MB, %d s a call, %d HTTP requests a minute", l.MemoryMB, l.RouteSeconds, l.HTTPPerMinute)
}

// ─── addon status ───────────────────────────────────────────────────────────

var addonStatusCmd = &cobra.Command{
	Use:   "status <slug>",
	Short: "Show addon runtime status",
	Args:  cobra.ExactArgs(1),
	RunE:  runAddonStatus,
}

func runAddonStatus(cmd *cobra.Command, args []string) error {
	slug := args[0]
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	result, spinErr := tui.RunSpinner("Loading status...", func() (any, error) {
		status, err := client.GetAddonStatus(cmd.Context(), slug)
		if err != nil {
			return nil, err
		}
		if err := addStoredFacts(cmd.Context(), client, slug, status); err != nil {
			return nil, err
		}
		return status, nil
	})
	var missing *errAddonNotInstalled
	if errors.As(spinErr, &missing) {
		cmd.SilenceUsage = true
		return missing
	}
	if spinErr != nil {
		return fmt.Errorf("get addon status: %w", spinErr)
	}

	status := result.(*api.AddonStatus)

	mode := ui.DetectMode(Interactive(), NoInteractive(), OutputFormat())
	if mode == ui.ModeJSON {
		return ui.RenderJSON(status)
	}
	if mode == ui.ModeYAML {
		return ui.RenderYAML(status)
	}

	enabled := "yes"
	if !status.Enabled {
		enabled = "no"
	}

	memStr := "-"
	if status.VMMemory > 0 {
		memStr = addon.FormatBuildSize(status.VMMemory)
	}

	// The stored status is the addon's; status.Status is what the pod that answered runs.
	shown := status.AddonStatus
	if shown == "" {
		shown = status.Status
	}
	shown = addonLine(shown)
	statusText := tui.StatusColor(shown).Render(shown)
	if status.AutoDisabled || status.AddonStatus == "switched_off" {
		statusText = tui.ErrorStyle.Render("switched off") +
			fmt.Sprintf(" (%d syncs in a row threw an error, crashed or timed out). Start it again with: shoehorn addon enable %s", status.ConsecutiveErrors, slug)
	}

	if status.AddonsOff {
		statusText = "stopped. Addons are turned off on this Shoehorn (addons.enabled)"
	}

	sections := []tui.DetailSection{
		{
			Fields: []tui.Field{
				{Label: "Slug", Value: slug},
				{Label: "Status", Value: statusText},
				{Label: "Enabled", Value: enabled},
				{Label: "Executions", Value: fmt.Sprintf("%d", status.ExecCount)},
				{Label: "Errors", Value: fmt.Sprintf("%d", status.ErrorCount)},
				{Label: "VM Memory", Value: memStr},
			},
		},
	}

	if status.Limits != nil {
		sections[0].Fields = append(sections[0].Fields,
			tui.Field{Label: "Limits", Value: addonLimitsText(status.Limits)})
	}
	if status.Name != "" {
		sections[0].Fields = append(sections[0].Fields, tui.Field{Label: "Name", Value: addonLine(status.Name)})
	}
	if status.Version != "" {
		sections[0].Fields = append(sections[0].Fields, tui.Field{Label: "Version", Value: addonLine(status.Version)})
	}
	if status.Retired {
		sections[0].Fields = append(sections[0].Fields, tui.Field{Label: "Retired", Value: "yes. Nobody can install it, and it stays installed here"})
	}
	if status.WebhookPath != "" {
		sections[0].Fields = append(sections[0].Fields, tui.Field{Label: "Webhook Address", Value: addonLine(client.BaseURL() + status.WebhookPath)})
	}
	if status.Schedule != "" {
		sections[0].Fields = append(sections[0].Fields, tui.Field{Label: "Schedule", Value: addonLine(status.Schedule)})
	}
	if status.LastSyncAt != "" {
		lastSync := addonLine(status.LastSyncAt)
		if how := lastSyncText(status.SyncStatus, status.LastSyncReason, status.LastSyncErrorCode, status.LastSyncItems); how != "-" {
			lastSync += ", " + how
		}
		sections[0].Fields = append(sections[0].Fields, tui.Field{Label: "Last Sync", Value: lastSync})
	}
	if status.LastSuccessAt != "" && status.SyncStatus != api.AddonRunOK {
		sections[0].Fields = append(sections[0].Fields, tui.Field{Label: "Last OK Sync", Value: addonLine(status.LastSuccessAt)})
	}
	if status.LastError != "" {
		sections[0].Fields = append(sections[0].Fields,
			tui.Field{Label: "Last Error", Value: tui.ErrorStyle.Render(addonLine(status.LastError))})
	}

	fmt.Println(tui.RenderDetail(slug, sections))
	return nil
}

// ─── addon install ──────────────────────────────────────────────────────────

var addonInstallCmd = &cobra.Command{
	Use:   "install <slug>",
	Short: "Install an addon from the marketplace",
	Long: `Install an addon from the marketplace.

Lists what the addon may do and asks before it installs. --yes skips the question. Without a
terminal, as in CI, it lists them and installs.`,
	Args: cobra.ExactArgs(1),
	RunE: runAddonInstall,
}

func runAddonInstall(cmd *cobra.Command, args []string) error {
	slug := args[0]
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	goOn, err := confirmInstall(cmd, client, slug)
	if err != nil {
		return err
	}
	if !goOn {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Cancelled.") // terminal output; nothing to do if stdout is gone
		return nil
	}

	result, spinErr := tui.RunSpinner(fmt.Sprintf("Installing %q...", slug), func() (any, error) {
		return client.InstallAddon(cmd.Context(), slug)
	})
	if spinErr != nil {
		return fmt.Errorf("install addon: %w", spinErr)
	}
	if reason := result.(*api.Addon).LoadError; reason != "" {
		return fmt.Errorf("addon %q is installed, but it didn't load: %s", slug, strings.TrimSpace(addonLine(reason)))
	}

	fmt.Printf("Addon %q installed successfully.\n", slug)
	return nil
}

// confirmInstall lists what the addon may do and asks whether to install it. An addon that isn't
// there is left to the install, which says so. Servers before 0.8.0 don't say what an addon may do.
func confirmInstall(cmd *cobra.Command, client *api.Client, slug string) (bool, error) {
	item, err := client.GetMarketplaceItem(cmd.Context(), slug)
	var refused *api.APIError
	if errors.As(err, &refused) && refused.StatusCode == http.StatusNotFound {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("read what addon %q may do: %w", slug, err)
	}
	if len(item.Permissions) == 0 {
		return true, nil
	}
	w := cmd.ErrOrStderr()
	_, _ = fmt.Fprintf(w, "Addon %q may use:\n", slug) // terminal output; nothing to do if stderr is gone
	for _, line := range permissionLines(item.Permissions) {
		_, _ = fmt.Fprintln(w, line)
	}
	reader := publishPromptInput()
	if reader == nil {
		return true, nil
	}
	return tui.Confirm("Install it?", YesFlag(), reader)
}

// ─── addon uninstall ────────────────────────────────────────────────────────

// uninstallPromptInput is where addon uninstall reads its yes or no. Nil means there is nobody
// to ask (no terminal, or --no-interactive), so --yes is needed. Tests replace it.
var uninstallPromptInput = func() io.Reader {
	if NoInteractive() || !term.IsTerminal(int(os.Stdin.Fd())) {
		return nil
	}
	return os.Stdin
}

var addonUninstallCmd = &cobra.Command{
	Use:   "uninstall <slug>",
	Short: "Uninstall an addon",
	Long: `Uninstall an addon. This deletes its secrets and the catalog entities and
documents it wrote. Installing it again and letting it sync writes them back.

Asks first; --yes skips the question.`,
	Args: cobra.ExactArgs(1),
	RunE: runAddonUninstall,
}

func runAddonUninstall(cmd *cobra.Command, args []string) error {
	slug := args[0]
	confirmed, err := tui.Confirm(
		fmt.Sprintf("Uninstall %q? This deletes its secrets and the catalog entities and documents it wrote.", slug),
		YesFlag(),
		uninstallPromptInput(),
	)
	if err != nil {
		return err
	}
	if !confirmed {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Cancelled.") // terminal output; nothing to do if stdout is gone
		return nil
	}

	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	_, spinErr := tui.RunSpinner(fmt.Sprintf("Uninstalling %q...", slug), func() (any, error) {
		err := client.UninstallAddon(cmd.Context(), slug)
		return nil, err
	})
	if spinErr != nil {
		return fmt.Errorf("uninstall addon: %w", spinErr)
	}

	fmt.Printf("Addon %q uninstalled.\n", slug)
	return nil
}

// ─── addon enable ───────────────────────────────────────────────────────────

var addonEnableCmd = &cobra.Command{
	Use:   "enable <slug>",
	Short: "Enable a disabled or switched-off addon",
	Args:  cobra.ExactArgs(1),
	RunE:  runAddonEnable,
}

func runAddonEnable(cmd *cobra.Command, args []string) error {
	slug := args[0]
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	result, spinErr := tui.RunSpinner(fmt.Sprintf("Enabling %q...", slug), func() (any, error) {
		return client.EnableAddon(cmd.Context(), slug)
	})
	if spinErr != nil {
		return fmt.Errorf("enable addon: %w", spinErr)
	}
	if reason := result.(*api.AddonLoad).LoadError; reason != "" {
		return fmt.Errorf("addon %q is enabled, but it didn't load: %s", slug, strings.TrimSpace(addonLine(reason)))
	}

	fmt.Printf("Addon %q enabled.\n", slug)
	return nil
}

// ─── addon disable ──────────────────────────────────────────────────────────

var addonDisableCmd = &cobra.Command{
	Use:   "disable <slug>",
	Short: "Disable an addon without uninstalling",
	Args:  cobra.ExactArgs(1),
	RunE:  runAddonDisable,
}

func runAddonDisable(cmd *cobra.Command, args []string) error {
	slug := args[0]
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	_, spinErr := tui.RunSpinner(fmt.Sprintf("Disabling %q...", slug), func() (any, error) {
		return nil, client.DisableAddon(cmd.Context(), slug)
	})
	if spinErr != nil {
		return fmt.Errorf("disable addon: %w", spinErr)
	}

	fmt.Printf("Addon %q disabled.\n", slug)
	return nil
}

// ─── addon reload ───────────────────────────────────────────────────────────

var addonReloadCmd = &cobra.Command{
	Use:   "reload",
	Short: "Load every enabled addon again",
	Long: `Loads every enabled addon again. Use it when addons show status
"not_loaded" and you've fixed the cause.

From Shoehorn 0.8.0, enabled addons load on their own when the API starts. On
older versions, run this after an API restart or upgrade.`,
	RunE: runAddonReload,
}

func runAddonReload(cmd *cobra.Command, _ []string) error {
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	result, spinErr := tui.RunSpinner("Reloading addons...", func() (any, error) {
		return client.ReloadAddons(cmd.Context())
	})
	if spinErr != nil {
		return fmt.Errorf("reload addons: %w", spinErr)
	}

	reload := result.(*api.ReloadResult)

	switch ui.DetectMode(Interactive(), NoInteractive(), OutputFormat()) {
	case ui.ModeJSON:
		err = ui.RenderJSON(reload)
	case ui.ModeYAML:
		err = ui.RenderYAML(reload)
	default:
		printReload(reload)
	}
	if err != nil {
		return err
	}
	return reloadFailure(cmd, reload)
}

func printReload(reload *api.ReloadResult) {
	if len(reload.Reloaded) == 0 && len(reload.Failed) == 0 {
		fmt.Println("No enabled addons to reload.")
		return
	}
	for _, slug := range reload.Reloaded {
		fmt.Printf("  %s reloaded.\n", addonLine(slug))
	}
	for _, slug := range slices.Sorted(maps.Keys(reload.Failed)) {
		fmt.Printf("  %s failed: %s\n", addonLine(slug), tui.ErrorStyle.Render(addonLine(reload.Failed[slug])))
	}
}

// reloadFailure is the command's error when an addon didn't load. The server answers 200 for a
// reload that left some of them not running, so a script has only the exit code to go by.
func reloadFailure(cmd *cobra.Command, reload *api.ReloadResult) error {
	if len(reload.Failed) == 0 {
		return nil
	}
	names := make([]string, 0, len(reload.Failed))
	for _, slug := range slices.Sorted(maps.Keys(reload.Failed)) {
		names = append(names, addonLine(slug))
	}
	noun := "addons"
	if total := len(reload.Reloaded) + len(reload.Failed); total == 1 {
		noun = "addon"
	}
	cmd.SilenceUsage = true
	return fmt.Errorf("%d of %d %s didn't load: %s", len(names), len(reload.Reloaded)+len(reload.Failed), noun, strings.Join(names, ", "))
}

// ─── addon logs ─────────────────────────────────────────────────────────────

var addonLogsLimit int

var addonLogsCmd = &cobra.Command{
	Use:   "logs <slug>",
	Short: "Show the newest lines an addon logged",
	Long: `Shows the newest lines an addon logged, oldest first. The API pod that answers
keeps the last 100 of each addon; --limit shows fewer.`,
	Args: cobra.ExactArgs(1),
	RunE: runAddonLogs,
}

func runAddonLogs(cmd *cobra.Command, args []string) error {
	slug := args[0]
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	result, spinErr := tui.RunSpinner("Loading logs...", func() (any, error) {
		return client.GetAddonLogs(cmd.Context(), slug, addonLogsLimit)
	})
	if errors.Is(spinErr, api.ErrAddonNotLoaded) {
		// "No log entries found." would read as an addon that ran and said nothing.
		cmd.SilenceUsage = true
		return fmt.Errorf("addon %q isn't loaded: there is no log to show. See why with: shoehorn addon status %s", slug, slug)
	}
	if spinErr != nil {
		return fmt.Errorf("get addon logs: %w", spinErr)
	}

	entries := result.([]*api.AddonLogEntry)

	mode := ui.DetectMode(Interactive(), NoInteractive(), OutputFormat())
	if mode == ui.ModeJSON {
		return ui.RenderJSON(entries)
	}
	if mode == ui.ModeYAML {
		return ui.RenderYAML(entries)
	}

	if len(entries) == 0 {
		fmt.Println("No log entries found.")
		return nil
	}

	for _, e := range entries {
		levelStr := formatLogLevel(e.Level)
		fmt.Printf("%s  %s  %s%s\n", addonLine(e.Timestamp), levelStr, addonLine(e.Message), logFieldsText(e))
	}
	return nil
}

// logFieldsText is what follows a line's message: its fields as one JSON object, or a note that
// the addon passed fields that couldn't be written. Empty for a line without fields.
func logFieldsText(e *api.AddonLogEntry) string {
	if e.FieldsLeftOut {
		return "  (its fields couldn't be written)"
	}
	if len(e.Fields) == 0 {
		return ""
	}
	fields, err := json.Marshal(e.Fields)
	if err != nil {
		return ""
	}
	return "  " + addonLine(string(fields))
}

// ─── addon browse ───────────────────────────────────────────────────────────

var addonBrowseCmd = &cobra.Command{
	Use:   "browse",
	Short: "Browse available addons in the marketplace",
	Long: `Lists the addons you can install. --retired lists the ones that were taken out of the
marketplace instead, for people who publish addons (marketplace:admin).`,
	RunE: runAddonBrowse,
}

var addonBrowseRetired bool

func runAddonBrowse(cmd *cobra.Command, _ []string) error {
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	result, spinErr := tui.RunSpinner("Loading marketplace...", func() (any, error) {
		if addonBrowseRetired {
			return client.ListRetiredItems(cmd.Context(), "addon")
		}
		return client.ListMarketplaceItems(cmd.Context(), "addon")
	})
	if spinErr != nil {
		return fmt.Errorf("browse addons: %w", spinErr)
	}

	items := result.([]*api.MarketplaceItem)

	mode := ui.DetectMode(Interactive(), NoInteractive(), OutputFormat())
	if mode == ui.ModeJSON {
		return ui.RenderJSON(items)
	}
	if mode == ui.ModeYAML {
		return ui.RenderYAML(items)
	}

	if len(items) == 0 {
		if addonBrowseRetired {
			fmt.Println("No retired addons.")
			return nil
		}
		fmt.Println("No addons available in the marketplace.")
		return nil
	}

	colNames := []string{"Slug", "Name", "Version", "Category", "Tier"}
	rows := make([][]string, len(items))
	for i, item := range items {
		rows[i] = []string{addonLine(item.Slug), addonLine(item.Name), addonLine(item.Version), addonLine(item.Category), addonLine(item.Tier)}
	}

	if mode == ui.ModeInteractive {
		title := "Available Addons"
		if addonBrowseRetired {
			title = "Retired Addons"
		}
		tuiCols := []table.Column{
			{Title: "Slug", Width: 24},
			{Title: "Name", Width: 28},
			{Title: "Version", Width: 10},
			{Title: "Category", Width: 16},
			{Title: "Tier", Width: 10},
		}
		tuiRows := make([]table.Row, len(rows))
		for i, r := range rows {
			tuiRows[i] = table.Row(r)
		}
		_, err = tui.RunTable(tui.TableConfig{
			Title:   fmt.Sprintf("%s (%d)", title, len(items)),
			Columns: tuiCols,
			Rows:    tuiRows,
		})
		return err
	}

	ui.RenderTable(colNames, rows)
	return nil
}

// ─── Registration ───────────────────────────────────────────────────────────

func init() {
	addonLogsCmd.Flags().IntVar(&addonLogsLimit, "limit", 100, "how many of the newest lines to show, 100 at most")

	addonBrowseCmd.Flags().BoolVar(&addonBrowseRetired, "retired", false, "list the retired addons instead")

	addonCmd.AddCommand(addonListCmd)
	addonCmd.AddCommand(addonStatusCmd)
	addonCmd.AddCommand(addonInstallCmd)
	addonCmd.AddCommand(addonUninstallCmd)
	addonCmd.AddCommand(addonEnableCmd)
	addonCmd.AddCommand(addonDisableCmd)
	addonCmd.AddCommand(addonReloadCmd)
	addonCmd.AddCommand(addonLogsCmd)
	addonCmd.AddCommand(addonBrowseCmd)

	rootCmd.AddCommand(addonCmd)
}

// ─── Helpers ────────────────────────────────────────────────────────────────

func formatLogLevel(level string) string {
	switch strings.ToLower(level) {
	case "error":
		return tui.ErrorStyle.Render("ERR")
	case "warn":
		return tui.WarnStyle.Render("WRN")
	case "info":
		return tui.SuccessStyle.Render("INF")
	case "debug":
		return tui.MutedStyle.Render("DBG")
	default:
		return addonLine(level)
	}
}
