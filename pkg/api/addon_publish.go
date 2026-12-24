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
	"strings"
)

// ErrPublishEndpointMissing means the server has no POST /api/v1/marketplace/publish: an API
// older than 0.8.0. Publish with PublishAddonManifest and UploadAddonBundle there.
var ErrPublishEndpointMissing = errors.New("this Shoehorn server has no publish endpoint")

// maxAddedPermissions caps how many additions a 409 may list, and maxPermissionLength how long
// each one may be, before the CLI prints them.
const (
	maxAddedPermissions = 100
	maxPermissionLength = 300
)

// PermissionsAddedError means the server refused a version that asks for permissions the
// published one doesn't have. Publish again with every entry of Added accepted.
type PermissionsAddedError struct {
	Added []string
}

func (e *PermissionsAddedError) Error() string {
	return "this version asks for permissions the published one doesn't have: " + strings.Join(e.Added, ", ")
}

// AddonPublishResult is the answer to a publish.
type AddonPublishResult struct {
	Slug             string   `json:"slug"`
	Name             string   `json:"name"`
	Version          string   `json:"version"`
	Created          bool     `json:"created"`
	Installed        bool     `json:"installed"`
	BackendBytes     int      `json:"backendBytes"`
	AddedPermissions []string `json:"addedPermissions"`
	Loaded           bool     `json:"loaded"`
	LoadError        string   `json:"loadError"`
	// LimitsLowered says which limits the addon asked for and doesn't get on this server.
	LimitsLowered []string `json:"limitsLowered"`
}

// PublishAddon publishes an addon's manifest and backend code in one request, with the
// permissions the publisher accepts on top of the published version's. A nil backend keeps
// the stored code.
func (c *Client) PublishAddon(ctx context.Context, manifest, backend []byte, accept []string) (*AddonPublishResult, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("manifest", string(manifest)); err != nil {
		return nil, fmt.Errorf("write manifest field: %w", err)
	}
	if backend != nil {
		part, err := writer.CreateFormFile("backend", "addon.js")
		if err != nil {
			return nil, fmt.Errorf("create backend file: %w", err)
		}
		if _, err := part.Write(backend); err != nil {
			return nil, fmt.Errorf("write backend file: %w", err)
		}
	}
	for _, p := range accept {
		if err := writer.WriteField("acceptPermissions", p); err != nil {
			return nil, fmt.Errorf("write acceptPermissions field: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("close multipart writer: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/marketplace/publish", &body)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if tok := c.GetToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("publish addon: %w", err)
	}
	defer func() { _ = resp.Body.Close() }() // the body is read in full below
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if int64(len(respBody)) > maxResponseSize {
		return nil, fmt.Errorf("response too large (>%d bytes)", maxResponseSize)
	}

	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		return nil, ErrPublishEndpointMissing
	case resp.StatusCode == http.StatusConflict:
		if added := permissionsAdded(respBody); added != nil {
			return nil, added
		}
		return nil, parseAPIError(resp.StatusCode, respBody)
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, parseAPIError(resp.StatusCode, respBody)
	}

	var result AddonPublishResult
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	// The CLI prints these, so they are cleaned like error text.
	result.Slug = cleanServerText(result.Slug, maxServerCode)
	result.Name = cleanServerText(result.Name, maxServerMessage)
	result.Version = cleanServerText(result.Version, maxServerCode)
	result.LoadError = cleanServerText(result.LoadError, maxServerMessage)
	result.AddedPermissions = cleanList(result.AddedPermissions)
	result.LimitsLowered = cleanList(result.LimitsLowered)
	return &result, nil
}

// cleanList cleans each server string in a list, caps the list, and drops what ends up empty.
func cleanList(items []string) []string {
	if len(items) > maxAddedPermissions {
		items = items[:maxAddedPermissions]
	}
	cleaned := make([]string, 0, len(items))
	for _, p := range items {
		if p = cleanServerText(p, maxPermissionLength); p != "" {
			cleaned = append(cleaned, p)
		}
	}
	return cleaned
}

// permissionsAdded reads a PERMISSIONS_ADDED refusal. Each entry is cleaned before it can
// reach a terminal. Any other body returns nil.
func permissionsAdded(body []byte) *PermissionsAddedError {
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Added []string `json:"added"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || envelope.Error.Code != "PERMISSIONS_ADDED" {
		return nil
	}
	return &PermissionsAddedError{Added: cleanList(envelope.Error.Details.Added)}
}
