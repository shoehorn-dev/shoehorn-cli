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
	Slug             string   `json:"slug" yaml:"slug"`
	Name             string   `json:"name" yaml:"name"`
	Version          string   `json:"version" yaml:"version"`
	Created          bool     `json:"created" yaml:"created"`
	Installed        bool     `json:"installed" yaml:"installed"`
	BackendBytes     int      `json:"backendBytes" yaml:"backendBytes"`
	AddedPermissions []string `json:"addedPermissions" yaml:"addedPermissions"`
	Loaded           bool     `json:"loaded" yaml:"loaded"`
	LoadError        string   `json:"loadError" yaml:"loadError"`
	// LimitsLowered says which limits the addon asked for and doesn't get on this server.
	LimitsLowered []string `json:"limitsLowered" yaml:"limitsLowered"`
	// Retired: the addon is out of the marketplace, and publishing left it there.
	Retired bool `json:"retired" yaml:"retired"`
}

// ErrValidateEndpointMissing means the server has no POST /api/v1/marketplace/validate: an API
// older than 0.8.0, which can check an addon only by publishing it.
var ErrValidateEndpointMissing = errors.New("this Shoehorn server has no validate endpoint")

// ManifestProblemsError means the server refused the manifest and listed what is wrong with it,
// one entry per problem.
type ManifestProblemsError struct {
	Problems []string
	// Count is how many problems the manifest has, when the server says. It is more than
	// len(Problems) for a manifest with more problems than one answer lists.
	Count int
}

// Total is how many problems there are: the server's count, and never fewer than are listed.
func (e *ManifestProblemsError) Total() int {
	return max(e.Count, len(e.Problems))
}

// Summary counts the problems: "manifest.json has 3 problems".
func (e *ManifestProblemsError) Summary() string {
	noun := "problems"
	if e.Total() == 1 {
		noun = "problem"
	}
	return fmt.Sprintf("manifest.json has %d %s", e.Total(), noun)
}

func (e *ManifestProblemsError) Error() string {
	text := e.Summary() + ": " + strings.Join(e.Problems, "; ")
	if more := e.Total() - len(e.Problems); more > 0 {
		text += fmt.Sprintf("; and %d more", more)
	}
	return text
}

// AddonValidateResult says what publishing the same manifest and code would store.
type AddonValidateResult struct {
	Slug    string `json:"slug" yaml:"slug"`
	Name    string `json:"name" yaml:"name"`
	Version string `json:"version" yaml:"version"`
	// Created says publishing would create the addon; false means it replaces a published version.
	Created          bool     `json:"created" yaml:"created"`
	BackendBytes     int      `json:"backendBytes" yaml:"backendBytes"`
	AddedPermissions []string `json:"addedPermissions" yaml:"addedPermissions"`
	LimitsLowered    []string `json:"limitsLowered" yaml:"limitsLowered"`
}

// PublishAddon publishes an addon's manifest and backend code in one request, with the
// permissions the publisher accepts on top of the published version's. A nil backend keeps
// the stored code.
func (c *Client) PublishAddon(ctx context.Context, manifest, backend []byte, accept []string) (*AddonPublishResult, error) {
	respBody, err := c.postAddonForm(ctx, "/api/v1/marketplace/publish", ErrPublishEndpointMissing, manifest, backend, accept)
	if err != nil {
		return nil, err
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

// ValidateAddon asks what publishing a manifest and its backend code would do. The server runs
// publish's checks and stores nothing. A refusal comes back as it does from PublishAddon.
func (c *Client) ValidateAddon(ctx context.Context, manifest, backend []byte, accept []string) (*AddonValidateResult, error) {
	respBody, err := c.postAddonForm(ctx, "/api/v1/marketplace/validate", ErrValidateEndpointMissing, manifest, backend, accept)
	if err != nil {
		return nil, err
	}
	var result AddonValidateResult
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	result.Slug = cleanServerText(result.Slug, maxServerCode)
	result.Name = cleanServerText(result.Name, maxServerMessage)
	result.Version = cleanServerText(result.Version, maxServerCode)
	result.AddedPermissions = cleanList(result.AddedPermissions)
	result.LimitsLowered = cleanList(result.LimitsLowered)
	return &result, nil
}

// postAddonForm sends the form publish and validate share (manifest, backend, acceptPermissions)
// and returns the body of a 2xx answer. A server without the path answers missing; added
// permissions and a refused manifest come back as their own errors.
func (c *Client) postAddonForm(ctx context.Context, path string, missing error, manifest, backend []byte, accept []string) ([]byte, error) {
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

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, &body)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if tok := c.GetToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("send the addon: %w", err)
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
		return nil, missing
	case resp.StatusCode == http.StatusConflict:
		if added := permissionsAdded(respBody); added != nil {
			return nil, added
		}
		return nil, parseAPIError(resp.StatusCode, respBody)
	case resp.StatusCode == http.StatusUnprocessableEntity:
		if refused := manifestProblems(respBody); refused != nil {
			return nil, refused
		}
		return nil, parseAPIError(resp.StatusCode, respBody)
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, parseAPIError(resp.StatusCode, respBody)
	}
	return respBody, nil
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

// manifestProblems reads a VALIDATION_ERROR refusal that lists its problems (Shoehorn 0.8.0 and
// later). Each entry is cleaned before it can reach a terminal. Any other body returns nil.
func manifestProblems(body []byte) *ManifestProblemsError {
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Problems     []string `json:"problems"`
				ProblemCount int      `json:"problemCount"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || envelope.Error.Code != "VALIDATION_ERROR" {
		return nil
	}
	problems := envelope.Error.Details.Problems
	if len(problems) > maxAddedPermissions {
		problems = problems[:maxAddedPermissions]
	}
	cleaned := make([]string, 0, len(problems))
	for _, p := range problems {
		if p = cleanServerText(p, maxServerMessage); p != "" {
			cleaned = append(cleaned, p)
		}
	}
	if len(cleaned) == 0 {
		return nil
	}
	return &ManifestProblemsError{Problems: cleaned, Count: envelope.Error.Details.ProblemCount}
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
