package commands

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/addon"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var (
	addonPublishDir    string
	addonPublishAccept []string
)

// publishPromptInput is where addon publish reads a yes or no when a new version adds
// permissions, and addon install before it installs. Nil means there is nobody to ask: no terminal, or --no-interactive. Tests
// replace it.
var publishPromptInput = func() io.Reader {
	if NoInteractive() || !term.IsTerminal(int(os.Stdin.Fd())) {
		return nil
	}
	return os.Stdin
}

var addonPublishCmd = &cobra.Command{
	Use:   "publish",
	Short: "Publish addon to the marketplace",
	Long: `Publish an addon to your Shoehorn instance's marketplace.

Reads manifest.json and dist/addon.js and publishes them together. When the new version asks
for permissions the published one doesn't have, the CLI lists them and asks before it
publishes. Without a terminal, as in CI, name them with --accept-permissions.

The SDK preview doesn't load addon UI, so dist/frontend.js isn't uploaded. Shoehorn servers
older than 0.8.0 still get it.

Examples:
  # Publish from the current directory
  shoehorn addon publish

  # Publish from a specific directory
  shoehorn addon publish --dir ./addons/jira-sync

  # Accept the permissions a new version adds, in CI
  shoehorn addon publish --accept-permissions 'entities:write,https://api.example.com/*'`,
	RunE: runAddonPublish,
}

func runAddonPublish(cmd *cobra.Command, _ []string) error {
	dir := addonPublishDir
	if dir == "" {
		dir = "."
	}

	// Everything is read and size-checked before anything is sent (S7).
	manifestData, err := readAddonFile(filepath.Join(dir, "manifest.json"), "manifest.json")
	if err != nil {
		return err
	}
	if manifestData == nil {
		return fmt.Errorf("no manifest.json found in %s", dir)
	}
	var manifest map[string]any
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		return fmt.Errorf("invalid manifest.json: %w", err)
	}
	backend, err := readAddonFile(filepath.Join(dir, "dist", "addon.js"), "bundle backend")
	if err != nil {
		return err
	}
	frontend, err := readAddonFile(filepath.Join(dir, "dist", "frontend.js"), "bundle frontend")
	if err != nil {
		return err
	}

	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	res, err := publishWithConsent(cmd, client, manifestData, backend)
	if errors.Is(err, api.ErrPublishEndpointMissing) {
		return publishInTwoSteps(cmd, client, manifest, backend, frontend)
	}
	var problems *api.ManifestProblemsError
	if errors.As(err, &problems) {
		cmd.SilenceUsage = true
		return errors.New("not published: " + printManifestProblems(cmd.ErrOrStderr(), problems))
	}
	if err != nil {
		return fmt.Errorf("publish addon: %w", err)
	}
	switch ui.DetectMode(Interactive(), NoInteractive(), OutputFormat()) {
	case ui.ModeJSON:
		err = ui.RenderJSON(res)
	case ui.ModeYAML:
		err = ui.RenderYAML(res)
	default:
		printPublishResult(cmd.OutOrStdout(), res)
		if frontend != nil {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "dist/frontend.js wasn't uploaded: the SDK preview doesn't load addon UI.")
		}
	}
	if err != nil {
		return err
	}
	// The version is stored either way. One that didn't load isn't running, so a pipeline has to
	// stop here, as it does for install, enable and config --set.
	if res.LoadError != "" {
		cmd.SilenceUsage = true
		return fmt.Errorf("addon %q is published, but it didn't load: %s", res.Slug, addonLine(res.LoadError))
	}
	return nil
}

// readAddonFile reads one file of the addon project, refusing it when it is over the size
// limit. A missing file returns nil.
func readAddonFile(path, label string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat %s: %w", label, err)
	}
	if info.Size() > addon.MaxBundleSize {
		return nil, fmt.Errorf("%s (%s) exceeds maximum size of %d bytes (2MB)", label, path, addon.MaxBundleSize)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", label, err)
	}
	return data, nil
}

// publishWithConsent publishes once with the permissions named on the command line. When the
// server answers that the version adds others, it shows them and asks; yes publishes again
// with each one named.
func publishWithConsent(cmd *cobra.Command, client *api.Client, manifest, backend []byte) (*api.AddonPublishResult, error) {
	res, err := runPublish(cmd, client, manifest, backend, addonPublishAccept)
	var added *api.PermissionsAddedError
	if !errors.As(err, &added) {
		return res, err
	}
	ok, err := confirmAddedPermissions(cmd.ErrOrStderr(), added.Added)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("not published: the new permissions weren't accepted")
	}
	return runPublish(cmd, client, manifest, backend, added.Added)
}

func runPublish(cmd *cobra.Command, client *api.Client, manifest, backend []byte, accept []string) (*api.AddonPublishResult, error) {
	result, err := tui.RunSpinner("Publishing...", func() (any, error) {
		return client.PublishAddon(cmd.Context(), manifest, backend, accept)
	})
	if err != nil {
		return nil, err
	}
	return result.(*api.AddonPublishResult), nil
}

// confirmAddedPermissions asks whether to publish with the permissions a version adds. With
// nobody to ask, it returns an error that names them and the flag that accepts them.
func confirmAddedPermissions(w io.Writer, added []string) (bool, error) {
	shown := make([]string, len(added))
	for i, p := range added {
		shown[i] = addonLine(p)
	}
	reader := publishPromptInput()
	if reader == nil {
		return false, fmt.Errorf("this version asks for permissions the published one doesn't have: %s. "+
			"To publish it, run again with --accept-permissions '%s'",
			strings.Join(shown, ", "), acceptValue(shown))
	}
	if _, err := fmt.Fprintln(w, "This version asks for permissions the published one doesn't have:"); err != nil {
		return false, fmt.Errorf("write prompt: %w", err)
	}
	for _, line := range permissionLines(added) {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return false, fmt.Errorf("write prompt: %w", err)
		}
	}
	return tui.Confirm("Publish it with these permissions?", false, reader)
}

// permissionLines lists permissions, one a line, and says what the name of one doesn't.
func permissionLines(permissions []string) []string {
	lines := make([]string, len(permissions))
	for i, p := range permissions {
		lines[i] = "  - " + addonLine(p)
		if p == "docs:write" {
			lines[i] += " (write documents that everyone who can sign in can read)"
		}
		if strings.HasPrefix(p, "read:") {
			lines[i] += " (a question people and AI agents can ask it)"
		}
	}
	return lines
}

// acceptValue is what --accept-permissions reads back as permissions. The flag splits on commas, so
// a permission that has one is quoted.
func acceptValue(permissions []string) string {
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write(permissions) // a strings.Builder never fails
	w.Flush()
	return strings.TrimSuffix(b.String(), "\n")
}

func printPublishResult(w io.Writer, res *api.AddonPublishResult) {
	action := "updated"
	if res.Created {
		action = "published"
	}
	lines := []string{
		fmt.Sprintf("Addon %q %s (version %s).", res.Slug, action, res.Version),
		"  Name: " + addonLine(res.Name),
	}
	if len(res.AddedPermissions) > 0 {
		heading := "  New permissions:"
		if res.Created {
			heading = "  It may use:"
		}
		lines = append(lines, heading)
		for _, line := range permissionLines(res.AddedPermissions) {
			lines = append(lines, "  "+line)
		}
	}
	if res.Created && res.Installed {
		lines = append(lines, "  Installed for your tenant.")
	}
	switch {
	case res.Loaded:
		lines = append(lines, "  Running this version.")
	case res.LoadError != "":
		lines = append(lines, "  It didn't load: "+addonLine(res.LoadError))
	}
	if res.Retired {
		lines = append(lines, "  Still retired: nobody can install it. Bring it back with: shoehorn addon restore "+res.Slug)
	}
	for _, l := range res.LimitsLowered {
		lines = append(lines, "  Lowered limit, "+addonLine(l))
	}
	for _, l := range lines {
		_, _ = fmt.Fprintln(w, l) // terminal output; nothing to do if stdout is gone
	}
}

func runUpload(cmd *cobra.Command, client *api.Client, slug string, bundles map[string][]byte) (*api.BundleUploadResult, error) {
	result, err := tui.RunSpinner("Uploading bundles...", func() (any, error) {
		return client.UploadAddonBundle(cmd.Context(), slug, bundles)
	})
	if err != nil {
		return nil, fmt.Errorf("upload bundles: %w", err)
	}
	upload := result.(*api.BundleUploadResult)
	for name, size := range upload.Uploaded {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  Bundle %s: %d bytes uploaded\n", name, size)
	}
	return upload, nil
}

// publishInTwoSteps publishes to an API older than 0.8.0, which has no publish endpoint: the
// manifest first, then the bundles.
func publishInTwoSteps(cmd *cobra.Command, client *api.Client, manifest map[string]any, backend, frontend []byte) error {
	result, spinErr := tui.RunSpinner("Publishing manifest...", func() (any, error) {
		return client.PublishAddonManifest(cmd.Context(), manifest)
	})
	if spinErr != nil {
		return fmt.Errorf("publish addon: %w", spinErr)
	}
	pub := result.(*api.PublishResult)

	action := "updated"
	if pub.Created {
		action = "published"
	}
	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(out, "Addon %q %s successfully.\n", pub.Slug, action)
	_, _ = fmt.Fprintf(out, "  Name: %s\n", pub.Name)
	if pub.Installed {
		_, _ = fmt.Fprintln(out, "  Auto-installed for your tenant.")
	}

	bundles := map[string][]byte{}
	if backend != nil {
		bundles["backend"] = backend
	}
	if frontend != nil {
		bundles["frontend"] = frontend
	}
	if len(bundles) == 0 {
		return nil
	}
	if _, err := runUpload(cmd, client, pub.Slug, bundles); err != nil {
		return err
	}

	// On a first-ever publish, the server auto-installs the addon as part of step 1, before
	// any bundle exists, so that install's attempt to load it fails ("no backend bundle
	// uploaded") and the server swallows the failure. Enable retries the load with the bundle
	// in place; it is idempotent and cheap.
	if pub.Created {
		if _, enableErr := tui.RunSpinner("Loading addon into the runtime...", func() (any, error) {
			return client.EnableAddon(cmd.Context(), pub.Slug)
		}); enableErr != nil {
			return fmt.Errorf("load addon after bundle upload: %w", enableErr)
		}
	}
	return nil
}

func init() {
	addonPublishCmd.Flags().StringVarP(&addonPublishDir, "dir", "d", "", "addon project directory (default: current directory)")
	addonPublishCmd.Flags().StringSliceVar(&addonPublishAccept, "accept-permissions", nil,
		"permissions the new version adds that you accept, comma-separated")
	addonCmd.AddCommand(addonPublishCmd)
}
