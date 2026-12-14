package get

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/table"
	"github.com/shoehorn-dev/shoehorn-cli/cmd/shoehorn/commands"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
)

var usersCmd = &cobra.Command{
	Use:   "users",
	Short: "List all users in the directory",
	RunE:  runGetUsers,
}

var userCmd = &cobra.Command{
	Use:   "user <id>",
	Short: "Get details for a specific user",
	Args:  cobra.ExactArgs(1),
	RunE:  runGetUser,
}

func init() {
	GetCmd.AddCommand(usersCmd)
	GetCmd.AddCommand(userCmd)
}

func runGetUsers(cmd *cobra.Command, args []string) error {
	client, err := api.NewClientFromConfig(api.WithLogger(commands.Logger))
	if err != nil {
		return err
	}

	result, spinErr := tui.RunSpinner("Loading users...", func() (any, error) {
		return client.ListUsers(cmd.Context())
	})
	if spinErr != nil {
		return fmt.Errorf("list users: %w", spinErr)
	}

	users := result.([]*api.User)

	mode := ui.DetectMode(commands.Interactive(), commands.NoInteractive(), commands.OutputFormat())

	rows := make([][]string, len(users))
	for i, u := range users {
		rows[i] = []string{u.Name, u.Email, u.ID}
	}

	if mode == ui.ModeInteractive {
		tuiCols := []table.Column{
			{Title: "Name", Width: 28},
			{Title: "Email", Width: 36},
			{Title: "ID", Width: 36},
		}
		tuiRows := make([]table.Row, len(rows))
		for i, r := range rows {
			tuiRows[i] = table.Row(r)
		}
		_, err = tui.RunTable(tui.TableConfig{
			Title:   fmt.Sprintf("Users  (%d)", len(users)),
			Columns: tuiCols,
			Rows:    tuiRows,
		})
		return err
	}

	return ui.RenderListResult(mode, users, ui.ListConfig{
		Columns:  []string{"Name", "Email", "ID"},
		Rows:     rows,
		EmptyMsg: "No users found",
	})
}

func runGetUser(cmd *cobra.Command, args []string) error {
	id := args[0]

	client, err := api.NewClientFromConfig(api.WithLogger(commands.Logger))
	if err != nil {
		return err
	}

	result, spinErr := tui.RunSpinner("Loading user...", func() (any, error) {
		return client.GetUser(cmd.Context(), id)
	})
	if spinErr != nil {
		return fmt.Errorf("get user: %w", spinErr)
	}

	user := result.(*api.UserDetail)

	mode := ui.DetectMode(commands.Interactive(), commands.NoInteractive(), commands.OutputFormat())
	if mode == ui.ModeJSON {
		return ui.RenderJSON(user)
	}
	if mode == ui.ModeYAML {
		return ui.RenderYAML(user)
	}

	identity := []tui.Field{
		{Label: "ID", Value: user.ID},
		{Label: "Email", Value: user.Email},
	}
	if user.ProviderID != "" {
		identity = append(identity, tui.Field{Label: "Provider ID", Value: user.ProviderID})
	}

	fmt.Println(tui.RenderDetail(user.Name, []tui.DetailSection{
		{
			Fields: identity,
		},
		{
			Title:  "Access",
			Fields: userAccessFields(user),
		},
	}))
	return nil
}

// userAccessFields lists bundles first: they are where most people's roles come from.
func userAccessFields(user *api.UserDetail) []tui.Field {
	return []tui.Field{
		{Label: "Bundles", Value: strings.Join(user.Bundles, ", ")},
		{Label: "Groups", Value: strings.Join(user.Groups, ", ")},
		{Label: "Teams", Value: strings.Join(user.Teams, ", ")},
		{Label: "Roles", Value: strings.Join(user.Roles, ", ")},
	}
}
