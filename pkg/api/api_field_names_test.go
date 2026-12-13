package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
