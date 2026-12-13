package get

import (
	"fmt"

	"github.com/charmbracelet/bubbles/table"
	"github.com/shoehorn-dev/shoehorn-cli/cmd/shoehorn/commands"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/tui"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/ui"
	"github.com/spf13/cobra"
)

var k8sCmd = &cobra.Command{
	Use:   "k8s",
	Short: "List Kubernetes agents",
	Long:  `Display all registered Kubernetes agents and their connection status.`,
	RunE:  runGetK8s,
}

func init() {
	GetCmd.AddCommand(k8sCmd)
}

func runGetK8s(cmd *cobra.Command, args []string) error {
	client, err := api.NewClientFromConfig(api.WithLogger(commands.Logger))
	if err != nil {
		return err
	}

	result, spinErr := tui.RunSpinner("Loading K8s agents...", func() (any, error) {
		return client.ListK8sAgents(cmd.Context())
	})
	if spinErr != nil {
		return fmt.Errorf("list k8s agents: %w", spinErr)
	}

	agents := result.([]*api.K8sAgent)

	mode := ui.DetectMode(commands.Interactive(), commands.NoInteractive(), commands.OutputFormat())

	rows := make([][]string, len(agents))
	for i, a := range agents {
		rows[i] = []string{
			a.ClusterName, emptyDash(a.Name), a.Status, a.LastSeen,
			emptyDash(a.Environment), emptyDash(a.Provider), emptyDash(a.Region), fmt.Sprintf("%d", a.NodeCount),
		}
	}

	if mode == ui.ModeInteractive {
		tuiCols := []table.Column{
			{Title: "Cluster", Width: 30},
			{Title: "Name", Width: 24},
			{Title: "Status", Width: 14},
			{Title: "Last Seen", Width: 20},
			{Title: "Environment", Width: 12},
			{Title: "Provider", Width: 10},
			{Title: "Region", Width: 12},
			{Title: "Nodes", Width: 7},
		}
		tuiRows := make([]table.Row, len(agents))
		for j, a := range agents {
			status := tui.StatusColor(a.Status).Render(a.Status)
			tuiRows[j] = table.Row{
				a.ClusterName, emptyDash(a.Name), status, a.LastSeen,
				emptyDash(a.Environment), emptyDash(a.Provider), emptyDash(a.Region), fmt.Sprintf("%d", a.NodeCount),
			}
		}
		_, err = tui.RunTable(tui.TableConfig{
			Title:   fmt.Sprintf("Kubernetes Agents  (%d)", len(agents)),
			Columns: tuiCols,
			Rows:    tuiRows,
		})
		return err
	}

	return ui.RenderListResult(mode, agents, ui.ListConfig{
		Columns:  []string{"Cluster", "Name", "Status", "Last Seen", "Environment", "Provider", "Region", "Nodes"},
		Rows:     rows,
		EmptyMsg: "No Kubernetes agents found",
	})
}

// emptyDash renders an unset cluster-metadata field as "-" instead of a blank
// cell. environment/provider/region are only populated after an agent's
// first push (migration 000170_add_cluster_metadata_to_k8s_agent_tokens), so
// a freshly registered cluster legitimately has none of them yet.
func emptyDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
