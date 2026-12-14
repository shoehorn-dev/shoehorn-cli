package commands

import (
	"slices"
	"testing"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
	"github.com/shoehorn-dev/shoehorn-cli/pkg/manifest"
)

func remoteEntity() *api.EntityDetail {
	return &api.EntityDetail{
		Entity: api.Entity{Name: "Checkout", Type: "service", Description: "Pays", Tags: []string{"go"}, Lifecycle: "production"},
		Tier:   "low",
	}
}

// diff said "unchanged" after tier: low became tier: high, and apply then updated it.
func TestDiffChanges_SeesATierChange(t *testing.T) {
	local := manifest.Resource{Name: "Checkout", Type: "service", Description: "Pays", Tags: []string{"go"}, Tier: "high"}

	got := diffChanges(local, remoteEntity())

	if !slices.Equal(got, []string{`tier: "low" -> "high"`}) {
		t.Errorf("changes = %v", got)
	}
}

func TestDiffChanges_SeesALifecycleChange(t *testing.T) {
	local := manifest.Resource{Name: "Checkout", Lifecycle: "deprecated"}

	got := diffChanges(local, remoteEntity())

	if !slices.Equal(got, []string{`lifecycle: "production" -> "deprecated"`}) {
		t.Errorf("changes = %v", got)
	}
}

func TestDiffChanges_NothingChanged(t *testing.T) {
	tests := []struct {
		name  string
		local manifest.Resource
	}{
		{"the same values", manifest.Resource{Name: "Checkout", Type: "service", Description: "Pays", Tags: []string{"go"}, Tier: "low", Lifecycle: "production"}},
		{"fields the manifest leaves out", manifest.Resource{Name: "Checkout"}},
		{"tier in another case", manifest.Resource{Name: "Checkout", Tier: "LOW"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := diffChanges(tt.local, remoteEntity()); len(got) != 0 {
				t.Errorf("changes = %v, want none", got)
			}
		})
	}
}

func TestDiffChanges_KeepsTheOlderChecks(t *testing.T) {
	local := manifest.Resource{Name: "Checkout v2", Type: "api", Description: "Pays more", Tags: []string{"go", "pci"}}

	got := diffChanges(local, remoteEntity())

	want := []string{`name: "Checkout" -> "Checkout v2"`, `type: "service" -> "api"`, "description changed", "tags changed"}
	if !slices.Equal(got, want) {
		t.Errorf("changes = %v, want %v", got, want)
	}
}
