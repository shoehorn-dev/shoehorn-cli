package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// ─── /me ────────────────────────────────────────────────────────────────────

// MeResponse represents the current user's full profile.
// Username is a display handle — for PAT users without a real display_name
// it falls back to the local-part of the email so `whoami` panels don't
// render "foo@bar.com" twice (once as title, once in the Email row).
type MeResponse struct {
	ID       string   `json:"id"`
	Email    string   `json:"email"`
	Username string   `json:"username"`
	Name     string   `json:"name"`
	TenantID string   `json:"tenant_id"`
	Roles    []string `json:"roles"`
	Groups   []string `json:"groups"`
	Teams    []string `json:"teams"`
}

// meAPIResponse matches the actual API JSON shape for /me
type meAPIResponse struct {
	ID        string   `json:"id"`
	Email     string   `json:"email"`
	Name      string   `json:"name"`
	User      string   `json:"username"` // API field is "username"
	FirstName string   `json:"firstName"`
	LastName  string   `json:"lastName"`
	Tenant    string   `json:"tenant"`
	Roles     []string `json:"roles"`
	Groups    []string `json:"groups"`
	Teams     []string `json:"teams"`
}

// GetMe fetches the current user's profile
func (c *Client) GetMe(ctx context.Context) (*MeResponse, error) {
	var raw meAPIResponse
	if err := c.Get(ctx, "/api/v1/me", &raw); err != nil {
		return nil, fmt.Errorf("get me: %w", err)
	}

	email := raw.Email
	// If the API returned a non-email ID in the email slot, clear it so
	// callers don't display meaningless values to the user. Belt-and-
	// suspenders against the class of bug where the server falls back to
	// a UUID for PAT-authenticated requests.
	if email != "" && !strings.Contains(email, "@") {
		email = ""
	}

	// `name` is the panel title / display name. Prefer a real first+last,
	// then server-supplied name, then username. If the resulting value
	// equals the email, clear it — rendering "foo@bar.com" as a panel
	// title above an Email row that also says "foo@bar.com" just looks
	// like a UI bug.
	name := strings.TrimSpace(raw.FirstName + " " + raw.LastName)
	if name == "" {
		name = raw.Name
	}
	if name == "" {
		name = raw.User
	}
	if name != "" && !strings.Contains(name, " ") && !strings.Contains(name, "@") && name == raw.ID {
		// Name is just the ID — not useful
		name = ""
	}
	if name == email {
		name = ""
	}

	// Username fallback: server field → email local-part. PAT-created
	// users often lack a distinct display_name, so the server returns
	// their email as "username" too; splitting on @ gives a readable
	// short handle like "hello" rather than repeating the email.
	username := raw.User
	if username == "" || username == email {
		if at := strings.Index(email, "@"); at > 0 {
			username = email[:at]
		}
	}

	return &MeResponse{
		ID:       raw.ID,
		Email:    email,
		Username: username,
		Name:     name,
		TenantID: raw.Tenant,
		Roles:    raw.Roles,
		Groups:   raw.Groups,
		Teams:    raw.Teams,
	}, nil
}

// ─── Entities ────────────────────────────────────────────────────────────────

// Entity represents a catalog entity (summary form)
type Entity struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Slug        string   `json:"slug"`
	Type        string   `json:"type"`
	Owner       string   `json:"owner"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	TenantID    string   `json:"tenant_id"`
	Lifecycle   string   `json:"lifecycle"`
}

// EntityDetail represents full entity detail with all sub-resources
type EntityDetail struct {
	Entity
	Links []EntityLink `json:"links"`
	Tier  string       `json:"tier"`
}

// EntityLink represents a link on an entity
type EntityLink struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	Icon  string `json:"icon"`
}

// Resource represents an entity resource (K8s workload, etc.)
type Resource struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Cluster   string `json:"cluster"`
	Namespace string `json:"namespace"`
	Status    string `json:"status"`
	Replicas  string `json:"replicas"`
}

// EntityStatus represents entity health/status
type EntityStatus struct {
	Health        string  `json:"health"`
	Uptime        float64 `json:"uptime"`
	LastDeployAt  string  `json:"last_deploy_at"`
	IncidentCount int     `json:"incident_count"`
}

// ChangelogEntry represents a single changelog item
type ChangelogEntry struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Author      string `json:"author"`
	Timestamp   string `json:"timestamp"`
}

// ListEntitiesOpts holds optional filters for listing entities
type ListEntitiesOpts struct {
	Type             string
	Search           string
	Owner            string
	IncludeEndOfLife bool
	// Limit stops the walk after this many entities (0 = unlimited); negative is invalid.
	Limit int
}

// entityOwnerRef matches the API owner array element: [{"id":"team-slug","type":"team"}]
type entityOwnerRef struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

// entityServiceInfo matches the API service block: {"id":"...", "name":"...", "type":"..."}
type entityServiceInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	Tier string `json:"tier"`
}

// entityAPIItem matches a single entity from the API response
type entityAPIItem struct {
	Service     entityServiceInfo `json:"service"`
	Owner       json.RawMessage   `json:"owner"`
	Description string            `json:"description"`
	Tags        []string          `json:"tags"`
	Lifecycle   string            `json:"lifecycle"`
	Links       []EntityLink      `json:"links"`
}

// entitiesAPIResponse matches the actual API paginated response
type entitiesAPIResponse struct {
	Entities []entityAPIItem `json:"entities"`
	Page     struct {
		Total      int    `json:"total"`
		NextCursor string `json:"nextCursor"`
	} `json:"page"`
}

// parseOwner extracts the first owner ID from the owner field.
// The API returns owner as an array of objects: [{"id":"team-slug","type":"team"}]
func parseOwner(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var owners []entityOwnerRef
	if err := json.Unmarshal(raw, &owners); err == nil && len(owners) > 0 {
		return owners[0].ID
	}
	// Fallback: try as a plain string
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return ""
}

// ListEntities follows the server's cursor to opts.Limit or the end; on error the slice holds whatever was fetched, never nil.
func (c *Client) ListEntities(ctx context.Context, opts ListEntitiesOpts) ([]*Entity, error) {
	q := url.Values{}
	if opts.Type != "" {
		q.Set("type", opts.Type)
	}
	if opts.Search != "" {
		q.Set("search", opts.Search)
	}
	if opts.Owner != "" {
		q.Set("owner", opts.Owner)
	}
	if opts.IncludeEndOfLife {
		q.Set("includeEndOfLife", "true")
	}
	pageSize := entitiesPageSize
	if opts.Limit > 0 && opts.Limit < pageSize {
		pageSize = opts.Limit
	}
	q.Set("limit", strconv.Itoa(pageSize))

	entities := make([]*Entity, 0, entitiesPageSize)
	seen := map[string]bool{}
	for range maxEntityPages {
		var resp entitiesAPIResponse
		if err := c.Get(ctx, "/api/v1/entities?"+q.Encode(), &resp); err != nil {
			return entities, fmt.Errorf("list entities: failed after %d entities, list is incomplete: %w", len(entities), err)
		}
		for _, raw := range resp.Entities {
			entities = append(entities, &Entity{
				ID:          raw.Service.ID,
				Name:        raw.Service.Name,
				Slug:        raw.Service.ID,
				Type:        raw.Service.Type,
				Owner:       parseOwner(raw.Owner),
				Description: raw.Description,
				Tags:        raw.Tags,
				Lifecycle:   raw.Lifecycle,
			})
			if opts.Limit > 0 && len(entities) >= opts.Limit {
				return entities[:opts.Limit], nil
			}
		}

		next := resp.Page.NextCursor
		if next == "" {
			return entities, nil
		}
		if seen[next] {
			return entities, fmt.Errorf("list entities: the server returned cursor %q twice after %d entities", next, len(entities))
		}
		seen[next] = true
		q.Set("cursor", next)
	}
	return entities, fmt.Errorf("list entities: stopped after %d pages (%d entities); narrow the list with --type, --owner, or --limit", maxEntityPages, len(entities))
}

// entitiesPageSize is the most the entities endpoint returns per request.
const entitiesPageSize = 100

// maxEntityPages caps the cursor walk at 100,000 entities.
const maxEntityPages = 1000

// entityDetailAPIResponse matches the single entity API response
type entityDetailAPIResponse struct {
	Service     entityServiceInfo  `json:"service"`
	Owner       json.RawMessage    `json:"owner"`
	Description string             `json:"description"`
	Tags        []string           `json:"tags"`
	Lifecycle   string             `json:"lifecycle"`
	Links       []entityDetailLink `json:"links"`
}

type entityDetailLink struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Icon string `json:"icon"`
}

// GetEntity fetches a single entity by ID or slug
func (c *Client) GetEntity(ctx context.Context, id string) (*EntityDetail, error) {
	var wrapper struct {
		Entity entityDetailAPIResponse `json:"entity"`
	}
	if err := c.Get(ctx, "/api/v1/entities/"+url.PathEscape(id), &wrapper); err != nil {
		return nil, fmt.Errorf("get entity %s: %w", id, err)
	}
	raw := wrapper.Entity

	links := make([]EntityLink, len(raw.Links))
	for i, l := range raw.Links {
		links[i] = EntityLink{Title: l.Name, URL: l.URL, Icon: l.Icon}
	}

	return &EntityDetail{
		Entity: Entity{
			ID:          raw.Service.ID,
			Name:        raw.Service.Name,
			Slug:        raw.Service.ID,
			Type:        raw.Service.Type,
			Owner:       parseOwner(raw.Owner),
			Description: raw.Description,
			Tags:        raw.Tags,
			Lifecycle:   raw.Lifecycle,
		},
		Links: links,
		Tier:  raw.Service.Tier,
	}, nil
}

// GetEntityResources fetches an entity's associated resources. The API keys
// them by provider ({"resources":{"kubernetes":[...]}}); the list comes back
// flattened, providers in name order. A flat list is accepted too.
func (c *Client) GetEntityResources(ctx context.Context, id string) ([]*Resource, error) {
	var resp struct {
		Resources json.RawMessage `json:"resources"`
	}
	if err := c.Get(ctx, fmt.Sprintf("/api/v1/entities/%s/resources", url.PathEscape(id)), &resp); err != nil {
		return nil, fmt.Errorf("get entity resources %s: %w", id, err)
	}
	flat, err := flattenResources(resp.Resources)
	if err != nil {
		return nil, fmt.Errorf("get entity resources %s: %w", id, err)
	}
	resources := make([]*Resource, len(flat))
	for i := range flat {
		resources[i] = &flat[i]
	}
	return resources, nil
}

// flattenResources decodes the provider-keyed shape, or a flat list, into one
// list. Empty and absent both mean no resources.
func flattenResources(raw json.RawMessage) ([]Resource, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var byProvider map[string][]Resource
	mapErr := json.Unmarshal(raw, &byProvider)
	if mapErr == nil {
		providers := make([]string, 0, len(byProvider))
		for p := range byProvider {
			providers = append(providers, p)
		}
		sort.Strings(providers)
		var out []Resource
		for _, p := range providers {
			out = append(out, byProvider[p]...)
		}
		return out, nil
	}
	var flat []Resource
	if listErr := json.Unmarshal(raw, &flat); listErr != nil {
		return nil, fmt.Errorf("decode resources: neither keyed by provider (%v) nor a list (%v)", mapErr, listErr)
	}
	return flat, nil
}

// GetEntityStatus fetches an entity's live health/status
func (c *Client) GetEntityStatus(ctx context.Context, id string) (*EntityStatus, error) {
	var resp EntityStatus
	if err := c.Get(ctx, fmt.Sprintf("/api/v1/entities/%s/status", url.PathEscape(id)), &resp); err != nil {
		return nil, fmt.Errorf("get entity status %s: %w", id, err)
	}
	return &resp, nil
}

// GetEntityChangelog fetches an entity's changelog entries
func (c *Client) GetEntityChangelog(ctx context.Context, id string) ([]*ChangelogEntry, error) {
	var resp struct {
		Entries []ChangelogEntry `json:"entries"`
	}
	if err := c.Get(ctx, fmt.Sprintf("/api/v1/entities/%s/changelog", url.PathEscape(id)), &resp); err != nil {
		return nil, fmt.Errorf("get entity changelog %s: %w", id, err)
	}
	entries := make([]*ChangelogEntry, len(resp.Entries))
	for i := range resp.Entries {
		e := resp.Entries[i]
		entries[i] = &e
	}
	return entries, nil
}

// ─── Scorecard ───────────────────────────────────────────────────────────────

// Scorecard represents an entity's scorecard result
type Scorecard struct {
	Score     int              `json:"score"`
	Grade     string           `json:"grade"`
	MaxScore  int              `json:"max_score"`
	Checks    []ScorecardCheck `json:"checks"`
	UpdatedAt string           `json:"updated_at"`
}

// ScorecardCheck is a single check in a scorecard
type ScorecardCheck struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Weight  int    `json:"weight"`
	Message string `json:"message"`
}

// scorecardAPIResponse is the API's scorecard shape.
type scorecardAPIResponse struct {
	OverallScore int    `json:"overallScore"`
	Grade        string `json:"grade"`
	Rules        []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Passed      bool   `json:"passed"`
		MaxPoints   int    `json:"maxPoints"`
	} `json:"rules"`
	CalculatedAt string `json:"calculatedAt"`
}

// GetEntityScorecard fetches an entity's scorecard
func (c *Client) GetEntityScorecard(ctx context.Context, id string) (*Scorecard, error) {
	var resp scorecardAPIResponse
	if err := c.Get(ctx, fmt.Sprintf("/api/v1/entities/%s/scorecard", url.PathEscape(id)), &resp); err != nil {
		return nil, fmt.Errorf("get entity scorecard %s: %w", id, err)
	}
	checks := make([]ScorecardCheck, len(resp.Rules))
	for i, r := range resp.Rules {
		checks[i] = ScorecardCheck{Name: r.Name, Passed: r.Passed, Weight: r.MaxPoints, Message: r.Description}
	}
	return &Scorecard{
		Score:     resp.OverallScore,
		Grade:     resp.Grade,
		MaxScore:  100,
		Checks:    checks,
		UpdatedAt: resp.CalculatedAt,
	}, nil
}

// ─── Entity Write Operations ────────────────────────────────────────────────

// ManifestEntityResponse is the response from create/update entity via manifest.
type ManifestEntityResponse struct {
	Success bool `json:"success"`
	Entity  struct {
		ID          any    `json:"id"` // API returns int or string depending on context
		ServiceID   string `json:"serviceId"`
		Name        string `json:"name"`
		Type        string `json:"type"`
		Lifecycle   string `json:"lifecycle"`
		Description string `json:"description"`
		Source      string `json:"source"`
		CreatedAt   string `json:"createdAt"`
		UpdatedAt   string `json:"updatedAt"`
	} `json:"entity"`
	// Team is there for a manifest of type team, from Shoehorn 0.8.0.
	Team *ManifestTeam `json:"team,omitempty" yaml:"team,omitempty"`
}

// ManifestTeam is what became of the team of a team manifest.
type ManifestTeam struct {
	Status string `json:"status" yaml:"status"` // created, updated or skipped
	Reason string `json:"reason,omitempty" yaml:"reason,omitempty"`
}

// Skipped says in words why the team wasn't written. It is empty when it was, or when the manifest
// has no team.
func (t *ManifestTeam) Skipped() string {
	if t == nil || t.Status != "skipped" {
		return ""
	}
	switch t.Reason {
	case "no_permission":
		return "you may not manage teams (an API key needs admin:write)"
	case "managed_elsewhere":
		return "it is managed in the UI, in Terraform or by your identity provider"
	case "name_taken":
		return "another team has this name"
	default:
		return t.Reason
	}
}

// manifestEntityRequest is the request body for create/update entity.
type manifestEntityRequest struct {
	Content string `json:"content"`
	Source  string `json:"source"`
}

// CreateEntityFromManifest creates a new entity from YAML manifest content.
// The manifest is parsed and validated server-side.
func (c *Client) CreateEntityFromManifest(ctx context.Context, manifestContent string) (*ManifestEntityResponse, error) {
	req := manifestEntityRequest{
		Content: manifestContent,
		Source:  "cli",
	}
	var resp ManifestEntityResponse
	if err := c.Post(ctx, "/api/v1/manifests/entities", req, &resp); err != nil {
		return nil, fmt.Errorf("create entity: %w", err)
	}
	return &resp, nil
}

// UpdateEntityFromManifest updates an existing entity from YAML manifest content.
// The serviceId in the manifest must match the id parameter.
func (c *Client) UpdateEntityFromManifest(ctx context.Context, id string, manifestContent string) (*ManifestEntityResponse, error) {
	req := manifestEntityRequest{
		Content: manifestContent,
		Source:  "cli",
	}
	var resp ManifestEntityResponse
	if err := c.Put(ctx, "/api/v1/manifests/entities/"+url.PathEscape(id), req, &resp); err != nil {
		return nil, fmt.Errorf("update entity %s: %w", id, err)
	}
	return &resp, nil
}

// DeleteEntity deletes an entity by service ID.
func (c *Client) DeleteEntity(ctx context.Context, id string) error {
	if err := c.Delete(ctx, "/api/v1/manifests/entities/"+url.PathEscape(id)); err != nil {
		return fmt.Errorf("delete entity %s: %w", id, err)
	}
	return nil
}
