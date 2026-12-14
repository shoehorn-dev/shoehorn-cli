package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// The API sends a team member's name as display_name.
func TestGetTeam_MemberNameComesFromDisplayName(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"team": map[string]any{"id": "t-1", "name": "Platform"},
			"members": []map[string]any{
				{"id": "m-1", "email": "jane@example.com", "display_name": "Jane Doe", "role": "lead"},
				{"id": "m-2", "email": "sam@example.com", "name": "Sam Old", "role": "member"},
				{"id": "m-3", "email": "noname@example.com", "display_name": "", "role": "member"},
			},
		})
	}))
	defer ts.Close()

	td, err := newTestClient(ts).GetTeam(context.Background(), "platform")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Jane Doe", "Sam Old", ""}
	for i, m := range td.Members {
		if m.Name != want[i] {
			t.Errorf("member %d Name = %q, want %q", i, m.Name, want[i])
		}
	}
}

// The API sends a group's role as roleName.
func TestGetGroupRoles_NameComesFromRoleName(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"roles": []map[string]any{
				{"roleName": "tenant:admin", "description": "Full access"},
				{"name": "entity:viewer"},
			},
		})
	}))
	defer ts.Close()

	roles, err := newTestClient(ts).GetGroupRoles(context.Background(), "engineering")
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 2 || roles[0].Name != "tenant:admin" || roles[1].Name != "entity:viewer" {
		t.Errorf("roles = %+v %+v", roles[0], roles[1])
	}
}

// The API's "name" is the cluster's display name. It is not an agent version.
func TestListK8sAgents_NameIsTheClusterName(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"agents": []map[string]any{
				{"id": 1, "clusterId": "prod-east", "name": "Production East", "onlineStatus": "online"},
			},
		})
	}))
	defer ts.Close()

	agents, err := newTestClient(ts).ListK8sAgents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if agents[0].Name != "Production East" {
		t.Errorf("Name = %q", agents[0].Name)
	}
	out, _ := json.Marshal(agents[0])
	var keys map[string]any
	_ = json.Unmarshal(out, &keys)
	if _, has := keys["version"]; has {
		t.Errorf("JSON still carries a version key: %s", out)
	}
}

// The API sends an entity's tier inside service. get entity showed it empty.
func TestGetEntity_TierComesFromService(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"entity": map[string]any{
				"service":   map[string]any{"id": "checkout", "name": "Checkout", "type": "service", "tier": "critical"},
				"lifecycle": "production",
			},
		})
	}))
	defer ts.Close()

	e, err := newTestClient(ts).GetEntity(context.Background(), "checkout")
	if err != nil {
		t.Fatal(err)
	}
	if e.Tier != "critical" {
		t.Errorf("Tier = %q, want critical", e.Tier)
	}
}

// The user detail answers with the identity provider's id, not the id it was
// asked by. get user printed that as ID, an id `get user` doesn't list.
func TestGetUser_KeepsTheIDItWasAskedBy(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"id": "idp-subject-42", "username": "jane", "email": "jane@example.com",
			"firstName": "Jane", "lastName": "Doe",
		})
	}))
	defer ts.Close()

	u, err := newTestClient(ts).GetUser(context.Background(), "0b9f3c1e-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != "0b9f3c1e-0000-4000-8000-000000000001" {
		t.Errorf("ID = %q, want the id asked by", u.ID)
	}
	if u.ProviderID != "idp-subject-42" {
		t.Errorf("ProviderID = %q, want the id the API sent", u.ProviderID)
	}
}

func TestGetUser_NoProviderIDWhenTheIDsAgree(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"id": "u-1", "username": "jane", "email": "jane@example.com"})
	}))
	defer ts.Close()

	u, err := newTestClient(ts).GetUser(context.Background(), "u-1")
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != "u-1" || u.ProviderID != "" {
		t.Errorf("ID = %q, ProviderID = %q, want u-1 and none", u.ID, u.ProviderID)
	}
	raw, err := json.Marshal(u)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "provider_id") {
		t.Errorf("json carries an empty provider_id: %s", raw)
	}
}

// get user showed no access at all for someone whose roles come from a bundle:
// the API names the bundles, and the client dropped them.
func TestGetUser_ListsBundles(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"id": "u-1", "username": "bob",
			"bundles": []map[string]any{
				{"id": "b-1", "name": "developer", "displayName": "Developer"},
				{"id": "b-2", "name": "on-call"},
			},
		})
	}))
	defer ts.Close()

	u, err := newTestClient(ts).GetUser(context.Background(), "u-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Developer", "on-call"}; !slices.Equal(u.Bundles, want) {
		t.Errorf("Bundles = %v, want %v", u.Bundles, want)
	}
}
