package commands

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/manifest"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
)

var diffFile string

var diffCmd = &cobra.Command{
	Use:   "diff -f <file|directory>",
	Short: "Show what apply would change",
	Long: `Compare local manifest files against remote state and show differences.
No changes are made -- this is a read-only preview of what "shoehorn apply" would do.

Examples:
  shoehorn diff -f service.yaml
  shoehorn diff -f catalog/
  shoehorn diff -f service.yaml -o json`,
	RunE: runDiff,
}

func init() {
	diffCmd.Flags().StringVarP(&diffFile, "file", "f", "", "manifest file or directory")
	diffCmd.MarkFlagRequired("file")
	rootCmd.AddCommand(diffCmd)
}

// diffEntry describes one resource's diff result.
type diffEntry struct {
	ServiceID string   `json:"service_id"`
	Name      string   `json:"name"`
	Action    string   `json:"action"` // "create", "update", "unchanged"
	Changes   []string `json:"changes,omitempty"`
}

func runDiff(cmd *cobra.Command, _ []string) error {
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	mode := ui.DetectMode(interactive, noInteractive, outputFormat)

	// Collect and parse manifests (reuse apply's file collection logic)
	resources, skipped, err := collectResources(diffFile)
	if err != nil {
		return err
	}

	if len(resources) == 0 {
		return renderNothing(mode, diffFile, skipped)
	}

	// Compare each resource against remote state
	var entries []diffEntry
	for _, r := range resources {
		remote, getErr := client.GetEntity(ctx, r.ServiceID)
		if getErr != nil && !api.IsNotFound(getErr) {
			if api.IsNotAuthenticated(getErr) {
				return fmt.Errorf("authentication failed: %w", getErr)
			}
			return fmt.Errorf("check %s: %w", r.ServiceID, getErr)
		}
		exists := getErr == nil

		if !exists {
			entries = append(entries, diffEntry{
				ServiceID: r.ServiceID,
				Name:      r.Name,
				Action:    "create",
			})
			continue
		}

		changes := diffChanges(r, remote)

		action := "unchanged"
		if len(changes) > 0 {
			action = "update"
		}
		entries = append(entries, diffEntry{
			ServiceID: r.ServiceID,
			Name:      r.Name,
			Action:    action,
			Changes:   changes,
		})
	}

	// Output
	if mode == ui.ModeJSON {
		return ui.RenderJSON(entries)
	}
	if mode == ui.ModeYAML {
		return ui.RenderYAML(entries)
	}

	// Plain text output
	var creates, updates, unchanged int
	for _, e := range entries {
		switch e.Action {
		case "create":
			creates++
			fmt.Fprintf(os.Stdout, "  + %s  %s (%s)\n", e.ServiceID, e.Name, e.Action)
		case "update":
			updates++
			fmt.Fprintf(os.Stdout, "  ~ %s  %s (%s)\n", e.ServiceID, e.Name, e.Action)
			for _, c := range e.Changes {
				fmt.Fprintf(os.Stdout, "      %s\n", c)
			}
		default:
			unchanged++
			fmt.Fprintf(os.Stdout, "  = %s  (unchanged)\n", e.ServiceID)
		}
	}

	fmt.Printf("\n%d to create, %d to update, %d unchanged\n", creates, updates, unchanged)
	return nil
}

// diffChanges lists the fields a manifest would change on the entity as the
// server has it. A field the manifest leaves out is not compared.
func diffChanges(r manifest.Resource, remote *api.EntityDetail) []string {
	var changes []string
	if r.Name != "" && r.Name != remote.Name {
		changes = append(changes, fmt.Sprintf("name: %q -> %q", remote.Name, r.Name))
	}
	if r.Type != "" && r.Type != remote.Type {
		changes = append(changes, fmt.Sprintf("type: %q -> %q", remote.Type, r.Type))
	}
	if r.Description != "" && r.Description != remote.Description {
		changes = append(changes, "description changed")
	}
	if len(r.Tags) > 0 && strings.Join(remote.Tags, ",") != strings.Join(r.Tags, ",") {
		changes = append(changes, "tags changed")
	}
	if r.Tier != "" && !strings.EqualFold(r.Tier, remote.Tier) {
		changes = append(changes, fmt.Sprintf("tier: %q -> %q", remote.Tier, r.Tier))
	}
	if r.Lifecycle != "" && !strings.EqualFold(r.Lifecycle, remote.Lifecycle) {
		changes = append(changes, fmt.Sprintf("lifecycle: %q -> %q", remote.Lifecycle, r.Lifecycle))
	}
	return changes
}

// renderNothing ends apply and diff when there is no manifest: a script gets an empty list. It fails
// when there was something else in the files, because someone meant to apply that.
func renderNothing(mode ui.OutputMode, path string, skipped int) error {
	var err error
	if skipped > 0 {
		err = fmt.Errorf("no manifest in %s", pathName(path))
	}
	switch {
	case mode == ui.ModeJSON:
		return errors.Join(ui.RenderJSON([]struct{}{}), err)
	case mode == ui.ModeYAML:
		return errors.Join(ui.RenderYAML([]struct{}{}), err)
	case err == nil:
		fmt.Println("No resources found in manifest(s)")
	}
	return err
}

func pathName(path string) string {
	if path == "-" {
		return "stdin"
	}
	return path
}

// collectResources reads and parses manifest files from a path (file, directory, or stdin). Documents
// that aren't manifests are skipped: it counts them, and names each on stderr.
func collectResources(path string) (resources []manifest.Resource, skipped int, err error) {
	files, err := manifestFiles(path)
	if err != nil {
		return nil, 0, err
	}
	for _, f := range files {
		content, err := manifest.ReadFile(f)
		if err != nil {
			return nil, 0, err
		}
		parsed, others, err := manifest.Parse(strings.NewReader(content))
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", pathName(f), err)
		}
		for _, doc := range others {
			fmt.Fprintf(os.Stderr, "  skipped %s, document %d: it has no service, so it isn't a manifest\n", pathName(f), doc)
		}
		skipped += len(others)
		resources = append(resources, parsed...)
	}
	return resources, skipped, nil
}

// manifestFiles are the files a path stands for: itself, or every YAML file in the directory.
func manifestFiles(path string) ([]string, error) {
	if path == "-" {
		return []string{path}, nil
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", path, err)
	}

	if !info.IsDir() {
		return []string{path}, nil
	}
	var files []string
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && (strings.HasSuffix(p, ".yaml") || strings.HasSuffix(p, ".yml")) {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk directory: %w", err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no .yaml or .yml files found in %s", path)
	}
	return files, nil
}
