package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
)

var addonValidateDir string

var addonValidateCmd = &cobra.Command{
	Use:   "validate",
	Short: "Check an addon as publishing would, without storing it",
	Long: `Check an addon against your Shoehorn instance without publishing it.

Sends manifest.json, and dist/addon.js when it is built, and prints what publishing would
answer: every problem in the manifest, the permissions a new version adds, the limits this
Shoehorn lowers. Nothing is stored and nothing is loaded.

It exits 1 when publishing would be refused, so it can gate a pipeline. Needs Shoehorn 0.8.0
and the permission publishing needs.

Examples:
  # Check the addon in the current directory
  shoehorn addon validate

  # Check the manifest before the code is built
  shoehorn addon validate --dir ./addons/jira-sync`,
	RunE: runAddonValidate,
}

func runAddonValidate(cmd *cobra.Command, _ []string) error {
	dir := addonValidateDir
	if dir == "" {
		dir = "."
	}
	manifest, err := readAddonFile(filepath.Join(dir, "manifest.json"), "manifest.json")
	if err != nil {
		return err
	}
	if manifest == nil {
		return fmt.Errorf("no manifest.json found in %s", dir)
	}
	if !json.Valid(manifest) {
		return errors.New("manifest.json isn't valid JSON")
	}
	backend, err := readAddonFile(filepath.Join(dir, "dist", "addon.js"), "bundle backend")
	if err != nil {
		return err
	}
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}
	// From here on a failure is about the addon, not about how the command was called.
	cmd.SilenceUsage = true

	res, err := askValidate(cmd, client, manifest, backend, nil)
	var added *api.PermissionsAddedError
	if errors.As(err, &added) {
		// Publishing would stop here and ask. Ask the server again with them accepted, for the
		// rest of the answer.
		res, err = askValidate(cmd, client, manifest, backend, added.Added)
	}
	if err != nil {
		return validateRefusal(cmd.ErrOrStderr(), err, backend != nil)
	}
	switch ui.DetectMode(Interactive(), NoInteractive(), OutputFormat()) {
	case ui.ModeJSON:
		return ui.RenderJSON(res)
	case ui.ModeYAML:
		return ui.RenderYAML(res)
	}
	printValidateResult(cmd.OutOrStdout(), res, added)
	return nil
}

func askValidate(cmd *cobra.Command, client *api.Client, manifest, backend []byte, accept []string) (*api.AddonValidateResult, error) {
	result, err := tui.RunSpinner("Checking...", func() (any, error) {
		return client.ValidateAddon(cmd.Context(), manifest, backend, accept)
	})
	if err != nil {
		return nil, err
	}
	return result.(*api.AddonValidateResult), nil
}

// validateRefusal turns what the server refused into the command's error, after printing a
// manifest's problems one per line.
func validateRefusal(w io.Writer, err error, sentBackend bool) error {
	var problems *api.ManifestProblemsError
	if errors.As(err, &problems) {
		return errors.New(printManifestProblems(w, problems))
	}
	if errors.Is(err, api.ErrValidateEndpointMissing) {
		return errors.New("this Shoehorn can't check an addon without publishing it. That came with Shoehorn 0.8.0")
	}
	var apiErr *api.APIError
	if errors.As(err, &apiErr) && apiErr.Code == "BACKEND_REQUIRED" && !sentBackend {
		// The server checks for code last, so the manifest passed everything before it.
		return errors.New("manifest.json is fine, but there is no dist/addon.js and no code is published yet. " +
			"Build the addon (shoehorn addon build) and run this again")
	}
	return fmt.Errorf("validate addon: %w", err)
}

// printManifestProblems lists a refused manifest's problems, one per line, and returns the
// sentence that counts them. The count is all of them: the server lists the first 50.
func printManifestProblems(w io.Writer, refused *api.ManifestProblemsError) string {
	summary := refused.Summary()
	_, _ = fmt.Fprintln(w, summary+":") // terminal output; nothing to do if stderr is gone
	for _, problem := range refused.Problems {
		_, _ = fmt.Fprintln(w, "  - "+addonLine(problem))
	}
	if more := refused.Total() - len(refused.Problems); more > 0 {
		_, _ = fmt.Fprintf(w, "  and %d more\n", more)
	}
	return summary
}

func printValidateResult(w io.Writer, res *api.AddonValidateResult, toAccept *api.PermissionsAddedError) {
	what := "would replace the published version"
	if res.Created {
		what = "would be a new addon"
	}
	lines := []string{fmt.Sprintf("Ready to publish: %q %s %s.", res.Slug, res.Version, what)}
	if toAccept != nil {
		lines = append(lines, "Publishing asks you to accept these permissions:")
		lines = append(lines, permissionLines(toAccept.Added)...)
		shown := make([]string, len(toAccept.Added))
		for i, permission := range toAccept.Added {
			shown[i] = addonLine(permission)
		}
		lines = append(lines, fmt.Sprintf("In a pipeline, publish with --accept-permissions '%s'.", acceptValue(shown)))
	}
	for _, limit := range res.LimitsLowered {
		lines = append(lines, "  Lowered limit, "+addonLine(limit))
	}
	lines = append(lines, "Nothing was stored.")
	for _, line := range lines {
		_, _ = fmt.Fprintln(w, line) // terminal output; nothing to do if stdout is gone
	}
}

func init() {
	addonValidateCmd.Flags().StringVarP(&addonValidateDir, "dir", "d", "", "addon project directory (default: current directory)")
	addonCmd.AddCommand(addonValidateCmd)
}
