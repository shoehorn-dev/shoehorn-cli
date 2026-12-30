package commands

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// secretServer answers the secret route and records what it was sent.
type secretServer struct {
	calls int
	key   string
	value string
}

func newSecretServer(t *testing.T) *secretServer {
	t.Helper()
	rec := &secretServer{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Key, Value string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		rec.calls++
		rec.key, rec.value = body.Key, body.Value
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	useTestProfile(t, server.URL)
	return rec
}

// pipeSecret makes standard input a pipe holding text for the length of the test.
func pipeSecret(t *testing.T, text string) {
	t.Helper()
	old := secretStdin
	secretStdin = func() (io.Reader, bool) { return strings.NewReader(text), false }
	t.Cleanup(func() { secretStdin = old })
}

// A value left off the command line comes from standard input, so it never lands in the shell's
// history or the process list.
func TestAddonSecretSet_ReadsThePipedValue(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		piped string
		want  string
	}{
		{"no value argument", []string{"jira-sync", "api_token"}, "s3cret", "s3cret"},
		{"a dash for the value", []string{"jira-sync", "api_token", "-"}, "s3cret", "s3cret"},
		{"the line ending echo adds is dropped", []string{"jira-sync", "api_token"}, "s3cret\n", "s3cret"},
		{"a Windows line ending is dropped", []string{"jira-sync", "api_token"}, "s3cret\r\n", "s3cret"},
		{"line breaks inside the value stay", []string{"jira-sync", "api_token"}, "line one\nline two\n", "line one\nline two"},
		{"spaces are part of the value", []string{"jira-sync", "api_token"}, "  padded  \n", "  padded  "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := newSecretServer(t)
			pipeSecret(t, tc.piped)

			out, err := runRoot(t, append([]string{"addon", "secret", "set"}, tc.args...)...)
			if err != nil {
				t.Fatalf("addon secret set: %v", err)
			}
			if rec.calls != 1 || rec.key != "api_token" || rec.value != tc.want {
				t.Errorf("sent %d request(s), key %q value %q; want one with api_token = %q", rec.calls, rec.key, rec.value, tc.want)
			}
			if strings.Contains(out, tc.want) {
				t.Errorf("the output repeats the secret: %q", out)
			}
		})
	}
}

// A value on the command line still works as it did, a dash apart.
func TestAddonSecretSet_ArgumentWinsOverStandardInput(t *testing.T) {
	rec := newSecretServer(t)
	pipeSecret(t, "from the pipe")

	if _, err := runRoot(t, "addon", "secret", "set", "jira-sync", "api_token", "from the argument"); err != nil {
		t.Fatalf("addon secret set: %v", err)
	}
	if rec.value != "from the argument" {
		t.Errorf("value = %q, want the argument", rec.value)
	}
}

// Nothing to read is an error before any request: an empty secret would replace a working one.
func TestAddonSecretSet_EmptyInputSendsNothing(t *testing.T) {
	for _, piped := range []string{"", "\n", "\r\n"} {
		rec := newSecretServer(t)
		pipeSecret(t, piped)

		_, err := runRoot(t, "addon", "secret", "set", "jira-sync", "api_token")
		if err == nil || !strings.Contains(err.Error(), "empty") {
			t.Errorf("piped %q: error = %v, want one that says the value is empty", piped, err)
		}
		if rec.calls != 0 {
			t.Errorf("piped %q: %d request(s) sent, want none", piped, rec.calls)
		}
	}
}

// A value past the limit is refused whole, not cut short and stored.
func TestAddonSecretSet_OversizedInputSendsNothing(t *testing.T) {
	rec := newSecretServer(t)
	pipeSecret(t, strings.Repeat("x", maxSecretInput+1))

	_, err := runRoot(t, "addon", "secret", "set", "jira-sync", "api_token")
	if err == nil || !strings.Contains(err.Error(), "64 KB") {
		t.Errorf("error = %v, want one that names the 64 KB limit", err)
	}
	if rec.calls != 0 {
		t.Errorf("%d request(s) sent, want none", rec.calls)
	}

	rec = newSecretServer(t)
	pipeSecret(t, strings.Repeat("x", maxSecretInput))
	if _, err := runRoot(t, "addon", "secret", "set", "jira-sync", "api_token"); err != nil {
		t.Errorf("a value of exactly the limit: %v", err)
	}
	if rec.calls != 1 || len(rec.value) != maxSecretInput {
		t.Errorf("sent %d request(s) with %d bytes, want one with %d", rec.calls, len(rec.value), maxSecretInput)
	}
}

// At a terminal the value is asked for and typed unseen.
func TestAddonSecretSet_AsksAtATerminal(t *testing.T) {
	rec := newSecretServer(t)
	oldIn, oldPrompt, oldFlag := secretStdin, secretPrompt, noInteractive
	t.Cleanup(func() { secretStdin, secretPrompt, noInteractive = oldIn, oldPrompt, oldFlag })
	// An earlier test's -I outlives its run: tests share one command tree.
	noInteractive = false
	secretStdin = func() (io.Reader, bool) { return strings.NewReader("never read"), true }
	asked := ""
	secretPrompt = func(key string) (string, error) { asked = key; return "typed", nil }

	if _, err := runRoot(t, "addon", "secret", "set", "jira-sync", "api_token"); err != nil {
		t.Fatalf("addon secret set: %v", err)
	}
	if asked != "api_token" || rec.value != "typed" {
		t.Errorf("asked for %q and sent %q, want api_token and typed", asked, rec.value)
	}
}

// With --no-interactive there is nobody to ask, and a failed prompt sends nothing.
func TestAddonSecretSet_TerminalWithoutAnAnswerSendsNothing(t *testing.T) {
	oldIn, oldPrompt, oldFlag := secretStdin, secretPrompt, noInteractive
	t.Cleanup(func() { secretStdin, secretPrompt, noInteractive = oldIn, oldPrompt, oldFlag })
	secretStdin = func() (io.Reader, bool) { return strings.NewReader(""), true }

	rec := newSecretServer(t)
	prompted := false
	secretPrompt = func(string) (string, error) { prompted = true; return "typed", nil }
	_, err := runRoot(t, "--no-interactive", "addon", "secret", "set", "jira-sync", "api_token")
	if err == nil || !strings.Contains(err.Error(), "pipe") {
		t.Errorf("--no-interactive: error = %v, want one that says to pipe the value in", err)
	}
	if prompted || rec.calls != 0 {
		t.Errorf("--no-interactive: prompted=%v, %d request(s); want neither", prompted, rec.calls)
	}

	// The flag's value outlives a run: tests share one command tree.
	noInteractive = false
	rec = newSecretServer(t)
	secretPrompt = func(string) (string, error) { return "", errors.New("terminal closed") }
	_, err = runRoot(t, "addon", "secret", "set", "jira-sync", "api_token")
	if err == nil || !strings.Contains(err.Error(), "terminal closed") {
		t.Errorf("failed prompt: error = %v, want the prompt's error", err)
	}
	if rec.calls != 0 {
		t.Errorf("failed prompt: %d request(s) sent, want none", rec.calls)
	}
}

// The command takes two or three arguments, no fewer and no more.
func TestAddonSecretSet_ArgumentCount(t *testing.T) {
	rec := newSecretServer(t)
	pipeSecret(t, "s3cret")
	for _, args := range [][]string{{"jira-sync"}, {"jira-sync", "api_token", "value", "extra"}} {
		if _, err := runRoot(t, append([]string{"addon", "secret", "set"}, args...)...); err == nil {
			t.Errorf("args %v: no error", args)
		}
	}
	if rec.calls != 0 {
		t.Errorf("%d request(s) sent, want none", rec.calls)
	}
}
