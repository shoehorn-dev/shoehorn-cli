package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
)

// ─── Addon Types ──────────────────────────────────────────────────────────────

// Addon represents an installed addon (from marketplace installations).
type Addon struct {
	ID          string `json:"id"`
	Slug        string `json:"itemSlug"`
	Kind        string `json:"itemKind"`
	Version     string `json:"itemVersion"`
	Enabled     bool   `json:"enabled"`
	SyncStatus  string `json:"syncStatus,omitempty"`
	LastSyncAt  string `json:"lastSyncAt,omitempty"`
	LastError   string `json:"lastError,omitempty"`
	InstalledBy string `json:"installedBy,omitempty"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`

	// Addon runtime fields
	AddonStatus string `json:"addonStatus,omitempty"`
	VMMemory    int64  `json:"vmMemoryBytes,omitempty"`

	// LoadError is why a new installation doesn't run (Shoehorn 0.8.0 and later).
	LoadError string `json:"loadError,omitempty"`
}

// AddonLoad says whether a saved change to an addon also runs. The change is saved either way.
type AddonLoad struct {
	Loaded    bool   `json:"loaded"`
	LoadError string `json:"loadError,omitempty"`
}

// AddonRun is one sync of an addon.
type AddonRun struct {
	ID          string `json:"id" yaml:"id"`
	StartedBy   string `json:"startedBy" yaml:"startedBy"`
	RequestedBy string `json:"requestedBy,omitempty" yaml:"requestedBy,omitempty"`
	StartedAt   string `json:"startedAt" yaml:"startedAt"`
	DurationMs  int64  `json:"durationMs" yaml:"durationMs"`
	Outcome     string `json:"outcome" yaml:"outcome"`
	ItemsSynced *int64 `json:"itemsSynced,omitempty" yaml:"itemsSynced,omitempty"`
	Message     string `json:"message,omitempty" yaml:"message,omitempty"`
	Error       string `json:"error,omitempty" yaml:"error,omitempty"`
}

// AddonSync is the answer to a requested sync: its run, or Running when it hasn't ended yet.
type AddonSync struct {
	AddonRun `yaml:",inline"`
	Running  bool `json:"running,omitempty" yaml:"running,omitempty"`
}

// AddonRunFailed is the outcome of a sync that failed.
const AddonRunFailed = "failed"

// AddonStatus represents the runtime status of an addon.
type AddonStatus struct {
	Slug       string `json:"slug"`
	Status     string `json:"status"`
	Enabled    bool   `json:"enabled"`
	LastSyncAt string `json:"lastSyncAt,omitempty"`
	LastError  string `json:"lastError,omitempty"`
	ExecCount  int    `json:"execCount,omitempty"`
	ErrorCount int    `json:"errorCount,omitempty"`
	VMMemory   int64  `json:"vmMemoryBytes,omitempty"`

	// From Shoehorn 0.8.0.
	SyncStatus        string `json:"syncStatus,omitempty"`
	ConsecutiveErrors int    `json:"consecutiveErrors,omitempty"`
	AutoDisabled      bool   `json:"autoDisabled,omitempty"`

	// AddonsOff: the operator turned addons off for the whole install.
	AddonsOff bool `json:"addonsOff,omitempty"`
	// Limits the loaded addon runs with.
	Limits *AddonLimits `json:"limits,omitempty"`
}

// AddonLimits is the most a loaded addon may use.
type AddonLimits struct {
	MemoryMB      int `json:"memoryMb"`
	RouteSeconds  int `json:"routeSeconds"`
	HTTPPerMinute int `json:"httpPerMinute"`
}

// AddonLogEntry represents a single log entry from an addon.
type AddonLogEntry struct {
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Message   string `json:"message"`
}

// MarketplaceItem represents an item in the marketplace catalog (for install).
type MarketplaceItem struct {
	Slug        string `json:"slug"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	AuthorName  string `json:"authorName"`
	Tier        string `json:"tier"`
	Category    string `json:"category"`
	Status      string `json:"status"`
	Verified    bool   `json:"verified"`
	Featured    bool   `json:"featured"`
}

// ─── API Methods ──────────────────────────────────────────────────────────────

// ListInstalledAddons returns all installed marketplace items for the current tenant.
func (c *Client) ListInstalledAddons(ctx context.Context) ([]*Addon, error) {
	var resp struct {
		Installations []Addon `json:"installations"`
	}
	if err := c.Get(ctx, "/api/v1/marketplace/installed", &resp); err != nil {
		return nil, fmt.Errorf("list installed addons: %w", err)
	}

	var addons []*Addon
	for i := range resp.Installations {
		addons = append(addons, &resp.Installations[i])
	}
	return addons, nil
}

// GetAddonStatus returns the runtime status of a specific addon.
func (c *Client) GetAddonStatus(ctx context.Context, slug string) (*AddonStatus, error) {
	var status AddonStatus
	if err := c.Get(ctx, fmt.Sprintf("/api/v1/addons/%s/status", url.PathEscape(slug)), &status); err != nil {
		return nil, fmt.Errorf("get addon status: %w", err)
	}
	return &status, nil
}

// InstallAddon installs a marketplace item by slug.
func (c *Client) InstallAddon(ctx context.Context, slug string) (*Addon, error) {
	body := map[string]string{"slug": slug}
	var addon Addon
	if err := c.Post(ctx, "/api/v1/marketplace/install", body, &addon); err != nil {
		return nil, fmt.Errorf("install addon: %w", err)
	}
	return &addon, nil
}

// UninstallAddon removes an installed addon.
func (c *Client) UninstallAddon(ctx context.Context, slug string) error {
	if err := c.Delete(ctx, fmt.Sprintf("/api/v1/marketplace/%s/uninstall", url.PathEscape(slug))); err != nil {
		return fmt.Errorf("uninstall addon: %w", err)
	}
	return nil
}

// EnableAddon enables a disabled addon, and starts one that was switched off. Servers older than
// 0.8.0 don't say whether it loaded; the answer is empty then.
func (c *Client) EnableAddon(ctx context.Context, slug string) (*AddonLoad, error) {
	var load AddonLoad
	if err := c.Post(ctx, fmt.Sprintf("/api/v1/marketplace/%s/enable", url.PathEscape(slug)), nil, &load); err != nil {
		return nil, fmt.Errorf("enable addon: %w", err)
	}
	return &load, nil
}

// SyncAddon runs an addon's sync now.
func (c *Client) SyncAddon(ctx context.Context, slug string) (*AddonSync, error) {
	var sync AddonSync
	if err := c.Post(ctx, fmt.Sprintf("/api/v1/marketplace/%s/sync", url.PathEscape(slug)), nil, &sync); err != nil {
		return nil, fmt.Errorf("sync addon: %w", err)
	}
	return &sync, nil
}

// ListAddonRuns returns an addon's last syncs, newest first.
func (c *Client) ListAddonRuns(ctx context.Context, slug string, limit int) ([]AddonRun, error) {
	var resp struct {
		Runs []AddonRun `json:"runs"`
	}
	path := fmt.Sprintf("/api/v1/marketplace/%s/runs?limit=%d", url.PathEscape(slug), limit)
	if err := c.Get(ctx, path, &resp); err != nil {
		return nil, fmt.Errorf("list addon runs: %w", err)
	}
	return resp.Runs, nil
}

// DisableAddon disables an addon without uninstalling.
func (c *Client) DisableAddon(ctx context.Context, slug string) error {
	if err := c.Post(ctx, fmt.Sprintf("/api/v1/marketplace/%s/disable", url.PathEscape(slug)), nil, nil); err != nil {
		return fmt.Errorf("disable addon: %w", err)
	}
	return nil
}

// ReloadResult summarizes a bulk addon reload.
type ReloadResult struct {
	Reloaded []string          `json:"reloaded"`
	Failed   map[string]string `json:"failed,omitempty"`
}

// ReloadAddons re-pushes every enabled addon installation for the current
// tenant into the runtime. This is the recovery action for when the
// runtime's view of a tenant's addons has gone stale relative to the
// database -- most notably after an API restart.
func (c *Client) ReloadAddons(ctx context.Context) (*ReloadResult, error) {
	var result ReloadResult
	if err := c.Post(ctx, "/api/v1/marketplace/reload", nil, &result); err != nil {
		return nil, fmt.Errorf("reload addons: %w", err)
	}
	return &result, nil
}

// GetAddonLogs returns recent log entries for an addon.
func (c *Client) GetAddonLogs(ctx context.Context, slug string, limit int) ([]*AddonLogEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	var resp struct {
		Entries []AddonLogEntry `json:"entries"`
	}
	path := fmt.Sprintf("/api/v1/addons/%s/logs?limit=%d", url.PathEscape(slug), limit)
	if err := c.Get(ctx, path, &resp); err != nil {
		return nil, fmt.Errorf("get addon logs: %w", err)
	}

	var entries []*AddonLogEntry
	for i := range resp.Entries {
		entries = append(entries, &resp.Entries[i])
	}
	return entries, nil
}

// ListMarketplaceItems lists available marketplace items (for browsing before install).
func (c *Client) ListMarketplaceItems(ctx context.Context, kind string) ([]*MarketplaceItem, error) {
	path := "/api/v1/marketplace"
	if kind != "" {
		q := url.Values{}
		q.Set("kind", kind)
		path += "?" + q.Encode()
	}
	var resp struct {
		Items []MarketplaceItem `json:"items"`
	}
	if err := c.Get(ctx, path, &resp); err != nil {
		return nil, fmt.Errorf("list marketplace items: %w", err)
	}

	var items []*MarketplaceItem
	for i := range resp.Items {
		items = append(items, &resp.Items[i])
	}
	return items, nil
}

// PublishAddonManifest publishes an addon manifest to the marketplace.
func (c *Client) PublishAddonManifest(ctx context.Context, manifest map[string]any) (*PublishResult, error) {
	var result PublishResult
	if err := c.Post(ctx, "/api/v1/marketplace/import-manifest", manifest, &result); err != nil {
		return nil, fmt.Errorf("publish addon: %w", err)
	}
	return &result, nil
}

// UploadAddonBundle uploads backend and/or frontend bundles for an addon.
func (c *Client) UploadAddonBundle(ctx context.Context, slug string, bundles map[string][]byte) (*BundleUploadResult, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	for fieldName, data := range bundles {
		part, err := writer.CreateFormFile(fieldName, fieldName+".js")
		if err != nil {
			return nil, fmt.Errorf("create form file %s: %w", fieldName, err)
		}
		if _, err := part.Write(data); err != nil {
			return nil, fmt.Errorf("write form file %s: %w", fieldName, err)
		}
	}

	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("close multipart writer: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+fmt.Sprintf("/api/v1/marketplace/%s/bundle", url.PathEscape(slug)), &body)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if tok := c.GetToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("upload bundle: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if int64(len(respBody)) > maxResponseSize {
		return nil, fmt.Errorf("response too large (>%d bytes)", maxResponseSize)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Attempt structured error parsing, fall back to truncated raw body
		// to avoid leaking server internals (matches do() behavior).
		var errResp ErrorResponse
		if err := json.Unmarshal(respBody, &errResp); err == nil && errResp.Error.Message != "" {
			return nil, NewAPIError(resp.StatusCode, errResp.Error.Message, errResp.Error.Code)
		}
		body := string(respBody)
		if len(body) > 200 {
			body = body[:200] + "... (truncated)"
		}
		return nil, NewAPIError(resp.StatusCode, body, "")
	}

	var result BundleUploadResult
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return &result, nil
}

// PublishResult represents the response from publishing an addon manifest.
type PublishResult struct {
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	Created   bool   `json:"created"`
	Installed bool   `json:"installed"`
}

// BundleUploadResult represents the response from uploading addon bundles.
type BundleUploadResult struct {
	Slug     string         `json:"slug"`
	Uploaded map[string]int `json:"uploaded"`
}

// InstallationDetail represents an installed addon's installation record,
// including its current config.
type InstallationDetail struct {
	ItemSlug string          `json:"itemSlug"`
	Enabled  bool            `json:"enabled"`
	Config   json.RawMessage `json:"config"`
}

// GetAddonInstallation returns the full installation record for an addon,
// including its current config -- used to merge new config keys in
// without clobbering the ones already set (UpdateAddonConfig replaces the
// whole config object, it does not merge).
func (c *Client) GetAddonInstallation(ctx context.Context, slug string) (*InstallationDetail, error) {
	var inst InstallationDetail
	if err := c.Get(ctx, fmt.Sprintf("/api/v1/marketplace/installed/%s", url.PathEscape(slug)), &inst); err != nil {
		return nil, fmt.Errorf("get addon installation: %w", err)
	}
	return &inst, nil
}

// UpdateAddonConfig replaces an installed addon's config and pushes the new
// config into the already-running addon instance. This is a full overwrite
// of the stored config, not a merge of individual keys -- callers that want
// to change only some keys should read the current config first
// (GetAddonInstallation) and merge locally.
func (c *Client) UpdateAddonConfig(ctx context.Context, slug string, config json.RawMessage) (*AddonLoad, error) {
	body := map[string]json.RawMessage{"config": config}
	var load AddonLoad
	if err := c.Put(ctx, fmt.Sprintf("/api/v1/marketplace/%s/config", url.PathEscape(slug)), body, &load); err != nil {
		return nil, fmt.Errorf("update addon config: %w", err)
	}
	return &load, nil
}

// The secrets routes: Shoehorn 0.8.0 and later keep an addon's secrets on the marketplace route,
// with what saving its config needs. The admin route is what older servers have, and it still
// takes admin-scoped tokens.
const (
	addonSecretsPath      = "/api/v1/marketplace/%s/secrets"
	adminAddonSecretsPath = "/api/v1/admin/addons/%s/secrets"
)

// addonSecretsCall runs call on the marketplace secrets route, then on the admin route when the
// answer says the server is older (no such route) or the token has admin scopes but not
// marketplace write. An answer about the addon or the key is final.
func (c *Client) addonSecretsCall(slug string, call func(base string) error) error {
	first := call(fmt.Sprintf(addonSecretsPath, url.PathEscape(slug)))
	if !tryAdminSecretsRoute(first) {
		return first
	}
	second := call(fmt.Sprintf(adminAddonSecretsPath, url.PathEscape(slug)))
	if errors.Is(first, ErrForbidden) && errors.Is(second, ErrForbidden) {
		return first // it names the marketplace scope to ask for
	}
	return second
}

func tryAdminSecretsRoute(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.StatusCode {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return apiErr.Code != "ADDON_NOT_INSTALLED"
	case http.StatusForbidden:
		return true
	}
	return false
}

// SetAddonSecret sets or updates one encrypted secret value for an addon.
// Secrets are stored one at a time; there is no batch-set endpoint.
func (c *Client) SetAddonSecret(ctx context.Context, slug, key, value string) error {
	body := map[string]string{"key": key, "value": value}
	if err := c.addonSecretsCall(slug, func(base string) error {
		return c.Put(ctx, base, body, nil)
	}); err != nil {
		return fmt.Errorf("set addon secret %q: %w", key, err)
	}
	return nil
}

// ListAddonSecretKeys returns the names (never the values) of an addon's
// stored secrets.
func (c *Client) ListAddonSecretKeys(ctx context.Context, slug string) ([]string, error) {
	var resp struct {
		Keys []string `json:"keys"`
	}
	if err := c.addonSecretsCall(slug, func(base string) error {
		return c.Get(ctx, base, &resp)
	}); err != nil {
		return nil, fmt.Errorf("list addon secrets: %w", err)
	}
	return resp.Keys, nil
}

// DeleteAddonSecret removes one stored secret value for an addon.
func (c *Client) DeleteAddonSecret(ctx context.Context, slug, key string) error {
	if err := c.addonSecretsCall(slug, func(base string) error {
		return c.Delete(ctx, base+"/"+url.PathEscape(key))
	}); err != nil {
		return fmt.Errorf("delete addon secret %q: %w", key, err)
	}
	return nil
}
