package commands

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"pgregory.net/rapid"
)

const jiraItem = `{"slug":"jira-sync","kind":"addon","manifest":{"addon":{"reads":{
	"open-issues":{"description":"Open issues of a project","params":{"state":{"description":"One state"},"project":{"description":"Jira project key","required":true}}},
	"health":{"description":"Whether Jira answers\u001b[2J"}}}}}`

func TestAddonRead_Asks(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/reads/open-issues?project=PAY+%26+more&state=a%3Db", 200,
		`{"answer":[{"key":"PAY-1","id":9007199254740993,"title":"<b> \u009b2J \u202e"}]}`)
	t.Cleanup(func() { addonReadParams = nil })
	out, err := runAddonCommand(t, "read", "jira-sync", "open-issues", "--param", "project=PAY & more", "--param", "state=a=b")
	if err != nil {
		t.Fatal(err)
	}
	want := "[\n  {\n    \"key\": \"PAY-1\",\n    \"id\": 9007199254740993,\n    \"title\": \"<b> \\u009b2J \\u202e\"\n  }\n]\n"
	if out != want {
		t.Errorf("printed %q, want %q", out, want)
	}
}

// An answer is the addon's own text: nothing in it may reach the terminal as a control character, and
// what is printed is still the JSON it was.
func TestPrintableJSON_IsSafeAndTheSame(t *testing.T) {
	for _, text := range []string{"plain", "line\nbreak\ttab", "\x1b]52;c;aGk=\a", "\u009b2J", "\u202eright to left", "\u2028", "\U000e0041tag", "é 😀 <&>", `back\slash "quoted"`} {
		raw, err := json.Marshal(map[string]any{"text": text, text: []any{nil, true, 1.5}})
		if err != nil {
			t.Fatal(err)
		}
		printed, err := printableJSON(raw)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range printed {
			if r != '\n' && addonLine(string(r)) != string(r) {
				t.Errorf("%q: %U got through in %q", text, r, printed)
			}
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(printed), &got); err != nil || got["text"] != text || len(got) != 2 {
			t.Errorf("%q came back as %v, %v", text, got, err)
		}
	}
}

// The same for any text, as JSON and as YAML, as a name and as a value.
func TestPrintable_AnyTextIsSafeAndTheSame(t *testing.T) {
	found := []string{"\n-", "a\t\n", "a\rb\n", "<<"} // where the YAML library went wrong
	rapid.Check(t, func(t *rapid.T) {
		text := rapid.OneOf(rapid.SampledFrom(found), rapid.String(), rapid.StringOfN(rapid.RuneFrom([]rune("\x00\x1b\a\r\n\t\u0085\u009b\u2028\u202e\ufeff\U000e0041\U0010ffff :#-'\"\\|>&*!%@~[]{}0ay")), 0, 30, -1)).Draw(t, "text")
		value := map[string]any{text: []any{text, map[string]any{"k": text}}}
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		asJSON, err := printableJSON(raw)
		if err != nil {
			t.Fatal(err)
		}
		asYAML, err := printableYAML(raw)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range asJSON + asYAML {
			if r != '\n' && addonLine(string(r)) != string(r) {
				t.Fatalf("%q: %U got through in %q and %q", text, r, asJSON, asYAML)
			}
		}
		var fromJSON, fromYAML map[string]any
		if err := json.Unmarshal([]byte(asJSON), &fromJSON); err != nil || !reflect.DeepEqual(fromJSON, value) {
			t.Fatalf("%q came back from the JSON %q as %v, %v", text, asJSON, fromJSON, err)
		}
		if err := yaml.Unmarshal([]byte(asYAML), &fromYAML); err != nil || !reflect.DeepEqual(fromYAML, value) {
			t.Fatalf("%q came back from the YAML %q as %v, %v", text, asYAML, fromYAML, err)
		}
	})
}

func TestAddonRead_YAML(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync/reads/health", 200, `{"answer":{"id":9007199254740993,"rate":0.5,"code":"007","ok":true,"none":null,"ids":[9007199254740995],"country":"no","empty":{},"about":"two\nlines"}}`)
	t.Cleanup(func() { _ = rootCmd.PersistentFlags().Set("output", "table") })
	out, err := runAddonCommand(t, "read", "jira-sync", "health", "--output", "yaml")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := yaml.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got["id"] != 9007199254740993 || got["rate"] != 0.5 || got["code"] != "007" || got["ok"] != true || got["none"] != nil {
		t.Errorf("printed %q, read as %v", out, got)
	}
	// The addon's order, the number as it was, and quotes around what older YAML reads as false.
	for _, want := range []string{"id: 9007199254740993\nrate: 0.5\n", "- 9007199254740995\n", "country: \"no\"\n", "empty: {}\n", "about: |-\n  two\n  lines\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("printed %q, want %q in it", out, want)
		}
	}
}

func TestAddonRead_ListsWhatItCanBeAsked(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync", 200, jiraItem)
	out, err := runAddonCommand(t, "read", "jira-sync", "--no-interactive")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"open-issues", "Open issues of a project", "project (required), state", "health", "Whether Jira answers[2J"} {
		if !strings.Contains(out, want) {
			t.Errorf("printed %q, want %q in it", out, want)
		}
	}
	if strings.Index(out, "health") > strings.Index(out, "open-issues") || strings.Contains(out, "\x1b") {
		t.Errorf("not in order by name, or not plain: %q", out)
	}
}

func TestAddonRead_ListsAsJSON(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync", 200, jiraItem)
	t.Cleanup(func() { _ = rootCmd.PersistentFlags().Set("output", "table") })
	out, err := runAddonCommand(t, "read", "jira-sync", "--output", "json")
	if err != nil {
		t.Fatal(err)
	}
	var got []struct {
		Name   string
		Params []struct {
			Name, Description string
			Required          bool
		}
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 2 || got[0].Params == nil || got[1].Name != "open-issues" ||
		len(got[1].Params) != 2 || got[1].Params[0].Name != "project" || !got[1].Params[0].Required || got[1].Params[1].Description != "One state" {
		t.Errorf("listed %s, %v", out, err)
	}
}

// -o json and -o yaml carry the text as it came, escaped where a terminal would act on it.
func TestAddonRead_OutputIsSafeAndTheSame(t *testing.T) {
	const nasty = "a\u009b2J \u202e\U000e0041\nb: 'c' \"d\""
	quoted, err := json.Marshal(nasty)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rootCmd.PersistentFlags().Set("output", "table") })
	for _, format := range []string{"json", "yaml"} {
		for name, tc := range map[string]struct {
			path, body string
			args       []string
			text       func(any) any
		}{
			"list": {"/api/v1/marketplace/jira-sync", `{"manifest":{"addon":{"reads":{"health":{"description":` + string(quoted) + `}}}}}`, nil,
				func(v any) any { return v.([]any)[0].(map[string]any)["description"] }},
			"answer": {"/api/v1/marketplace/jira-sync/reads/health", `{"answer":{` + string(quoted) + `:[` + string(quoted) + `]}}`, []string{"health"},
				func(v any) any { return v.(map[string]any)[nasty].([]any)[0] }},
		} {
			addonServer(t, http.MethodGet, tc.path, 200, tc.body)
			out, err := runAddonCommand(t, append([]string{"read", "jira-sync", "--output", format}, tc.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range out {
				if r != '\n' && addonLine(string(r)) != string(r) {
					t.Errorf("%s as %s: %U got through in %q", name, format, r, out)
				}
			}
			var got any
			if err := yaml.Unmarshal([]byte(out), &got); format == "yaml" && (err != nil || tc.text(got) != nasty) {
				t.Errorf("%s came back from %q as %v, %v", name, out, got, err)
			}
			if err := json.Unmarshal([]byte(out), &got); format == "json" && (err != nil || tc.text(got) != nasty) {
				t.Errorf("%s came back from %q as %v, %v", name, out, got, err)
			}
		}
	}
}

func TestAddonRead_NothingToAsk(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/jira-sync", 200, `{"slug":"jira-sync","manifest":{"addon":{}}}`)
	out, err := runAddonCommand(t, "read", "jira-sync", "--no-interactive")
	if err != nil || !strings.Contains(out, `"jira-sync" has no reads`) {
		t.Errorf("printed %q, %v", out, err)
	}
}

func TestAddonRead_Refused(t *testing.T) {
	const path = "/api/v1/marketplace/jira-sync/reads/open-issues"
	for name, tc := range map[string]struct {
		status     int
		body, want string
	}{
		"no such read":             {404, `{"error":{"code":"ADDON_NO_READ","message":"This addon has no read \"open-issues\". It has: health"}}`, "It has: health"},
		"no permission":            {403, `{"error":{"code":"FORBIDDEN","message":"no"}}`, "403"},
		"the addon threw":          {502, `{"error":{"code":"ADDON_502","message":"The addon failed","reason":"threw"}}`, "The addon failed (threw). The addon's log has more: shoehorn addon logs jira-sync"},
		"its answer was too large": {502, `{"error":{"code":"ADDON_502","message":"over 64 KB","reason":"too_large"}}`, "over 64 KB (too_large). The addon's log has more"},
		"a reason that steers":     {502, `{"error":{"code":"ADDON_502","message":"no","reason":"a\u001b[2Jb\nc"}}`, "no (a[2Jb c)"},
		"Shoehorn failed":          {502, `{"error":{"code":"ADDON_502","message":"The cause is in Shoehorn's log","reason":"internal"}}`, "Shoehorn's log (internal)"},
		"an older server":          {404, `404 page not found`, "needs Shoehorn 0.8.0"},
	} {
		calls := addonServer(t, http.MethodGet, path, tc.status, tc.body)
		if out, err := runAddonCommand(t, "read", "jira-sync", "open-issues"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: printed %q, %v, want %q", name, out, err, tc.want)
		} else if name == "Shoehorn failed" && strings.Contains(err.Error(), "addon logs") {
			t.Errorf("%s: %v sends people to the addon's log, which doesn't have it", name, err)
		}
		if *calls != 1 {
			t.Errorf("%s: asked %d times: each one runs the addon", name, *calls)
		}
	}
}

// What is typed can't ask for another address.
func TestAddonRead_EscapesWhatIsTyped(t *testing.T) {
	addonServer(t, http.MethodGet, "/api/v1/marketplace/a%2Fb/reads/..%2Fc%3Fd?q=1", 200, `{"answer":1}`)
	t.Cleanup(func() { addonReadParams = nil })
	if out, err := runAddonCommand(t, "read", "a/b", "../c?d", "--param", "q=1"); err != nil || out != "1\n" {
		t.Errorf("printed %q, %v", out, err)
	}
}

func TestAddonRead_BadParameters(t *testing.T) {
	t.Cleanup(func() { addonReadParams = nil })
	for want, args := range map[string][]string{
		"name=value":      {"open-issues", "--param", "project"},
		"needs a name":    {"open-issues", "--param", "=PAY"},
		"more than once":  {"open-issues", "--param", "project=PAY", "--param", "project=OPS"},
		"Name the read":   {"--param", "project=PAY"},
		"between 1 and 2": {"open-issues", "extra"},
	} {
		addonReadParams = nil
		useTestProfile(t, "http://127.0.0.1:1")
		if _, err := runAddonCommand(t, append([]string{"read", "jira-sync"}, args...)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", args, err, want)
		}
	}
}

func TestPermissionLines_SayWhatAReadIs(t *testing.T) {
	lines := permissionLines([]string{"read:open-issues", "entities:read"})
	if !strings.Contains(lines[0], "read:open-issues (") || lines[1] != "  - entities:read" {
		t.Errorf("lines = %q", lines)
	}
}
