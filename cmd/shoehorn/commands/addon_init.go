package commands

import (
	"fmt"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/addon"
	"github.com/spf13/cobra"
)

var (
	addonInitTier string
	addonInitSDK  string
)

var addonInitCmd = &cobra.Command{
	Use:   "init <name>",
	Short: "Scaffold a new addon project",
	Long: `Create a new addon project: its manifest, its code with one route and a sync, a test,
the build setup, and guidance for coding assistants (AGENTS.md).

The project installs the Shoehorn SDK from JSR (jsr.io). --sdk installs it from a folder or a
tarball instead, for when you work on the SDK itself.

Examples:
  shoehorn addon init my-addon
  shoehorn addon init my-integration --tier declarative
  shoehorn addon init my-addon --sdk ../shoehorn-sdk`,
	Args: cobra.ExactArgs(1),
	RunE: runAddonInit,
}

func runAddonInit(_ *cobra.Command, args []string) error {
	name := args[0]
	tier := addon.Tier(addonInitTier)

	if err := addon.ValidateSlug(name); err != nil {
		return err
	}

	if !addon.ValidTiers[tier] {
		return fmt.Errorf("invalid tier %q: use declarative or scripted", addonInitTier)
	}

	cfg := addon.ScaffoldConfig{
		Name: name,
		Tier: tier,
		SDK:  addonInitSDK,
	}

	if err := addon.Scaffold(cfg); err != nil {
		return fmt.Errorf("scaffold addon: %w", err)
	}

	fmt.Printf("Addon %q scaffolded in ./%s/\n", name, name)
	fmt.Println()

	switch tier {
	case addon.TierDeclarative:
		fmt.Println("Next steps:")
		fmt.Printf("  1. cd %s\n", name)
		fmt.Println("  2. Edit manifest.json")
		fmt.Println("  3. shoehorn addon publish")
	case addon.TierScripted:
		fmt.Println("Next steps:")
		fmt.Printf("  1. cd %s\n", name)
		fmt.Println("  2. npm install")
		fmt.Println("  3. npm test")
		fmt.Println("  4. shoehorn addon dev      rebuilds on every change while you edit src/index.ts")
		fmt.Println("  5. shoehorn addon publish")
	}

	return nil
}

func init() {
	addonInitCmd.Flags().StringVar(&addonInitTier, "tier", "scripted",
		"addon tier: declarative or scripted")
	addonInitCmd.Flags().StringVar(&addonInitSDK, "sdk", "",
		"install the SDK from this folder or tarball instead of JSR")
	addonCmd.AddCommand(addonInitCmd)
}
