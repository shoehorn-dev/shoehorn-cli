package get

import (
	"testing"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
)

func TestUserAccessFields_ListsBundlesFirst(t *testing.T) {
	fields := userAccessFields(&api.UserDetail{
		Bundles: []string{"Developer", "on-call"},
		Groups:  []string{"g1"},
		Teams:   []string{"checkout", "payments"},
		Roles:   []string{"entity:viewer"},
	})

	want := [][2]string{
		{"Bundles", "Developer, on-call"},
		{"Groups", "g1"},
		{"Teams", "checkout, payments"},
		{"Roles", "entity:viewer"},
	}
	if len(fields) != len(want) {
		t.Fatalf("fields = %v", fields)
	}
	for i, w := range want {
		if fields[i].Label != w[0] || fields[i].Value != w[1] {
			t.Errorf("field %d = %q: %q, want %q: %q", i, fields[i].Label, fields[i].Value, w[0], w[1])
		}
	}
}
