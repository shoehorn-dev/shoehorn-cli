package commands

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/manifest"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
)

var (
	applyFile   string
	applyDryRun bool
)

var applyCmd = &cobra.Command{
	Use:   "apply -f <file|directory>",
	Short: "Create or update entities from manifest files",
	Long: `Apply manifest files to the catalog. Creates new entities or updates existing ones.

Supports single files, stdin, and directories (with -r implicit for directories).
YAML without a service isn't a manifest. It is skipped, and named on stderr.

Examples:
  shoehorn apply -f service.yaml
  shoehorn apply -f catalog/
  shoehorn apply -f service.yaml --dry-run
  cat service.yaml | shoehorn apply -f -`,
	RunE: runApply,
}

func init() {
	applyCmd.Flags().StringVarP(&applyFile, "file", "f", "", "manifest file or directory")
	applyCmd.Flags().BoolVar(&applyDryRun, "dry-run", false, "show what would be applied without making changes")
	applyCmd.MarkFlagRequired("file")
	rootCmd.AddCommand(applyCmd)
}

// applyResult is what became of one manifest, as -o json and yaml print it.
type applyResult struct {
	ServiceID string
	Name      string
	Action    string            // applyCreated, applyUpdated or applyFailed
	Err       *string           // why it failed, or null
	Team      *api.ManifestTeam `json:",omitempty" yaml:",omitempty"`
}

const (
	applyCreated = "created"
	applyUpdated = "updated"
	applyFailed  = "failed"
)

// applyManifest creates the entity, or updates it when it is there.
func applyManifest(ctx context.Context, client *api.Client, r manifest.Resource) (string, *api.ManifestTeam, error) {
	// Only a 404 means that the entity isn't there: a 403 or a lost connection is no reason to create it.
	_, err := client.GetEntity(ctx, r.ServiceID)
	if err != nil && !api.IsNotFound(err) {
		return applyFailed, nil, err
	}
	action, save := applyCreated, func() (*api.ManifestEntityResponse, error) {
		return client.CreateEntityFromManifest(ctx, r.RawYAML)
	}
	if err == nil {
		action, save = applyUpdated, func() (*api.ManifestEntityResponse, error) {
			return client.UpdateEntityFromManifest(ctx, r.ServiceID, r.RawYAML)
		}
	}
	resp, err := save()
	if err != nil {
		return applyFailed, nil, err
	}
	return action, resp.Team, nil
}

// whyFailed is the reason in the API's words. A refused manifest needs nothing else; any other
// failure keeps its status and code, which say where to look.
func whyFailed(err error) string {
	var refused *api.APIError
	if errors.Is(err, api.ErrValidation) && errors.As(err, &refused) && refused.Message != "" {
		return refused.Message
	}
	return err.Error()
}

func runApply(cmd *cobra.Command, _ []string) error {
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	mode := ui.DetectMode(interactive, noInteractive, outputFormat)

	// Collect and parse manifests
	resources, skipped, err := collectResources(applyFile)
	if err != nil {
		return err
	}

	if len(resources) == 0 {
		return renderNothing(mode, applyFile, skipped)
	}

	// Dry run -- just show what would happen
	if applyDryRun {
		fmt.Printf("Dry run: %d resource(s) would be applied:\n\n", len(resources))
		for _, r := range resources {
			fmt.Printf("  %s  %s (%s)\n", r.ServiceID, r.Name, r.Type)
		}
		return nil
	}

	var results []applyResult
	var failed error
	count := map[string]int{}
	for i, r := range resources {
		action, team, err := applyManifest(ctx, client, r)
		result := applyResult{ServiceID: r.ServiceID, Name: r.Name, Action: action, Team: team}
		line := fmt.Sprintf("  [%d/%d] %s %s", i+1, len(resources), action, r.ServiceID)
		if err != nil {
			why := whyFailed(err)
			result.Err = &why
			line += ": " + why
		}
		results = append(results, result)
		count[action]++
		fmt.Fprintln(os.Stderr, line)
		if why := team.Skipped(); why != "" {
			fmt.Fprintf(os.Stderr, "        the team wasn't changed: %s\n", why)
		}
		if api.IsNotAuthenticated(err) {
			failed = fmt.Errorf("authentication failed: %w", err)
			// Every one that is left would fail the same way.
			if left := len(resources) - len(results); left > 0 {
				failed = fmt.Errorf("authentication failed, and %d resource(s) weren't tried: %w", left, err)
			}
			break
		}
	}
	if n := count[applyFailed]; n > 0 && failed == nil {
		failed = fmt.Errorf("%d resource(s) failed to apply", n)
	}

	switch mode {
	case ui.ModeJSON:
		return errors.Join(ui.RenderJSON(results), failed)
	case ui.ModeYAML:
		return errors.Join(ui.RenderYAML(results), failed)
	}

	body := fmt.Sprintf("%s  %d\n%s  %d",
		tui.LabelStyle.Render("Created"), count[applyCreated],
		tui.LabelStyle.Render("Updated"), count[applyUpdated],
	)
	if failed == nil {
		fmt.Println(tui.SuccessBox("Apply Complete", body))
		return nil
	}
	body += fmt.Sprintf("\n%s  %d", tui.LabelStyle.Render("Failed"), count[applyFailed])
	title := "Applied with errors"
	if count[applyFailed] == len(results) {
		title = "Apply failed"
	}
	fmt.Println(tui.ErrorBox(title, body))
	return failed
}
