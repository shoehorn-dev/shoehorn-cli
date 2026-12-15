package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListGitOpsResources_WorkloadsFilter(t *testing.T) {
	var gotQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"resources": []any{}})
	}))
	defer server.Close()
	client := NewClient(server.URL)

	if _, err := client.ListGitOpsResources(context.Background(), ListGitOpsResourcesOpts{Workloads: "none"}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if gotQuery != "limit=100&workloads=none" {
		t.Errorf("query = %q, want limit=100&workloads=none", gotQuery)
	}

	if _, err := client.ListGitOpsResources(context.Background(), ListGitOpsResourcesOpts{Tool: "argocd"}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if gotQuery != "limit=100&tool=argocd" {
		t.Errorf("query = %q, want only tool=argocd when workloads isn't set", gotQuery)
	}
}

func TestListGitOpsResources_DecodesNoWorkloads(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"resources":[{"id":"g1","name":"leaktest-directory","no_workloads":{
			"reason":"not_deployed",
			"missing":[{"kind":"Deployment","namespace":"leaktest-never-created","name":"guestbook-ui"}],
			"missing_total":1,"kinds":["Deployment"],"namespace":"leaktest-never-created"}}]}`))
	}))
	defer server.Close()

	resources, err := NewClient(server.URL).ListGitOpsResources(context.Background(), ListGitOpsResourcesOpts{Workloads: "none"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	nw := resources[0].NoWorkloads
	if nw == nil || nw.Reason != "not_deployed" || nw.MissingTotal != 1 || nw.Namespace != "leaktest-never-created" {
		t.Fatalf("no_workloads = %+v", nw)
	}
	if len(nw.Missing) != 1 || nw.Missing[0].Name != "guestbook-ui" || nw.Missing[0].Kind != "Deployment" {
		t.Fatalf("missing = %+v", nw.Missing)
	}
}

func TestGetGitOpsResource_DecodesSourcePath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// The API returns the resource itself, with no envelope.
		_, _ = w.Write([]byte(`{"id":"g1","name":"demo-payments-api","cluster_id":"prod-eu","sync_status":"Synced",
			"source_url":"https://github.com/example/gitops","source_path":"apps/demo-payments-api/overlays/prod-eu"}`))
	}))
	defer server.Close()

	got, err := NewClient(server.URL).GetGitOpsResource(context.Background(), "g1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.SourcePath != "apps/demo-payments-api/overlays/prod-eu" || got.SourceURL != "https://github.com/example/gitops" {
		t.Fatalf("source = %q at %q", got.SourceURL, got.SourcePath)
	}
	if got.ID != "g1" || got.Name != "demo-payments-api" || got.ClusterID != "prod-eu" || got.SyncStatus != "Synced" {
		t.Fatalf("resource = %+v, want the fields of the top-level object", got)
	}
}

// The API pages by cursor. Every page is read, and the cursor is sent back.
func TestListGitOpsResources_ReadsEveryPage(t *testing.T) {
	var cursors []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := r.URL.Query().Get("cursor")
		cursors = append(cursors, c)
		w.Header().Set("Content-Type", "application/json")
		switch c {
		case "":
			_, _ = w.Write([]byte(`{"resources":[{"id":"g1"},{"id":"g2"}],"next_cursor":"c2"}`))
		case "c2":
			_, _ = w.Write([]byte(`{"resources":[{"id":"g3"}],"next_cursor":"c3"}`))
		default:
			_, _ = w.Write([]byte(`{"resources":[{"id":"g4"}],"next_cursor":""}`))
		}
	}))
	defer server.Close()

	got, err := NewClient(server.URL).ListGitOpsResources(context.Background(), ListGitOpsResourcesOpts{Tool: "argocd"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 4 || got[0].ID != "g1" || got[3].ID != "g4" {
		t.Fatalf("got %d resources, want g1 to g4 across three pages", len(got))
	}
	if len(cursors) != 3 || cursors[1] != "c2" || cursors[2] != "c3" {
		t.Fatalf("cursors sent = %v, want \"\", c2, c3", cursors)
	}
}

// A server that never ends its pages can't keep the CLI looping.
func TestListGitOpsResources_StopsAtThePageCap(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"resources":[{"id":"g"}],"next_cursor":"again"}`))
	}))
	defer server.Close()

	if _, err := NewClient(server.URL).ListGitOpsResources(context.Background(), ListGitOpsResourcesOpts{}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if calls != maxListPages {
		t.Fatalf("made %d requests, want the cap of %d", calls, maxListPages)
	}
}

func TestListGovernanceActions_ReadsEveryPage(t *testing.T) {
	var offsets []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o := r.URL.Query().Get("offset")
		offsets = append(offsets, o)
		w.Header().Set("Content-Type", "application/json")
		switch o {
		case "0":
			_, _ = w.Write([]byte(`{"actions":[{"id":"a1"},{"id":"a2"}],"total":3}`))
		default:
			_, _ = w.Write([]byte(`{"actions":[{"id":"a3"}],"total":3}`))
		}
	}))
	defer server.Close()

	got, total, err := NewClient(server.URL).ListGovernanceActions(context.Background(), ListGovernanceActionsOpts{Status: "open"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 3 || total != 3 || got[2].ID != "a3" {
		t.Fatalf("got %d actions, total %d; want all 3", len(got), total)
	}
	if len(offsets) != 2 || offsets[0] != "0" || offsets[1] != "2" {
		t.Fatalf("offsets sent = %v, want 0 then 2", offsets)
	}
}

func TestListRuns_ReadsEveryPage(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("cursor") == "" {
			_, _ = w.Write([]byte(`{"runs":[{"id":"r1"},{"id":"r2"}],"pagination":{"total_count":3,"next_cursor":"n","has_more":true}}`))
			return
		}
		_, _ = w.Write([]byte(`{"runs":[{"id":"r3"}],"pagination":{"total_count":3,"next_cursor":"","has_more":false}}`))
	}))
	defer server.Close()

	got, err := NewClient(server.URL).ListRuns(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got.Runs) != 3 || got.Pagination.TotalCount != 3 || calls != 2 {
		t.Fatalf("got %d runs in %d requests, total %d; want 3 runs in 2 requests", len(got.Runs), calls, got.Pagination.TotalCount)
	}
}
