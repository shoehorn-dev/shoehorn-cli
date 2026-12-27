package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// ─── addon config ───────────────────────────────────────────────────────────
// Pushes addon config from the command line. Until now this was only
// possible through the admin UI; scripting an addon's setup (CI, infra as
// code, a fresh environment) meant clicking through forms by hand.

var (
	addonConfigSet  []string
	addonConfigFile string
)

// errConfigHidden is what a token without marketplace write gets: from Shoehorn 0.8.0 an addon's
// config goes only to people who manage addons, and the installation comes back without it.
var errConfigHidden = errors.New("this token can't read the addon's config: that needs the marketplace:write scope")

// installedConfig reads the addon's current config, or errConfigHidden when the server left it
// out. Servers before 0.8.0 always send the field.
func installedConfig(cmd *cobra.Command, client *api.Client, slug, spinner string) (json.RawMessage, error) {
	result, spinErr := tui.RunSpinner(spinner, func() (any, error) {
		return client.GetAddonInstallation(cmd.Context(), slug)
	})
	if spinErr != nil {
		return nil, fmt.Errorf("get addon config: %w", spinErr)
	}
	inst := result.(*api.InstallationDetail)
	if len(inst.Config) == 0 {
		return nil, errConfigHidden
	}
	return inst.Config, nil
}

var addonConfigCmd = &cobra.Command{
	Use:   "config <slug>",
	Short: "View or update an addon's configuration",
	Long: `View or update an addon's non-secret configuration.

With no flags, prints the addon's current config.
With --set or --file, merges the given keys into the current config and
pushes the result -- existing keys not mentioned are left untouched.
Use "shoehorn addon secret" for credentials and other secret values.

Examples:
  # View current config
  shoehorn addon config jira-sync

  # Set one or more keys
  shoehorn addon config jira-sync --set jira_base_url=https://acme.atlassian.net --set jira_project=PROJ

  # Set keys from a JSON file
  shoehorn addon config jira-sync --file config.json`,
	Args: cobra.ExactArgs(1),
	RunE: runAddonConfig,
}

func runAddonConfig(cmd *cobra.Command, args []string) error {
	slug := args[0]
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	if len(addonConfigSet) == 0 && addonConfigFile == "" {
		return showAddonConfig(cmd, client, slug)
	}
	return pushAddonConfig(cmd, client, slug)
}

func showAddonConfig(cmd *cobra.Command, client *api.Client, slug string) error {
	current, err := installedConfig(cmd, client, slug, "Loading config...")
	if err != nil {
		return err
	}

	var config map[string]any
	if err := json.Unmarshal(current, &config); err != nil {
		return fmt.Errorf("parse current config: %w", err)
	}

	mode := ui.DetectMode(Interactive(), NoInteractive(), OutputFormat())
	if mode == ui.ModeYAML {
		return ui.RenderYAML(config)
	}
	return ui.RenderJSON(config)
}

func pushAddonConfig(cmd *cobra.Command, client *api.Client, slug string) error {
	// The PUT replaces the whole config, so a merge needs the current one first.
	current, err := installedConfig(cmd, client, slug, "Loading current config...")
	if err != nil {
		return err
	}

	merged := map[string]any{}
	if err := json.Unmarshal(current, &merged); err != nil {
		return fmt.Errorf("parse current config: %w", err)
	}
	if merged == nil { // a stored JSON null
		merged = map[string]any{}
	}

	if addonConfigFile != "" {
		data, err := os.ReadFile(addonConfigFile)
		if err != nil {
			return fmt.Errorf("read %s: %w", addonConfigFile, err)
		}
		var fromFile map[string]any
		if err := json.Unmarshal(data, &fromFile); err != nil {
			return fmt.Errorf("parse %s: %w", addonConfigFile, err)
		}
		for k, v := range fromFile {
			merged[k] = v
		}
	}

	for _, kv := range addonConfigSet {
		key, value, ok := strings.Cut(kv, "=")
		if !ok {
			return fmt.Errorf("invalid --set value %q, expected key=value", kv)
		}
		merged[key] = value
	}

	mergedJSON, err := json.Marshal(merged)
	if err != nil {
		return fmt.Errorf("marshal merged config: %w", err)
	}

	result, spinErr := tui.RunSpinner("Updating config...", func() (any, error) {
		return client.UpdateAddonConfig(cmd.Context(), slug, mergedJSON)
	})
	var apiErr *api.APIError
	if errors.As(spinErr, &apiErr) && apiErr.Code == "SECRET_IN_CONFIG" {
		return fmt.Errorf("%s Set each one with: shoehorn addon secret set %s <key>", apiErr.Message, slug)
	}
	if spinErr != nil {
		return fmt.Errorf("update addon config: %w", spinErr)
	}
	if reason := result.(*api.AddonLoad).LoadError; reason != "" {
		return fmt.Errorf("the config of addon %q is saved, but the addon didn't load with it: %s", slug, strings.TrimSpace(addonLine(reason)))
	}

	fmt.Printf("Addon %q config updated.\n", slug)
	return nil
}

// ─── addon secret ───────────────────────────────────────────────────────────

var addonSecretCmd = &cobra.Command{
	Use:   "secret",
	Short: "Manage an addon's secret values",
	Long:  `Set, list, or delete an addon's secret values (API tokens, credentials). Secret values are never returned once set -- only their key names can be listed.`,
}

var addonSecretSetCmd = &cobra.Command{
	Use:   "set <slug> <key> [value]",
	Short: "Set or update one secret value",
	Long: `Set or update one secret value.

Leave the value out, or give "-", and it is read from standard input: typed
unseen at a terminal, or piped in. A value given as an argument stays in your
shell history, and other users of the machine can see it while the command runs.

Examples:
  # Type it at the prompt
  shoehorn addon secret set jira-sync jira_api_token

  # Pipe it in, as in CI
  printf '%s' "$JIRA_API_TOKEN" | shoehorn addon secret set jira-sync jira_api_token

  # Read it from a file
  shoehorn addon secret set jira-sync jira_api_token < token.txt`,
	Args: cobra.RangeArgs(2, 3),
	RunE: runAddonSecretSet,
}

// maxSecretInput is the largest secret value read from standard input.
const maxSecretInput = 64 << 10

// secretStdin is where addon secret set reads a value that isn't on the command line, and
// whether that is a terminal. Tests replace it.
var secretStdin = func() (io.Reader, bool) {
	return os.Stdin, term.IsTerminal(int(os.Stdin.Fd()))
}

// secretPrompt asks for a value at the terminal and reads it without showing it. Tests replace it.
var secretPrompt = func(key string) (string, error) {
	fmt.Fprintf(os.Stderr, "Value for %s: ", key)
	typed, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", fmt.Errorf("read the value: %w", err)
	}
	return string(typed), nil
}

// secretValue is the value to store: the third argument, or what standard input holds when
// there is none or it is "-".
func secretValue(args []string, key string) (string, error) {
	if len(args) == 3 && args[2] != "-" {
		return args[2], nil
	}
	in, terminal := secretStdin()
	var value string
	var err error
	switch {
	case !terminal:
		value, err = secretFromPipe(in)
	case NoInteractive():
		return "", errors.New("no value to store: pipe it in, or leave out --no-interactive to type it")
	default:
		value, err = secretPrompt(key)
	}
	if err != nil {
		return "", err
	}
	if value == "" {
		return "", errors.New("the value is empty, so nothing was stored")
	}
	return value, nil
}

// secretFromPipe reads a piped value and drops the line ending that echo or an editor adds.
// A value over the limit is an error: storing the first part of a key would look like success.
func secretFromPipe(in io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(in, maxSecretInput+1))
	if err != nil {
		return "", fmt.Errorf("read the value from standard input: %w", err)
	}
	if len(data) > maxSecretInput {
		return "", fmt.Errorf("the value on standard input is larger than %d KB, so nothing was stored", maxSecretInput>>10)
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}

func runAddonSecretSet(cmd *cobra.Command, args []string) error {
	slug, key := args[0], args[1]
	value, err := secretValue(args, key)
	if err != nil {
		return err
	}
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	_, spinErr := tui.RunSpinner(fmt.Sprintf("Setting secret %q...", key), func() (any, error) {
		return nil, client.SetAddonSecret(cmd.Context(), slug, key, value)
	})
	if spinErr != nil {
		return fmt.Errorf("set addon secret: %w", spinErr)
	}

	fmt.Printf("Secret %q set for addon %q.\n", key, slug)
	return nil
}

var addonSecretListCmd = &cobra.Command{
	Use:   "list <slug>",
	Short: "List an addon's secret key names (not values)",
	Args:  cobra.ExactArgs(1),
	RunE:  runAddonSecretList,
}

func runAddonSecretList(cmd *cobra.Command, args []string) error {
	slug := args[0]
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	result, spinErr := tui.RunSpinner("Loading secret keys...", func() (any, error) {
		return client.ListAddonSecretKeys(cmd.Context(), slug)
	})
	if spinErr != nil {
		return fmt.Errorf("list addon secrets: %w", spinErr)
	}
	keys := result.([]string)

	mode := ui.DetectMode(Interactive(), NoInteractive(), OutputFormat())
	if mode == ui.ModeJSON {
		return ui.RenderJSON(keys)
	}
	if mode == ui.ModeYAML {
		return ui.RenderYAML(keys)
	}

	if len(keys) == 0 {
		fmt.Println("No secrets set for this addon.")
		return nil
	}
	for _, k := range keys {
		fmt.Println(k)
	}
	return nil
}

var addonSecretDeleteCmd = &cobra.Command{
	Use:   "delete <slug> <key>",
	Short: "Delete one secret value",
	Args:  cobra.ExactArgs(2),
	RunE:  runAddonSecretDelete,
}

func runAddonSecretDelete(cmd *cobra.Command, args []string) error {
	slug, key := args[0], args[1]
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}

	_, spinErr := tui.RunSpinner(fmt.Sprintf("Deleting secret %q...", key), func() (any, error) {
		return nil, client.DeleteAddonSecret(cmd.Context(), slug, key)
	})
	if spinErr != nil {
		return fmt.Errorf("delete addon secret: %w", spinErr)
	}

	fmt.Printf("Secret %q deleted for addon %q.\n", key, slug)
	return nil
}

// ─── Registration ───────────────────────────────────────────────────────────

func init() {
	addonConfigCmd.Flags().StringArrayVar(&addonConfigSet, "set", nil, "set a config key (key=value), repeatable")
	addonConfigCmd.Flags().StringVar(&addonConfigFile, "file", "", "merge config keys from a JSON file")

	addonSecretCmd.AddCommand(addonSecretSetCmd)
	addonSecretCmd.AddCommand(addonSecretListCmd)
	addonSecretCmd.AddCommand(addonSecretDeleteCmd)

	addonCmd.AddCommand(addonConfigCmd)
	addonCmd.AddCommand(addonSecretCmd)
}
