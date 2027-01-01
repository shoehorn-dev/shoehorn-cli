package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
)

// ─── Addon Types ──────────────────────────────────────────────────────────────

// Addon represents an installed addon (from marketplace installations).
type Addon struct {
	ID         string `json:"id" yaml:"id"`
	Slug       string `json:"itemSlug" yaml:"itemSlug"`
	Kind       string `json:"itemKind" yaml:"itemKind"`
	Version    string `json:"itemVersion" yaml:"itemVersion"`
	Enabled    bool   `json:"enabled" yaml:"enabled"`
	SyncStatus string `json:"syncStatus,omitempty" yaml:"syncStatus,omitempty"`
	LastSyncAt string `json:"lastSyncAt,omitempty" yaml:"lastSyncAt,omitempty"`
	// LastSuccessAt is the newest sync that was ok (Shoehorn 0.8.0 and later).
	LastSuccessAt string `json:"lastSuccessAt,omitempty" yaml:"lastSuccessAt,omitempty"`
	LastError     string `json:"lastError,omitempty" yaml:"lastError,omitempty"`
	InstalledBy   string `json:"installedBy,omitempty" yaml:"installedBy,omitempty"`
	CreatedAt     string `json:"createdAt" yaml:"createdAt"`
	UpdatedAt     string `json:"updatedAt" yaml:"updatedAt"`

	// Addon runtime fields
	AddonStatus string `json:"addonStatus,omitempty" yaml:"addonStatus,omitempty"`
	VMMemory    int64  `json:"vmMemoryBytes,omitempty" yaml:"vmMemoryBytes,omitempty"`

	// LoadError is why a new installation doesn't run (Shoehorn 0.8.0 and later).
	LoadError string `json:"loadError,omitempty" yaml:"loadError,omitempty"`
	// Retired: the addon is out of the marketplace. It keeps running here.
	Retired bool `json:"retired,omitempty" yaml:"retired,omitempty"`
	// WebhookPath is where services that sign their webhooks deliver. Empty when it takes none.
	WebhookPath string `json:"webhookPath,omitempty" yaml:"webhookPath,omitempty"`

	// What an addon is called, when it syncs and how its last sync ended (Shoehorn 0.8.0 and
	// later). LastSyncReason is one of the words of AddonRun.Reason; LastSyncErrorCode the kind of
	// the error it threw.
	Name              string `json:"name,omitempty" yaml:"name,omitempty"`
	Schedule          string `json:"schedule,omitempty" yaml:"schedule,omitempty"`
	LastSyncReason    string `json:"lastSyncReason,omitempty" yaml:"lastSyncReason,omitempty"`
	LastSyncErrorCode string `json:"lastSyncErrorCode,omitempty" yaml:"lastSyncErrorCode,omitempty"`
	LastSyncItems     *int64 `json:"lastSyncItems,omitempty" yaml:"lastSyncItems,omitempty"`
}

// AddonLoad says whether a saved change to an addon also runs. The change is saved either way.
type AddonLoad struct {
	Loaded    bool   `json:"loaded" yaml:"loaded"`
	LoadError string `json:"loadError,omitempty" yaml:"loadError,omitempty"`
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
	// Reason is how a failed run failed: threw, timed_out, crashed or reported, or, when it wasn't
	// the addon's doing, stopped, lost, no_room or internal. ErrorCode is the kind of the error it
	// threw (UPSTREAM, PERMISSION_DENIED, ...). Shoehorn 0.8.0 and later.
	Reason    string `json:"reason,omitempty" yaml:"reason,omitempty"`
	ErrorCode string `json:"errorCode,omitempty" yaml:"errorCode,omitempty"`
}

// AddonSync is the answer to a requested sync: its run, or Running when it hasn't ended yet.
type AddonSync struct {
	AddonRun `yaml:",inline"`
	Running  bool `json:"running,omitempty" yaml:"running,omitempty"`
}

// The outcomes of a sync that this CLI knows. A later Shoehorn can have more: only AddonRunOK is a
// success.
const (
	AddonRunOK      = "ok"
	AddonRunFailed  = "failed"
	AddonRunRunning = "running"
)

// AddonRunLost is the reason of a run that was cut off when Shoehorn went down. Nobody knows when it
// ended, so its DurationMs says nothing.
const AddonRunLost = "lost"

// AddonStatus represents the runtime status of an addon.
type AddonStatus struct {
	Slug       string `json:"slug" yaml:"slug"`
	Status     string `json:"status" yaml:"status"`
	Enabled    bool   `json:"enabled" yaml:"enabled"`
	LastSyncAt string `json:"lastSyncAt,omitempty" yaml:"lastSyncAt,omitempty"`
	// LastSuccessAt is the newest sync that was ok (Shoehorn 0.8.0 and later).
	LastSuccessAt string `json:"lastSuccessAt,omitempty" yaml:"lastSuccessAt,omitempty"`
	LastError     string `json:"lastError,omitempty" yaml:"lastError,omitempty"`
	ExecCount     int    `json:"execCount,omitempty" yaml:"execCount,omitempty"`
	ErrorCount    int    `json:"errorCount,omitempty" yaml:"errorCount,omitempty"`
	VMMemory      int64  `json:"vmMemoryBytes,omitempty" yaml:"vmMemoryBytes,omitempty"`

	// From Shoehorn 0.8.0.
	SyncStatus        string `json:"syncStatus,omitempty" yaml:"syncStatus,omitempty"`
	ConsecutiveErrors int    `json:"consecutiveErrors,omitempty" yaml:"consecutiveErrors,omitempty"`
	AutoDisabled      bool   `json:"autoDisabled,omitempty" yaml:"autoDisabled,omitempty"`

	// AddonsOff: the operator turned addons off for the whole install.
	AddonsOff bool `json:"addonsOff,omitempty" yaml:"addonsOff,omitempty"`
	// Limits the loaded addon runs with.
	Limits *AddonLimits `json:"limits,omitempty" yaml:"limits,omitempty"`

	// AddonStatus is the stored status every API pod agrees on: running, error, stopped,
	// switched_off or loading. Status above is what the pod that answered runs. From Shoehorn 0.8.0.
	AddonStatus string `json:"addonStatus,omitempty" yaml:"addonStatus,omitempty"`
	// From the addon's installation, added by the status command so a script reads one document.
	Name              string `json:"name,omitempty" yaml:"name,omitempty"`
	Version           string `json:"version,omitempty" yaml:"version,omitempty"`
	Schedule          string `json:"schedule,omitempty" yaml:"schedule,omitempty"`
	LastSyncReason    string `json:"lastSyncReason,omitempty" yaml:"lastSyncReason,omitempty"`
	LastSyncErrorCode string `json:"lastSyncErrorCode,omitempty" yaml:"lastSyncErrorCode,omitempty"`
	LastSyncItems     *int64 `json:"lastSyncItems,omitempty" yaml:"lastSyncItems,omitempty"`
	// Retired: the addon is out of the marketplace. It keeps running here.
	Retired bool `json:"retired,omitempty" yaml:"retired,omitempty"`
	// WebhookPath is where services that sign their webhooks deliver. Empty when it takes none.
	WebhookPath string `json:"webhookPath,omitempty" yaml:"webhookPath,omitempty"`
}

// AddonLimits is the most a loaded addon may use.
type AddonLimits struct {
	MemoryMB      int `json:"memoryMb" yaml:"memoryMb"`
	RouteSeconds  int `json:"routeSeconds" yaml:"routeSeconds"`
	HTTPPerMinute int `json:"httpPerMinute" yaml:"httpPerMinute"`
}

// AddonLogEntry represents a single log entry from an addon.
type AddonLogEntry struct {
	Timestamp string `json:"timestamp" yaml:"timestamp"`
	Level     string `json:"level" yaml:"level"`
	Message   string `json:"message" yaml:"message"`
	// Fields is what the line keeps of the fields the addon passed. FieldsLeftOut is true when it
	// passed fields that couldn't be written as JSON. Shoehorn 0.8.0 and later.
	Fields        map[string]any `json:"fields,omitempty" yaml:"fields,omitempty"`
	FieldsLeftOut bool           `json:"fieldsLeftOut,omitempty" yaml:"fieldsLeftOut,omitempty"`
	// RunID is the sync run that wrote the line, as `addon runs` names it, and RequestID the
	// request of a route or webhook call. A line from outside a run has neither. Shoehorn 0.8.0
	// and later.
	RunID     string `json:"runId,omitempty" yaml:"runId,omitempty"`
	RequestID string `json:"requestId,omitempty" yaml:"requestId,omitempty"`
}

// MarketplaceItem represents an item in the marketplace catalog (for install).
type MarketplaceItem struct {
	Slug        string `json:"slug" yaml:"slug"`
	Kind        string `json:"kind" yaml:"kind"`
	Name        string `json:"name" yaml:"name"`
	Version     string `json:"version" yaml:"version"`
	Description string `json:"description" yaml:"description"`
	AuthorName  string `json:"authorName" yaml:"authorName"`
	Tier        string `json:"tier" yaml:"tier"`
	Category    string `json:"category" yaml:"category"`
	Status      string `json:"status" yaml:"status"`
	Verified    bool   `json:"verified" yaml:"verified"`
	Featured    bool   `json:"featured" yaml:"featured"`
	// Permissions is what an addon may do once it is installed. Only GetMarketplaceItem has it, from
	// Shoehorn 0.8.0 on.
	Permissions []string `json:"permissions,omitempty" yaml:"permissions,omitempty"`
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

	// Never nil: a script reads [] for nothing installed, not null.
	addons := make([]*Addon, 0, len(resp.Installations))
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

// GetInstalledAddon returns the caller's installation of one addon.
func (c *Client) GetInstalledAddon(ctx context.Context, slug string) (*Addon, error) {
	var inst Addon
	if err := c.Get(ctx, fmt.Sprintf("/api/v1/marketplace/installed/%s", url.PathEscape(slug)), &inst); err != nil {
		return nil, fmt.Errorf("get installed addon: %w", err)
	}
	return &inst, nil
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

// ItemChange is one recorded change to a marketplace item: who did what, and when.
type ItemChange struct {
	ID                 string   `json:"id" yaml:"id"`
	Change             string   `json:"change" yaml:"change"`
	At                 string   `json:"at" yaml:"at"`
	By                 string   `json:"by" yaml:"by"`
	ByType             string   `json:"byType" yaml:"byType"`
	ActorEmail         string   `json:"actorEmail,omitempty" yaml:"actorEmail,omitempty"`
	Slug               string   `json:"slug" yaml:"slug"`
	Kind               string   `json:"kind,omitempty" yaml:"kind,omitempty"`
	Version            string   `json:"version,omitempty" yaml:"version,omitempty"`
	PreviousVersion    string   `json:"previousVersion,omitempty" yaml:"previousVersion,omitempty"`
	CodeSHA256         string   `json:"codeSha256,omitempty" yaml:"codeSha256,omitempty"`
	PreviousCodeSHA256 string   `json:"previousCodeSha256,omitempty" yaml:"previousCodeSha256,omitempty"`
	FrontendSHA256     string   `json:"frontendSha256,omitempty" yaml:"frontendSha256,omitempty"`
	PreviousFrontend   string   `json:"previousFrontendSha256,omitempty" yaml:"previousFrontendSha256,omitempty"`
	AddedPermissions   []string `json:"addedPermissions,omitempty" yaml:"addedPermissions,omitempty"`
	ConfigKeys         []string `json:"configKeys,omitempty" yaml:"configKeys,omitempty"`
	MoreConfigKeys     int      `json:"moreConfigKeys,omitempty" yaml:"moreConfigKeys,omitempty"`
	SecretKey          string   `json:"secretKey,omitempty" yaml:"secretKey,omitempty"`
	SecretsRemoved     int64    `json:"secretsRemoved,omitempty" yaml:"secretsRemoved,omitempty"`
	EntitiesRemoved    int      `json:"entitiesRemoved,omitempty" yaml:"entitiesRemoved,omitempty"`
	DocumentsRemoved   int64    `json:"documentsRemoved,omitempty" yaml:"documentsRemoved,omitempty"`
}

// ListItemChanges returns who changed a marketplace item, newest first, and whether there are
// older changes than these.
func (c *Client) ListItemChanges(ctx context.Context, slug string, limit int) ([]ItemChange, bool, error) {
	var resp struct {
		Changes []ItemChange `json:"changes"`
		HasMore bool         `json:"hasMore"`
	}
	path := fmt.Sprintf("/api/v1/marketplace/%s/changes?limit=%d", url.PathEscape(slug), limit)
	if err := c.Get(ctx, path, &resp); err != nil {
		return nil, false, fmt.Errorf("list changes: %w", err)
	}
	return resp.Changes, resp.HasMore, nil
}

// AddonRead is one question an addon answers, as its manifest names it.
type AddonRead struct {
	Name        string           `json:"name" yaml:"name"`
	Description string           `json:"description" yaml:"description"`
	Params      []AddonReadParam `json:"params" yaml:"params"`
}

// AddonReadParam is one parameter of a read. Every value is text.
type AddonReadParam struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description" yaml:"description"`
	Required    bool   `json:"required" yaml:"required"`
}

// ListAddonReads returns what an addon can be asked, by name. An addon that names nothing gives an
// empty list, and so does a server older than 0.8.0.
func (c *Client) ListAddonReads(ctx context.Context, slug string) ([]AddonRead, error) {
	var item struct {
		Manifest struct {
			Addon struct {
				Reads map[string]struct {
					Description string                    `json:"description"`
					Params      map[string]AddonReadParam `json:"params"`
				} `json:"reads"`
			} `json:"addon"`
		} `json:"manifest"`
	}
	if err := c.Get(ctx, "/api/v1/marketplace/"+url.PathEscape(slug), &item); err != nil {
		return nil, fmt.Errorf("list an addon's reads: %w", err)
	}
	named := item.Manifest.Addon.Reads
	reads := make([]AddonRead, 0, len(named))
	for _, name := range slices.Sorted(maps.Keys(named)) {
		params := make([]AddonReadParam, 0, len(named[name].Params))
		for _, param := range slices.Sorted(maps.Keys(named[name].Params)) {
			p := named[name].Params[param]
			p.Name = param
			params = append(params, p)
		}
		reads = append(reads, AddonRead{Name: name, Description: named[name].Description, Params: params})
	}
	return reads, nil
}

// AskAddon asks an installed addon one of its reads and returns the answer, which is any JSON.
func (c *Client) AskAddon(ctx context.Context, slug, read string, params map[string]string) (json.RawMessage, error) {
	query := make(url.Values, len(params))
	for name, value := range params {
		query.Set(name, value)
	}
	path := fmt.Sprintf("/api/v1/marketplace/%s/reads/%s", url.PathEscape(slug), url.PathEscape(read))
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var resp struct {
		Answer json.RawMessage `json:"answer"`
	}
	// Once: every try runs the addon, and one that threw throws again.
	if err := c.doOnce(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, fmt.Errorf("ask addon: %w", err)
	}
	return resp.Answer, nil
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
	Reloaded []string          `json:"reloaded" yaml:"reloaded"`
	Failed   map[string]string `json:"failed,omitempty" yaml:"failed,omitempty"`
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

// ErrAddonNotLoaded is the answer for the logs of an addon Shoehorn doesn't run: it isn't
// installed, is disabled, or didn't load. It has no log, which isn't the same as an empty one.
var ErrAddonNotLoaded = errors.New("the addon isn't loaded")

// GetAddonLogs returns the newest log entries of an addon, oldest first: limit of them, or the
// 100 a pod keeps when limit is 0. Shoehorn before 0.8.0 ignores the limit it is sent, so the
// newest are kept here too. From 0.8.0 Shoehorn says when the addon isn't loaded, and that comes
// back as ErrAddonNotLoaded.
func (c *Client) GetAddonLogs(ctx context.Context, slug string, limit int) ([]*AddonLogEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	var resp struct {
		Entries []AddonLogEntry `json:"entries"`
		Loaded  *bool           `json:"loaded"`
	}
	path := fmt.Sprintf("/api/v1/addons/%s/logs?limit=%d", url.PathEscape(slug), limit)
	if err := c.Get(ctx, path, &resp); err != nil {
		return nil, fmt.Errorf("get addon logs: %w", err)
	}
	if resp.Loaded != nil && !*resp.Loaded {
		return nil, ErrAddonNotLoaded
	}

	if len(resp.Entries) > limit {
		resp.Entries = resp.Entries[len(resp.Entries)-limit:]
	}
	entries := make([]*AddonLogEntry, 0, len(resp.Entries))
	for i := range resp.Entries {
		entries = append(entries, &resp.Entries[i])
	}
	return entries, nil
}

// ItemRetired is the status of an item that was taken out of the marketplace.
const ItemRetired = "deprecated"

// ItemState is where an item stands after a retire or a restore.
type ItemState struct {
	Slug   string `json:"slug" yaml:"slug"`
	Status string `json:"status" yaml:"status"`
}

// RetireItem takes an item out of the marketplace. It keeps running where it is installed.
func (c *Client) RetireItem(ctx context.Context, slug string) (*ItemState, error) {
	return c.setItemState(ctx, slug, "retire")
}

// RestoreItem brings a retired item back to the marketplace.
func (c *Client) RestoreItem(ctx context.Context, slug string) (*ItemState, error) {
	return c.setItemState(ctx, slug, "restore")
}

func (c *Client) setItemState(ctx context.Context, slug, act string) (*ItemState, error) {
	var state ItemState
	if err := c.Post(ctx, fmt.Sprintf("/api/v1/marketplace/%s/%s", url.PathEscape(slug), act), nil, &state); err != nil {
		return nil, fmt.Errorf("%s addon: %w", act, err)
	}
	return &state, nil
}

// ErrMayNotListRetired means the server answered with the marketplace itself: only people who
// publish get the retired items.
var ErrMayNotListRetired = errors.New("listing retired addons takes the marketplace:admin permission")

// ListRetiredItems lists the items that were taken out of the marketplace.
func (c *Client) ListRetiredItems(ctx context.Context, kind string) ([]*MarketplaceItem, error) {
	items, err := c.listItems(ctx, kind, ItemRetired)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.Status != ItemRetired {
			return nil, ErrMayNotListRetired
		}
	}
	return items, nil
}

// GetMarketplaceItem returns one item of the marketplace.
func (c *Client) GetMarketplaceItem(ctx context.Context, slug string) (*MarketplaceItem, error) {
	var item MarketplaceItem
	if err := c.Get(ctx, "/api/v1/marketplace/"+url.PathEscape(slug), &item); err != nil {
		return nil, fmt.Errorf("get marketplace item: %w", err)
	}
	return &item, nil
}

// ListMarketplaceItems lists available marketplace items (for browsing before install).
func (c *Client) ListMarketplaceItems(ctx context.Context, kind string) ([]*MarketplaceItem, error) {
	return c.listItems(ctx, kind, "")
}

func (c *Client) listItems(ctx context.Context, kind, status string) ([]*MarketplaceItem, error) {
	// The marketplace answers a page at a time. The pages are followed by what came back and not
	// by the limit the answer reports: before 0.8.0 that was the limit the request sent.
	items := make([]*MarketplaceItem, 0)
	for range marketplaceMaxPages {
		q := url.Values{}
		if kind != "" {
			q.Set("kind", kind)
		}
		if status != "" {
			q.Set("status", status)
		}
		q.Set("limit", strconv.Itoa(marketplacePageSize))
		q.Set("offset", strconv.Itoa(len(items)))
		var resp struct {
			Items      []MarketplaceItem `json:"items"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		if err := c.Get(ctx, "/api/v1/marketplace?"+q.Encode(), &resp); err != nil {
			return nil, fmt.Errorf("list marketplace items: %w", err)
		}
		for i := range resp.Items {
			items = append(items, &resp.Items[i])
		}
		if len(resp.Items) == 0 || len(items) >= resp.Pagination.Total {
			break
		}
	}
	return items, nil
}

// How the marketplace is read: the largest page the server gives, and at most this many of them.
const (
	marketplacePageSize = 100
	marketplaceMaxPages = 50
)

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
	Slug      string `json:"slug" yaml:"slug"`
	Name      string `json:"name" yaml:"name"`
	Created   bool   `json:"created" yaml:"created"`
	Installed bool   `json:"installed" yaml:"installed"`
}

// BundleUploadResult represents the response from uploading addon bundles.
type BundleUploadResult struct {
	Slug     string         `json:"slug" yaml:"slug"`
	Uploaded map[string]int `json:"uploaded" yaml:"uploaded"`
}

// InstallationDetail represents an installed addon's installation record,
// including its current config.
type InstallationDetail struct {
	ItemSlug string          `json:"itemSlug" yaml:"itemSlug"`
	Enabled  bool            `json:"enabled" yaml:"enabled"`
	Config   json.RawMessage `json:"config" yaml:"config"`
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
