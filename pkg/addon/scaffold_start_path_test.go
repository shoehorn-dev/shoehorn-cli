package addon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What `shoehorn addon init` makes has to install, type-check, test, build and watch without the
// author fixing anything first (SDK-034, SDK-091). These tests hold each generated file to that.
// The platform's guard (internal/marketplace/scaffold_guard_test.go there) runs the project's own
// scripts and loads the bundle in the real runtime.

func scaffolded(t *testing.T, cfg ScaffoldConfig) map[string]string {
	t.Helper()
	cfg.Dir = filepath.Join(t.TempDir(), cfg.Name)
	if err := Scaffold(cfg); err != nil {
		t.Fatalf("Scaffold(%+v) = %v", cfg, err)
	}
	files := map[string]string{}
	err := filepath.WalkDir(cfg.Dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(cfg.Dir, path)
		files[filepath.ToSlash(rel)] = string(content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func mustHave(t *testing.T, files map[string]string, name string) string {
	t.Helper()
	content, ok := files[name]
	if !ok {
		t.Fatalf("the scaffold has no %s; it has %v", name, keys(files))
	}
	return content
}

func keys(files map[string]string) []string {
	var names []string
	for name := range files {
		names = append(names, name)
	}
	return names
}

type packageJSON struct {
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

func readPackage(t *testing.T, files map[string]string) packageJSON {
	t.Helper()
	var pkg packageJSON
	if err := json.Unmarshal([]byte(mustHave(t, files, "package.json")), &pkg); err != nil {
		t.Fatalf("package.json: %v", err)
	}
	return pkg
}

func TestScaffold_Scripted_DependsOnTheSDK(t *testing.T) {
	pkg := readPackage(t, scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierScripted}))

	if got := pkg.DevDependencies["@shoehorn-dev/addon-sdk"]; got != "npm:@jsr/shoehorn-dev__addon-sdk@^0.8.0" {
		t.Errorf("the SDK dependency is %q, want the SDK for Shoehorn 0.8 from JSR, under its own name", got)
	}
	for _, tool := range []string{"esbuild", "typescript", "vitest"} {
		if pkg.DevDependencies[tool] == "" {
			t.Errorf("package.json has no %s", tool)
		}
	}
	for script, want := range map[string]string{
		"build":     "node esbuild.config.mjs",
		"dev":       "node esbuild.config.mjs --watch",
		"typecheck": "tsc --noEmit",
		"test":      "vitest run",
	} {
		if pkg.Scripts[script] != want {
			t.Errorf("script %s is %q, want %q", script, pkg.Scripts[script], want)
		}
	}
}

// Until the SDK is on JSR, and for people working on the SDK itself, the dependency can be a
// folder or a tarball.
func TestScaffold_Scripted_SDKFromAPath(t *testing.T) {
	sdk := filepath.Join(t.TempDir(), "shoehorn sdk")
	if err := os.MkdirAll(sdk, 0o755); err != nil {
		t.Fatal(err)
	}
	pkg := readPackage(t, scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierScripted, SDK: sdk}))

	got := pkg.DevDependencies["@shoehorn-dev/addon-sdk"]
	want := "file:" + filepath.ToSlash(sdk)
	if got != want {
		t.Errorf("the SDK dependency is %q, want %q", got, want)
	}
	if strings.Contains(got, `\`) {
		t.Errorf("the SDK dependency %q has a backslash: npm reads it as an escape", got)
	}
}

// npm, and older pnpm and Yarn, find JSR's packages only when the project says where they are.
func TestScaffold_Scripted_NamesJSRsRegistry(t *testing.T) {
	got := mustHave(t, scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierScripted}), ".npmrc")
	if strings.TrimSpace(got) != "@jsr:registry=https://npm.jsr.io" {
		t.Errorf(".npmrc is %q, want only JSR's registry", got)
	}
	if _, ok := scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierDeclarative})[".npmrc"]; ok {
		t.Error("a declarative addon installs nothing and has an .npmrc")
	}
}

func TestScaffold_SDKPathHasToExist(t *testing.T) {
	target := filepath.Join(t.TempDir(), "my-addon")
	err := Scaffold(ScaffoldConfig{Name: "my-addon", Tier: TierScripted, Dir: target, SDK: filepath.Join(t.TempDir(), "nowhere")})

	if err == nil || !strings.Contains(err.Error(), "--sdk") {
		t.Errorf("Scaffold() = %v, want it to name the --sdk path that isn't there", err)
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Errorf("a refused scaffold left %s behind", target)
	}
}

// The types are the SDK's. A hand-written ctx type in the scaffold went stale once already: it had
// no secrets, no state and no upsertMany.
func TestScaffold_Scripted_CodeUsesTheSDKsTypes(t *testing.T) {
	code := mustHave(t, scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierScripted}), "src/index.ts")

	if !strings.Contains(code, "from '@shoehorn-dev/addon-sdk/backend'") {
		t.Error("src/index.ts doesn't import its types from the SDK")
	}
	for _, own := range []string{"declare const ctx", "interface RouteRequest", "interface RouteResponse"} {
		if strings.Contains(code, own) {
			t.Errorf("src/index.ts declares %q itself; the SDK has it", own)
		}
	}
	for _, handler := range []string{"export function handleRoute(", "export function sync(): SyncResult"} {
		if !strings.Contains(code, handler) {
			t.Errorf("src/index.ts has no %q", handler)
		}
	}
	if !strings.Contains(code, "success: true") {
		t.Error("sync doesn't return a SyncResult with success")
	}
}

func TestScaffold_Scripted_HasARealTest(t *testing.T) {
	test := mustHave(t, scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierScripted}), "src/index.test.ts")

	for _, want := range []string{
		"from '@shoehorn-dev/addon-sdk/testing'",
		"createMockCtx({ manifest })",
		"from '../manifest.json'",
		"handleRoute(",
		"sync()",
		"expect(",
		"'my-addon'",
	} {
		if !strings.Contains(test, want) {
			t.Errorf("src/index.test.ts has no %q", want)
		}
	}
	if strings.Contains(test, "//   expect") || strings.Contains(test, "// expect") {
		t.Error("the test's assertions are commented out")
	}
}

// `build()` with --watch on the command line builds once and exits (SDK-091). Watching is
// context() and watch().
func TestScaffold_Scripted_DevScriptWatches(t *testing.T) {
	config := mustHave(t, scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierScripted}), "esbuild.config.mjs")

	for _, want := range []string{"await context(", ".watch()", "await build(", "logLevel: 'info'", "dist/addon.js"} {
		if !strings.Contains(config, want) {
			t.Errorf("esbuild.config.mjs has no %q", want)
		}
	}
	if strings.Contains(config, "Watching for changes") {
		t.Error("esbuild.config.mjs still prints that it watches instead of letting esbuild say what it does")
	}
	watchBranch := config[strings.Index(config, "if (watch)"):]
	if end := strings.Index(watchBranch, "} else {"); end < 0 || strings.Contains(watchBranch[:end], "build(") {
		t.Error("the watch branch calls build(), which returns and lets the script end")
	}
}

// The type check knows the sandbox: no DOM and no Node types, so fetch or process in addon code is
// an error before it is a failed run.
func TestScaffold_Scripted_TypeCheckKnowsTheSandbox(t *testing.T) {
	var tsconfig struct {
		Files           []string `json:"files"`
		CompilerOptions struct {
			Lib               []string `json:"lib"`
			Types             []string `json:"types"`
			Strict            bool     `json:"strict"`
			NoEmit            bool     `json:"noEmit"`
			ResolveJSONModule bool     `json:"resolveJsonModule"`
		} `json:"compilerOptions"`
	}
	raw := mustHave(t, scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierScripted}), "tsconfig.json")
	if err := json.Unmarshal([]byte(raw), &tsconfig); err != nil {
		t.Fatalf("tsconfig.json: %v", err)
	}
	opts := tsconfig.CompilerOptions
	if len(opts.Lib) != 1 || opts.Lib[0] != "ES2020" {
		t.Errorf("lib is %v, want only ES2020: the DOM isn't in the sandbox", opts.Lib)
	}
	// ctx is a global, and the package can't declare one from a module on JSR.
	if want := "node_modules/@shoehorn-dev/addon-sdk/globals.d.ts"; len(tsconfig.Files) != 1 || tsconfig.Files[0] != want {
		t.Errorf("files is %v, want %s: nothing else declares ctx", tsconfig.Files, want)
	}
	if opts.Types == nil || len(opts.Types) != 0 {
		t.Errorf("types is %v, want an empty list: Node's globals aren't in the sandbox", opts.Types)
	}
	if !opts.Strict || !opts.NoEmit || !opts.ResolveJSONModule {
		t.Errorf("tsconfig is %+v, want strict, noEmit and resolveJsonModule", opts)
	}
}

func TestScaffold_Scripted_ManifestNamesItsSchemaAndItsSync(t *testing.T) {
	var manifest struct {
		Schema string `json:"$schema"`
		Addon  struct {
			Sync struct {
				Schedule string `json:"schedule"`
				Function string `json:"function"`
			} `json:"sync"`
		} `json:"addon"`
	}
	raw := mustHave(t, scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierScripted}), "manifest.json")
	if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
		t.Fatalf("manifest.json: %v", err)
	}
	if want := "./node_modules/@shoehorn-dev/addon-sdk/manifest.schema.json"; manifest.Schema != want {
		t.Errorf("$schema is %q, want %q", manifest.Schema, want)
	}
	if manifest.Addon.Sync.Function != "sync" || manifest.Addon.Sync.Schedule == "" {
		t.Errorf("addon.sync is %+v, want the sync function the code defines, on a schedule", manifest.Addon.Sync)
	}
}

// A declarative addon installs nothing, so it has no schema file to name and no code to sync.
func TestScaffold_Declarative_ManifestHasNoSchemaOrSync(t *testing.T) {
	raw := mustHave(t, scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierDeclarative}), "manifest.json")
	if strings.Contains(raw, "$schema") || strings.Contains(raw, `"sync"`) {
		t.Errorf("a declarative manifest names a schema or a sync:\n%s", raw)
	}
}

func TestScaffold_ShipsGuidanceForAssistants(t *testing.T) {
	for _, tier := range []Tier{TierScripted, TierDeclarative} {
		files := scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: tier})

		// Claude Code skips AGENTS.md when a CLAUDE.md is anywhere above the project, so the
		// scaffold has one of its own that pulls AGENTS.md in.
		if got := strings.TrimSpace(mustHave(t, files, "CLAUDE.md")); got != "@AGENTS.md" {
			t.Errorf("%s: CLAUDE.md is %q, want only the import of AGENTS.md", tier, got)
		}
		guide := mustHave(t, files, "AGENTS.md")
		for _, want := range []string{"# My Addon", "shoehorn addon publish", "manifest.json"} {
			if !strings.Contains(guide, want) {
				t.Errorf("%s: AGENTS.md has no %q", tier, want)
			}
		}
		if strings.Contains(guide, "{{") {
			t.Errorf("%s: AGENTS.md has an unfilled template field", tier)
		}
	}

	guide := mustHave(t, scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierScripted}), "AGENTS.md")
	for _, want := range []string{
		"npm run typecheck", "npm test", "npm run build", "shoehorn addon dev", "shoehorn addon validate",
		"node_modules/@shoehorn-dev/addon-sdk/ADDON_GUIDE.md",
		"node_modules/@shoehorn-dev/addon-sdk/src/backend/types.ts",
		"node_modules/@shoehorn-dev/addon-sdk/src/backend/limits.ts",
		"node_modules/@shoehorn-dev/addon-sdk/manifest.schema.json",
		"`my-addon:`",
		"ctx.secrets.get",
		"synchronous",
		"never at the top of the file",
		"`ctx.state`",
	} {
		if !strings.Contains(guide, want) {
			t.Errorf("AGENTS.md has no %q", want)
		}
	}
}

func TestScaffold_ReadmeNamesWhatThereIs(t *testing.T) {
	readme := mustHave(t, scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierScripted}), "README.md")

	if strings.Contains(readme, "handleRequest") {
		t.Error("README.md names handleRequest: the handler is handleRoute")
	}
	for _, want := range []string{"handleRoute", "npm install", "npm test", "shoehorn addon dev", "shoehorn addon publish", "src/index.test.ts"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.md has no %q", want)
		}
	}
}

func TestScaffold_Scripted_IgnoresWhatIsBuiltOrInstalled(t *testing.T) {
	ignore := mustHave(t, scaffolded(t, ScaffoldConfig{Name: "my-addon", Tier: TierScripted}), ".gitignore")
	for _, want := range []string{"node_modules/", "dist/"} {
		if !strings.Contains(ignore, want) {
			t.Errorf(".gitignore has no %q", want)
		}
	}
}

// The slug reaches the files that name it, whatever the slug.
func TestScaffold_TheSlugIsEverywhereItBelongs(t *testing.T) {
	for _, slug := range []string{"abc", "tracker-sync", "a1-b2-c3", strings.Repeat("x", 64)} {
		files := scaffolded(t, ScaffoldConfig{Name: slug, Tier: TierScripted})
		for _, name := range []string{"manifest.json", "package.json", "src/index.test.ts", "AGENTS.md"} {
			if !strings.Contains(files[name], slug) {
				t.Errorf("%s: %s doesn't name the slug", slug, name)
			}
		}
		for name, content := range files {
			if strings.Contains(content, "{{") || strings.Contains(content, "<no value>") {
				t.Errorf("%s: %s has an unfilled template field", slug, name)
			}
		}
	}
}
