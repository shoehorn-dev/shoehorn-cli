package api

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// User represents a user summary
type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// UserDetail includes bundles, groups, teams, and roles
type UserDetail struct {
	User
	// ProviderID is the identity provider's id for the person, when the API
	// answers with one that differs from the id it was asked by.
	ProviderID string `json:"provider_id,omitempty"`
	// Bundles are the names of the role bundles assigned to the person.
	Bundles []string `json:"bundles"`
	Groups  []string `json:"groups"`
	Teams   []string `json:"teams"`
	Roles   []string `json:"roles"`
}

// userAPIItem matches the actual API user JSON shape
type userAPIItem struct {
	ID        string   `json:"id"`
	Email     string   `json:"email"`
	Username  string   `json:"username"`
	FirstName string   `json:"firstName"`
	LastName  string   `json:"lastName"`
	Groups    []string `json:"groups"`
	Teams     []string `json:"teams"`
	Roles     []string `json:"roles"`
	Bundles   []struct {
		Name        string `json:"name"`
		DisplayName string `json:"displayName"`
	} `json:"bundles"`
}

// usersAPIResponse matches the actual API response for /users
type usersAPIResponse struct {
	Items []userAPIItem `json:"items"`
}

// ListUsers returns all users in the directory
func (c *Client) ListUsers(ctx context.Context) ([]*User, error) {
	var resp usersAPIResponse
	if err := c.Get(ctx, "/api/v1/users", &resp); err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	users := make([]*User, len(resp.Items))
	for i, u := range resp.Items {
		name := strings.TrimSpace(u.FirstName + " " + u.LastName)
		if name == "" {
			name = u.Username
		}
		users[i] = &User{
			ID:    u.ID,
			Email: u.Email,
			Name:  name,
		}
	}
	return users, nil
}

// GetUser fetches a single user by ID
func (c *Client) GetUser(ctx context.Context, id string) (*UserDetail, error) {
	var raw userAPIItem
	if err := c.Get(ctx, "/api/v1/users/"+url.PathEscape(id), &raw); err != nil {
		return nil, fmt.Errorf("get user %s: %w", id, err)
	}
	name := strings.TrimSpace(raw.FirstName + " " + raw.LastName)
	if name == "" {
		name = raw.Username
	}
	// The API looks the person up in the identity provider and answers with
	// the provider's id. Keep the id asked by: it's the one `get users` lists
	// and `get user` takes.
	bundles := make([]string, 0, len(raw.Bundles))
	for _, b := range raw.Bundles {
		if b.DisplayName != "" {
			bundles = append(bundles, b.DisplayName)
		} else if b.Name != "" {
			bundles = append(bundles, b.Name)
		}
	}
	providerID := ""
	if raw.ID != "" && raw.ID != id {
		providerID = raw.ID
	}
	return &UserDetail{
		User: User{
			ID:    id,
			Email: raw.Email,
			Name:  name,
		},
		ProviderID: providerID,
		Bundles:    bundles,
		Groups:     raw.Groups,
		Teams:      raw.Teams,
		Roles:      raw.Roles,
	}, nil
}
