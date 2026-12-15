package api

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// ─── GitOps Types ────────────────────────────────────────────────────────────

// GitOpsResource represents a GitOps-managed resource (ArgoCD app, Flux kustomization, etc.).
type GitOpsResource struct {
	ID           string `json:"id"`
	ClusterID    string `json:"cluster_id"`
	Tool         string `json:"tool"`
	Namespace    string `json:"namespace"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	SyncStatus   string `json:"sync_status"`
	HealthStatus string `json:"health_status"`
	SourceURL    string `json:"source_url,omitempty"`
	SourcePath   string `json:"source_path,omitempty"`
	EntityID     string `json:"entity_id,omitempty"`
	EntityName   string `json:"entity_name,omitempty"`
	OwnerTeam    string `json:"owner_team,omitempty"`
	LastSyncedAt string `json:"last_synced_at,omitempty"`
	// NoWorkloads says why the app has no workloads. Only set when listing
	// with Workloads "none".
	NoWorkloads *GitOpsNoWorkloads `json:"no_workloads,omitempty"`
}

// GitOpsNoWorkloads explains why a GitOps app has no workloads in Shoehorn.
// Reason is one of agent_outdated, contents_unknown, no_workloads_listed,
// unsupported_kinds, not_deployed, outside_watched_namespaces.
type GitOpsNoWorkloads struct {
	Reason       string                  `json:"reason"`
	Missing      []GitOpsMissingWorkload `json:"missing"`
	MissingTotal int                     `json:"missing_total"`
	Kinds        []string                `json:"kinds"`
	Namespace    string                  `json:"namespace"`
}

// GitOpsMissingWorkload is a workload an app lists that Shoehorn doesn't have.
type GitOpsMissingWorkload struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// ListGitOpsResourcesOpts holds optional filters for listing GitOps resources.
type ListGitOpsResourcesOpts struct {
	ClusterID    string
	Tool         string
	SyncStatus   string
	HealthStatus string
	// Workloads "none" lists only apps that no workload links to, each with
	// its reason.
	Workloads string
}

// ─── GitOps API Methods ──────────────────────────────────────────────────────

// ListGitOpsResources returns GitOps resources matching the given filters.
func (c *Client) ListGitOpsResources(ctx context.Context, opts ListGitOpsResourcesOpts) ([]*GitOpsResource, error) {
	q := url.Values{}
	if opts.ClusterID != "" {
		q.Set("cluster_id", opts.ClusterID)
	}
	if opts.Tool != "" {
		q.Set("tool", opts.Tool)
	}
	if opts.SyncStatus != "" {
		q.Set("sync_status", opts.SyncStatus)
	}
	if opts.HealthStatus != "" {
		q.Set("health_status", opts.HealthStatus)
	}
	if opts.Workloads != "" {
		q.Set("workloads", opts.Workloads)
	}

	// The API pages by cursor, 50 rows by default. Read every page, so the
	// list is whole in every output format.
	q.Set("limit", strconv.Itoa(listPageSize))
	var resources []*GitOpsResource
	for page := 0; page < maxListPages; page++ {
		var resp struct {
			Resources  []GitOpsResource `json:"resources"`
			NextCursor string           `json:"next_cursor"`
		}
		if err := c.Get(ctx, "/api/v1/operations/gitops?"+q.Encode(), &resp); err != nil {
			return nil, fmt.Errorf("list gitops resources: %w", err)
		}
		for i := range resp.Resources {
			resources = append(resources, &resp.Resources[i])
		}
		if resp.NextCursor == "" || len(resp.Resources) == 0 {
			break
		}
		q.Set("cursor", resp.NextCursor)
	}
	return resources, nil
}

// GetGitOpsResource fetches a single GitOps resource by ID.
func (c *Client) GetGitOpsResource(ctx context.Context, id string) (*GitOpsResource, error) {
	// The API returns the resource itself, not wrapped in an envelope.
	var resource GitOpsResource
	if err := c.Get(ctx, "/api/v1/operations/gitops/"+url.PathEscape(id), &resource); err != nil {
		return nil, fmt.Errorf("get gitops resource %s: %w", id, err)
	}
	return &resource, nil
}
