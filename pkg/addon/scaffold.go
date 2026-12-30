// Package addon provides utilities for addon development (scaffold, build, publish).
package addon

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
)

// Tier represents the addon capability tier.
type Tier string

const (
	TierDeclarative Tier = "declarative"
	TierScripted    Tier = "scripted"
)

// ValidTiers is the set of valid tiers.
var ValidTiers = map[Tier]bool{
	TierDeclarative: true,
	TierScripted:    true,
}

// slugRegexp is Shoehorn's rule for an addon's slug: 3 to 64 characters, a lowercase letter first,
// then lowercase letters, digits and hyphens, a letter or a digit last. Shoehorn 0.8.0 checks the
// same rule when it publishes and in the addon's URLs (internal/addonslug there).
var slugRegexp = regexp.MustCompile(`^[a-z][a-z0-9-]{1,62}[a-z0-9]$`)

// minShoehornVersion is the Shoehorn the scaffolded code is written for. A new addon's manifest
// names it, so an older Shoehorn refuses the addon instead of failing when it runs.
const minShoehornVersion = "0.8.0"

// The SDK a new addon depends on. Its versions follow Shoehorn's: 0.8.x is for Shoehorn 0.8, and a
// caret range on a 0.x version stays inside that minor. It is on JSR, and the range is npm's way to
// install a JSR package under its own name: imports and paths say SDKPackage.
const (
	SDKPackage = "@shoehorn-dev/addon-sdk"
	sdkRange   = "npm:@jsr/shoehorn-dev__addon-sdk@^0.8.0"
)

// ScaffoldConfig holds the configuration for scaffolding a new addon.
type ScaffoldConfig struct {
	Name string // Addon slug (kebab-case)
	Tier Tier   // declarative or scripted
	Dir  string // Output directory (defaults to Name)
	// SDK is a folder or a tarball to install the SDK from, in place of the release on JSR: for
	// people working on the SDK, and for everyone until it is published.
	SDK string
}

// ValidateSlug checks if a slug is valid.
func ValidateSlug(slug string) error {
	if !slugRegexp.MatchString(slug) {
		return fmt.Errorf("invalid slug %q: a slug is 3 to 64 characters, a lowercase letter first, then lowercase letters, digits and hyphens, a letter or a digit last", slug)
	}
	return nil
}

// Scaffold creates a new addon project directory.
func Scaffold(cfg ScaffoldConfig) error {
	if err := ValidateSlug(cfg.Name); err != nil {
		return err
	}
	if !ValidTiers[cfg.Tier] {
		return fmt.Errorf("invalid tier %q: use declarative or scripted", cfg.Tier)
	}

	dir := cfg.Dir
	if dir == "" {
		dir = cfg.Name
	}
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("directory %q already exists", dir)
	}

	// Everything that can refuse the scaffold comes before the first file, so a refusal leaves
	// nothing behind.
	files, err := scaffoldFiles(cfg)
	if err != nil {
		return err
	}

	for relPath, content := range files {
		fullPath := filepath.Join(dir, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			return fmt.Errorf("create directory for %s: %w", relPath, err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", relPath, err)
		}
	}
	return nil
}

//go:embed templates
var templates embed.FS

// claudeFile makes Claude Code read AGENTS.md. It skips AGENTS.md when any CLAUDE.md sits above
// the project, and its docs give this import as the way to share one file.
const claudeFile = "@AGENTS.md\n"

// scaffoldSources says which template makes each file of a new addon, by tier. A source that ends
// in .tmpl is filled in; the others are copied.
var scaffoldSources = map[Tier]map[string]string{
	TierScripted: {
		"manifest.json":      "scripted/manifest.json.tmpl",
		"package.json":       "scripted/package.json.tmpl",
		"tsconfig.json":      "scripted/tsconfig.json",
		"esbuild.config.mjs": "scripted/esbuild.config.mjs",
		"src/index.ts":       "scripted/src/index.ts.tmpl",
		"src/index.test.ts":  "scripted/src/index.test.ts.tmpl",
		"AGENTS.md":          "scripted/AGENTS.md.tmpl",
		"README.md":          "scripted/README.md.tmpl",
		".gitignore":         "scripted/gitignore",
		".npmrc":             "scripted/npmrc",
	},
	// A declarative addon is its manifest: there is nothing to install or build.
	TierDeclarative: {
		"manifest.json": "declarative/manifest.json.tmpl",
		"AGENTS.md":     "declarative/AGENTS.md.tmpl",
		"README.md":     "declarative/README.md.tmpl",
	},
}

// scaffoldFiles returns the map of relative path -> file content for the scaffold.
func scaffoldFiles(cfg ScaffoldConfig) (map[string]string, error) {
	sdkSpec, err := sdkDependency(cfg.SDK)
	if err != nil {
		return nil, err
	}
	data := templateData{
		Name:               cfg.Name,
		DisplayName:        slugToDisplayName(cfg.Name),
		MinShoehornVersion: minShoehornVersion,
		SDKPackage:         SDKPackage,
		SDKSpec:            sdkSpec,
	}

	files := map[string]string{"CLAUDE.md": claudeFile}
	for name, source := range scaffoldSources[cfg.Tier] {
		raw, err := templates.ReadFile("templates/" + source)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		content := string(raw)
		if strings.HasSuffix(source, ".tmpl") {
			if content, err = renderTemplate(content, data); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		files[name] = content
	}
	return files, nil
}

// sdkDependency is what package.json says for the SDK: the release range, or the folder or tarball
// the author named, as a path npm reads on every system.
func sdkDependency(path string) (string, error) {
	if path == "" {
		return sdkRange, nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("--sdk %q: %w", path, err)
	}
	if _, err := os.Stat(abs); err != nil {
		return "", fmt.Errorf("--sdk %q: there is no folder or tarball there", path)
	}
	return "file:" + filepath.ToSlash(abs), nil
}

type templateData struct {
	Name               string
	DisplayName        string
	MinShoehornVersion string
	SDKPackage         string
	SDKSpec            string
}

func slugToDisplayName(slug string) string {
	parts := strings.Split(slug, "-")
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}

// templateFuncs has json, which writes a value as JSON: a path in package.json needs its
// quotes and escapes.
var templateFuncs = template.FuncMap{
	"json": func(v any) (string, error) {
		out, err := json.Marshal(v)
		return string(out), err
	},
}

func renderTemplate(tmplStr string, data templateData) (string, error) {
	tmpl, err := template.New("").Funcs(templateFuncs).Parse(tmplStr)
	if err != nil {
		return "", fmt.Errorf("parse template: %w", err)
	}
	var buf strings.Builder
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("render template: %w", err)
	}
	return buf.String(), nil
}
