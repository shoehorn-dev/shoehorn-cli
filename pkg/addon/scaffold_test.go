package addon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateSlug_Valid(t *testing.T) {
	valid := []string{"my-addon", "jira-sync", "postgres-manager", "abc", "a-b-c", "addon123", "a1b", "a--b",
		strings.Repeat("a", 64)}
	for _, slug := range valid {
		if err := ValidateSlug(slug); err != nil {
			t.Errorf("ValidateSlug(%q) = %v, want nil", slug, err)
		}
	}
}

// The rule is Shoehorn's own (internal/addonslug there): 3 to 64 characters, a lowercase letter
// first, then lowercase letters, digits and hyphens, a letter or a digit last. The CLI said 50
// before 0.8.0, and Shoehorn's publish check 100, while its URLs took 64.
func TestValidateSlug_Invalid(t *testing.T) {
	invalid := []string{"", "a", "ab", "My-Addon", "-leading", "trailing-", "has spaces", "has_underscore",
		"1abc", "a.b", "a/b", "abc\n", "\u00e4bc", strings.Repeat("a", 65)}
	for _, slug := range invalid {
		err := ValidateSlug(slug)
		if err == nil {
			t.Errorf("ValidateSlug(%q) = nil, want error", slug)
			continue
		}
		if want := "3 to 64 characters"; !strings.Contains(err.Error(), want) {
			t.Errorf("ValidateSlug(%q) = %q, want it to state the rule (%q)", slug, err, want)
		}
	}
}

// A new addon's manifest names the Shoehorn it is written for, and uses only fields the
// manifest's schema knows. The schema is the SDK's copy, read from the checkout next to this one.
func TestScaffold_ManifestIsOneShoehornTakes(t *testing.T) {
	for _, tier := range []Tier{TierScripted, TierDeclarative} {
		dir := filepath.Join(t.TempDir(), "probe-addon")
		if err := Scaffold(ScaffoldConfig{Name: "probe-addon", Tier: tier, Dir: dir}); err != nil {
			t.Fatalf("Scaffold(%s) = %v", tier, err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
		if err != nil {
			t.Fatal(err)
		}
		var manifest map[string]any
		if err := json.Unmarshal(raw, &manifest); err != nil {
			t.Fatalf("manifest.json: %v", err)
		}
		if got := manifest["metadata"].(map[string]any)["minShoehornVersion"]; got != "0.8.0" {
			t.Errorf("%s: metadata.minShoehornVersion = %v, want 0.8.0", tier, got)
		}

		schemaPath := filepath.Join("..", "..", "..", "shoehorn-sdk", "manifest.schema.json")
		schemaRaw, err := os.ReadFile(schemaPath)
		if os.IsNotExist(err) {
			t.Logf("no shoehorn-sdk checkout next to this one (%s): the fields weren't checked", schemaPath)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		var schema map[string]any
		if err := json.Unmarshal(schemaRaw, &schema); err != nil {
			t.Fatalf("%s: %v", schemaPath, err)
		}
		if unknown := fieldsNotIn(manifest, schema, ""); len(unknown) > 0 {
			t.Errorf("%s: the scaffolded manifest has fields the schema doesn't know: %v", tier, unknown)
		}
	}
}

// fieldsNotIn lists the places in value a JSON Schema has no property for.
func fieldsNotIn(value any, schema map[string]any, path string) []string {
	var unknown []string
	switch v := value.(type) {
	case []any:
		items, _ := schema["items"].(map[string]any)
		for _, entry := range v {
			if items != nil {
				unknown = append(unknown, fieldsNotIn(entry, items, path+"[]")...)
			}
		}
	case map[string]any:
		properties, _ := schema["properties"].(map[string]any)
		for key, child := range v {
			at := strings.TrimPrefix(path+"."+key, ".")
			known, ok := properties[key].(map[string]any)
			if !ok {
				known, ok = schema["additionalProperties"].(map[string]any)
			}
			if !ok {
				unknown = append(unknown, at)
				continue
			}
			unknown = append(unknown, fieldsNotIn(child, known, at)...)
		}
	}
	return unknown
}

func TestScaffold_Scripted_CreatesExpectedFiles(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "my-addon")

	err := Scaffold(ScaffoldConfig{
		Name: "my-addon",
		Tier: TierScripted,
		Dir:  target,
	})
	if err != nil {
		t.Fatalf("Scaffold() = %v", err)
	}

	expectedFiles := []string{
		"manifest.json",
		"package.json",
		"tsconfig.json",
		"esbuild.config.mjs",
		"src/index.ts",
		"README.md",
	}

	for _, f := range expectedFiles {
		path := filepath.Join(target, f)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("expected file %s to exist", f)
		}
	}
}

func TestScaffold_Declarative_NoTypeScript(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "my-widget")

	err := Scaffold(ScaffoldConfig{
		Name: "my-widget",
		Tier: TierDeclarative,
		Dir:  target,
	})
	if err != nil {
		t.Fatalf("Scaffold() = %v", err)
	}

	// Declarative should have manifest but no TypeScript files
	if _, err := os.Stat(filepath.Join(target, "manifest.json")); os.IsNotExist(err) {
		t.Error("expected manifest.json")
	}
	if _, err := os.Stat(filepath.Join(target, "package.json")); !os.IsNotExist(err) {
		t.Error("declarative addon should not have package.json")
	}
	if _, err := os.Stat(filepath.Join(target, "src/index.ts")); !os.IsNotExist(err) {
		t.Error("declarative addon should not have src/index.ts")
	}
}

// The full tier promised databases and events that Shoehorn doesn't have (W4.1).
func TestScaffold_RefusesTheFullTier(t *testing.T) {
	target := filepath.Join(t.TempDir(), "my-addon")

	err := Scaffold(ScaffoldConfig{Name: "my-addon", Tier: "full", Dir: target})

	if err == nil || !strings.Contains(err.Error(), "use declarative or scripted") {
		t.Errorf("Scaffold() = %v, want it to name the tiers there are", err)
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Errorf("a refused scaffold left %s behind", target)
	}
}

func TestScaffold_ManifestIsValidJSON(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "test-addon")

	err := Scaffold(ScaffoldConfig{
		Name: "test-addon",
		Tier: TierScripted,
		Dir:  target,
	})
	if err != nil {
		t.Fatalf("Scaffold() = %v", err)
	}

	content, err := os.ReadFile(filepath.Join(target, "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}

	var manifest map[string]any
	if err := json.Unmarshal(content, &manifest); err != nil {
		t.Fatalf("manifest.json is not valid JSON: %v", err)
	}

	if manifest["kind"] != "addon" {
		t.Errorf("expected kind=addon, got %v", manifest["kind"])
	}

	metadata, ok := manifest["metadata"].(map[string]any)
	if !ok {
		t.Fatal("expected metadata object")
	}
	if metadata["slug"] != "test-addon" {
		t.Errorf("expected slug=test-addon, got %v", metadata["slug"])
	}

	addon, ok := manifest["addon"].(map[string]any)
	if !ok {
		t.Fatal("expected addon object")
	}
	if addon["tier"] != "scripted" {
		t.Errorf("expected tier=scripted, got %v", addon["tier"])
	}
}

func TestScaffold_DirectoryAlreadyExists_ReturnsError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "existing")
	os.MkdirAll(target, 0755)

	err := Scaffold(ScaffoldConfig{
		Name: "existing",
		Tier: TierScripted,
		Dir:  target,
	})
	if err == nil {
		t.Fatal("expected error when directory already exists")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestScaffold_InvalidSlug_ReturnsError(t *testing.T) {
	err := Scaffold(ScaffoldConfig{
		Name: "INVALID",
		Tier: TierScripted,
	})
	if err == nil {
		t.Fatal("expected error for invalid slug")
	}
}

func TestScaffold_InvalidTier_ReturnsError(t *testing.T) {
	err := Scaffold(ScaffoldConfig{
		Name: "valid-name",
		Tier: "invalid",
	})
	if err == nil {
		t.Fatal("expected error for invalid tier")
	}
}

func TestSlugToDisplayName(t *testing.T) {
	tests := []struct {
		slug string
		want string
	}{
		{"my-addon", "My Addon"},
		{"jira-sync", "Jira Sync"},
		{"postgres-manager", "Postgres Manager"},
		{"single", "Single"},
	}
	for _, tt := range tests {
		got := slugToDisplayName(tt.slug)
		if got != tt.want {
			t.Errorf("slugToDisplayName(%q) = %q, want %q", tt.slug, got, tt.want)
		}
	}
}

func TestScaffold_AllTiers_Parametric(t *testing.T) {
	tiers := []Tier{TierDeclarative, TierScripted}
	for _, tier := range tiers {
		t.Run(string(tier), func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "test-addon")

			err := Scaffold(ScaffoldConfig{
				Name: "test-addon",
				Tier: tier,
				Dir:  target,
			})
			if err != nil {
				t.Fatalf("Scaffold(tier=%s) = %v", tier, err)
			}

			// All tiers must have manifest.json
			if _, err := os.Stat(filepath.Join(target, "manifest.json")); os.IsNotExist(err) {
				t.Errorf("tier=%s: missing manifest.json", tier)
			}

			// All tiers must have README.md
			if _, err := os.Stat(filepath.Join(target, "README.md")); os.IsNotExist(err) {
				t.Errorf("tier=%s: missing README.md", tier)
			}

			// manifest.json must be valid JSON with correct tier
			content, _ := os.ReadFile(filepath.Join(target, "manifest.json"))
			var manifest map[string]any
			if err := json.Unmarshal(content, &manifest); err != nil {
				t.Errorf("tier=%s: invalid manifest JSON: %v", tier, err)
			}

			addonSection := manifest["addon"].(map[string]any)
			if addonSection["tier"] != string(tier) {
				t.Errorf("tier=%s: manifest tier mismatch: %v", tier, addonSection["tier"])
			}
		})
	}
}
