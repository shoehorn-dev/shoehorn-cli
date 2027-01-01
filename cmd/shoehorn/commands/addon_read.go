package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

var addonReadParams []string

var addonReadCmd = &cobra.Command{
	Use:   "read <slug> [read]",
	Short: "Ask an addon a question, or list what it can be asked",
	Long: `Asks an installed addon one of its reads and prints the answer as JSON. A read is a question the
addon names in its manifest. Without a read, lists the ones there are and their parameters.

The addon runs to answer, with its own credentials. It can't change anything in Shoehorn meanwhile.`,
	Example: `  shoehorn addon read gitlab-crawler
  shoehorn addon read gitlab-crawler open-merge-requests --param project=12`,
	Args: cobra.RangeArgs(1, 2),
	RunE: runAddonRead,
}

func runAddonRead(cmd *cobra.Command, args []string) error {
	params, err := readParams(addonReadParams)
	if err != nil {
		return err
	}
	if len(args) == 1 && len(params) > 0 {
		return errors.New("--param goes with a read. Name the read too: shoehorn addon read <slug> <read>")
	}
	client, err := api.NewClientFromConfig(api.WithLogger(Logger))
	if err != nil {
		return err
	}
	if len(args) == 1 {
		return listAddonReads(cmd, client, args[0])
	}

	result, spinErr := tui.RunSpinner("Asking the addon...", func() (any, error) {
		return client.AskAddon(cmd.Context(), args[0], args[1], params)
	})
	if spinErr != nil {
		return noAnswerError(args[0], addonRunsError(spinErr))
	}
	answer := result.(json.RawMessage)
	if ui.DetectMode(Interactive(), NoInteractive(), OutputFormat()) == ui.ModeYAML {
		return printYAML(answer)
	}
	return printJSON(answer)
}

// noAnswerError adds why the addon gave no answer, and where its failures are written. What it threw
// is only there.
func noAnswerError(slug string, err error) error {
	var apiErr *api.APIError
	switch {
	case !errors.As(err, &apiErr) || apiErr.Reason == "":
		return err
	case apiErr.Reason == "internal": // Shoehorn's own, which its message says
		return fmt.Errorf("%w (%s)", err, apiErr.Reason)
	}
	return fmt.Errorf("%w (%s). The addon's log has more: shoehorn addon logs %s", err, apiErr.Reason, slug)
}

func listAddonReads(cmd *cobra.Command, client *api.Client, slug string) error {
	result, err := tui.RunSpinner("Loading reads...", func() (any, error) {
		return client.ListAddonReads(cmd.Context(), slug)
	})
	if err != nil {
		return err
	}
	reads := result.([]api.AddonRead)
	if mode := ui.DetectMode(Interactive(), NoInteractive(), OutputFormat()); mode == ui.ModeJSON || mode == ui.ModeYAML {
		listed, err := json.Marshal(reads)
		if err != nil {
			return err
		}
		if mode == ui.ModeYAML {
			return printYAML(listed)
		}
		return printJSON(listed)
	}
	if len(reads) == 0 {
		fmt.Printf("%q has no reads: it can't be asked anything.\n", slug)
		return nil
	}
	rows := make([][]string, len(reads))
	for i, read := range reads {
		params := make([]string, len(read.Params))
		for j, p := range read.Params {
			params[j] = p.Name
			if p.Required {
				params[j] += " (required)"
			}
		}
		takes := "-"
		if len(params) > 0 {
			takes = strings.Join(params, ", ")
		}
		rows[i] = []string{addonLine(read.Name), addonLine(takes), addonLine(read.Description)}
	}
	ui.RenderTable([]string{"Read", "Parameters", "Description"}, rows)
	return nil
}

// readParams turns name=value arguments into the parameters of a read.
func readParams(pairs []string) (map[string]string, error) {
	params := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		name, value, found := strings.Cut(pair, "=")
		switch _, twice := params[name]; {
		case !found:
			return nil, fmt.Errorf("--param %q: write it as name=value", pair)
		case name == "":
			return nil, fmt.Errorf("--param %q: a parameter needs a name", pair)
		case twice:
			return nil, fmt.Errorf("--param %s is given more than once", name)
		}
		params[name] = value
	}
	return params, nil
}

func printJSON(raw json.RawMessage) error {
	text, err := printableJSON(raw)
	if err != nil {
		return err
	}
	fmt.Println(text)
	return nil
}

func printYAML(raw json.RawMessage) error {
	text, err := printableYAML(raw)
	if err != nil {
		return err
	}
	fmt.Print(text)
	return nil
}

// printableYAML is JSON as YAML: the names in the same order, each number as it was written, and what
// addonLine drops escaped as in printableJSON.
func printableYAML(raw json.RawMessage) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	doc, err := yamlNode(decoder)
	if err != nil {
		return "", fmt.Errorf("read the addon's answer: %w", err)
	}
	var b strings.Builder
	encoder := yaml.NewEncoder(&b)
	encoder.SetIndent(2)
	if err := errors.Join(encoder.Encode(doc), encoder.Close()); err != nil {
		return "", fmt.Errorf("write YAML: %w", err)
	}
	var out strings.Builder
	for _, r := range b.String() {
		if addonLine(string(r)) == "" { // the library leaves some of these as they are
			fmt.Fprintf(&out, `\U%08x`, r)
			continue
		}
		out.WriteRune(r)
	}
	return out.String(), nil
}

// yamlNode is the next JSON value. An object's names and values follow each other in both.
func yamlNode(decoder *json.Decoder) (*yaml.Node, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch v := token.(type) {
	case json.Delim:
		node := &yaml.Node{Kind: yaml.SequenceNode}
		if v == '{' {
			node.Kind = yaml.MappingNode
		}
		for decoder.More() {
			item, err := yamlNode(decoder)
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, item)
		}
		_, err := decoder.Token() // the closing bracket
		return node, err
	case json.Number:
		return &yaml.Node{Kind: yaml.ScalarNode, Value: v.String()}, nil
	case string:
		if needsEscapes(v) {
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: v}, nil
		}
	}
	node := &yaml.Node{}
	return node, node.Encode(token) // knows the words that need quotes, such as no
}

// needsEscapes reports whether text can only be written in double quotes, the one place YAML has escapes.
// The library can't read its own block of text that starts with white space, and writes << as a command.
func needsEscapes(text string) bool {
	return text == "<<" || strings.Contains(text, "\n") && strings.TrimSpace(text[:1]) == "" ||
		strings.ContainsFunc(text, func(r rune) bool { return r != '\n' && addonLine(string(r)) != string(r) })
}

// printableJSON is an addon's answer as indented JSON. What addonLine drops is escaped here, so the text
// can't steer a terminal and is still the same JSON.
func printableJSON(answer json.RawMessage) (string, error) {
	var indented bytes.Buffer
	if err := json.Indent(&indented, answer, "", "  "); err != nil {
		return "", fmt.Errorf("read the addon's answer: %w", err)
	}
	var b strings.Builder
	for _, r := range indented.String() {
		if addonLine(string(r)) != "" {
			b.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&b, `\u%04x`, unit)
		}
	}
	return b.String(), nil
}

func init() {
	addonReadCmd.Flags().StringArrayVar(&addonReadParams, "param", nil, "a parameter of the read (name=value), repeatable")
	addonCmd.AddCommand(addonReadCmd)
}
