package commands

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// installServer answers the two requests of an install and notes them.
func installServer(t *testing.T, status int, item string) *[]string {
	t.Helper()
	asked := new([]string)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, item)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"itemSlug":"wiki","loaded":true}`)
	}))
	t.Cleanup(server.Close)
	useTestProfile(t, server.URL)
	return asked
}

// What an addon may do is on the screen before it is installed, and someone at a terminal says yes
// first. A pipeline has nobody to ask, and installed without a question before.
func TestAddonInstall_SaysWhatTheAddonMayDoFirst(t *testing.T) {
	const (
		read, install = "GET /api/v1/marketplace/wiki", "POST /api/v1/marketplace/install"
		item          = `{"slug":"wiki","kind":"addon","permissions":["docs:write","https://wiki.example.com/* GET"]}`
		list          = "Addon \"wiki\" may use:\n  - docs:write (write documents that everyone who can sign in can read)\n  - https://wiki.example.com/* GET\n"
		refused       = `{"error":{"code":"NOT_FOUND","message":"Marketplace item not found"}}`
	)
	for name, tc := range map[string]struct {
		status    int
		item      string
		answer    io.Reader
		args      []string
		asked     []string
		want, not string
		wantErr   string
	}{
		"yes":                        {200, item, strings.NewReader("y\n"), nil, []string{read, install}, "installed", "Cancelled", ""},
		"no":                         {200, item, strings.NewReader("n\n"), nil, []string{read}, "Cancelled.", "installed", ""},
		"--yes":                      {200, item, strings.NewReader("n\n"), []string{"--yes"}, []string{read, install}, "installed", "Cancelled", ""},
		"no terminal":                {200, item, nil, nil, []string{read, install}, "installed", "Cancelled", ""},
		"asks for nothing":           {200, `{"kind":"addon","permissions":[]}`, strings.NewReader("n\n"), nil, []string{read, install}, "installed", "may use", ""},
		"a server before 0.8.0":      {200, `{"kind":"addon"}`, strings.NewReader("n\n"), nil, []string{read, install}, "installed", "may use", ""},
		"not in the marketplace":     {404, refused, strings.NewReader("n\n"), nil, []string{read, install}, "", "may use", ""},
		"a server that can't answer": {500, `{"error":{"code":"INTERNAL_ERROR","message":"no"}}`, nil, nil, []string{read}, "", "installed", `read what addon "wiki" may do`},
	} {
		t.Run(name, func(t *testing.T) {
			resetPublishState(t, tc.answer)
			prevYes := yesFlag
			t.Cleanup(func() { yesFlag = prevYes })
			yesFlag = false
			asked := installServer(t, tc.status, tc.item)

			out, err := runAddonCommand(t, append([]string{"install", "wiki"}, tc.args...)...)

			if (tc.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
			if !slices.Equal(*asked, tc.asked) {
				t.Errorf("requests = %v, want %v", *asked, tc.asked)
			}
			if tc.item == item && !strings.Contains(out, list) {
				t.Errorf("printed %q, want the list %q", out, list)
			}
			if !strings.Contains(out, tc.want) || strings.Contains(out, tc.not) {
				t.Errorf("printed %q, want %q and not %q", out, tc.want, tc.not)
			}
		})
	}
}

// The manifest writes the lines.
func TestAddonInstall_PrintsNoControls(t *testing.T) {
	resetPublishState(t, nil)
	installServer(t, http.StatusOK, asJSON(t, map[string]any{"kind": "addon", "permissions": []string{hostile}}))
	out, err := runAddonCommand(t, "install", "wiki")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "seventh") {
		t.Fatalf("printed %q, want the permission", out)
	}
	assertPlain(t, "the list", out)
}
