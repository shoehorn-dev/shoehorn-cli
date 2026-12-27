package commands

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/api"
)

func startedSync() *api.AddonSync {
	return &api.AddonSync{Running: true, AddonRun: api.AddonRun{ID: "run-9"}}
}

// While the command waits for a long sync, a poll that fails for a reason that passes (the API
// restarting, a gateway timing out) is asked again. It used to end the command with "list addon
// runs: ...", an error on a listing nobody asked for, and whoever read it started the sync a
// second time (EH-13).
func TestWaitForSync_KeepsAskingThroughAPollThatFails(t *testing.T) {
	fastSyncWait(t, time.Millisecond, 5*time.Second)
	calls := 0
	runs := func(context.Context) ([]api.AddonRun, error) {
		calls++
		switch calls {
		case 1:
			return nil, &api.APIError{StatusCode: http.StatusServiceUnavailable, Message: "the API is restarting"}
		case 2:
			return nil, errors.New("dial tcp 10.0.0.1:443: connect: connection refused")
		case 3:
			return nil, &api.APIError{StatusCode: http.StatusInternalServerError, Message: "Failed to list runs"}
		case 4:
			return nil, &api.APIError{StatusCode: http.StatusTooManyRequests, Message: "slow down"}
		}
		return []api.AddonRun{{ID: "run-9", Outcome: "ok"}}, nil
	}

	got, err := waitForSync(context.Background(), "jira-sync", startedSync(), runs)

	if err != nil {
		t.Fatalf("waitForSync: %v", err)
	}
	if got.Running || got.ID != "run-9" || got.Outcome != "ok" {
		t.Errorf("sync = %+v, want the run that ended", got)
	}
	if calls != 5 {
		t.Errorf("asked %d times, want until the run was there (5)", calls)
	}
}

// When how the sync went can't be read, the error says that the sync was started, names its run
// and says where to look. A refusal isn't asked again.
func TestWaitForSync_SaysTheSyncWasStartedWhenItsOutcomeCannotBeRead(t *testing.T) {
	for name, tc := range map[string]struct {
		pollErr   error
		atMost    time.Duration
		wantCalls func(int) bool
	}{
		"every poll fails until the time is up": {
			&api.APIError{StatusCode: http.StatusBadGateway, Message: "the API is restarting"},
			30 * time.Millisecond, func(n int) bool { return n > 1 }},
		"the server refuses": {
			&api.APIError{StatusCode: http.StatusForbidden, Code: "FORBIDDEN", Message: "the API is restarting"},
			5 * time.Second, func(n int) bool { return n == 1 }},
	} {
		t.Run(name, func(t *testing.T) {
			fastSyncWait(t, time.Millisecond, tc.atMost)
			calls := 0
			runs := func(context.Context) ([]api.AddonRun, error) {
				calls++
				return nil, tc.pollErr
			}

			_, err := waitForSync(context.Background(), "jira-sync", startedSync(), runs)

			if err == nil {
				t.Fatal("no error for a sync whose outcome was never read")
			}
			for _, want := range []string{`the sync of "jira-sync" was started (run run-9)`, "the API is restarting", "shoehorn addon runs jira-sync"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want %q in it", err, want)
				}
			}
			if !errors.Is(err, tc.pollErr) {
				t.Errorf("error %q doesn't wrap the poll's own", err)
			}
			if !tc.wantCalls(calls) {
				t.Errorf("asked %d times", calls)
			}
		})
	}
}

// A poll that fails once doesn't stick: when later polls work and the run still isn't listed, the
// sync is reported as having no outcome, not as unreadable.
func TestWaitForSync_AFailedPollThatPassedIsForgotten(t *testing.T) {
	fastSyncWait(t, time.Millisecond, 30*time.Millisecond)
	calls := 0
	runs := func(context.Context) ([]api.AddonRun, error) {
		calls++
		if calls == 1 {
			return nil, &api.APIError{StatusCode: http.StatusBadGateway, Message: "the API is restarting"}
		}
		return []api.AddonRun{}, nil
	}

	got, err := waitForSync(context.Background(), "jira-sync", startedSync(), runs)

	if err != nil || got == nil || !got.Running {
		t.Fatalf("waitForSync = %+v, %v, want the sync as it was, still running", got, err)
	}
}

// The logs of an addon that isn't loaded are no empty log. "No log entries found." with exit 0
// read as "it ran and said nothing", for an addon that failed to load and for a mistyped slug
// alike (EH-14). Shoehorn says whether the addon is loaded, and the command says where to look.
func TestAddonLogs_AnAddonThatIsNotLoadedIsNoEmptyLog(t *testing.T) {
	for _, args := range [][]string{{"logs", "probe", "--no-interactive"}, {"logs", "probe", "-o", "json"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			asTable(t)
			addonServer(t, http.MethodGet, "/api/v1/addons/probe/logs?limit=100", 200, `{"entries":[],"loaded":false}`)

			out, err := runAddonCommand(t, args...)

			if err == nil {
				t.Fatalf("no error (printed %q)", out)
			}
			for _, want := range []string{`addon "probe" isn't loaded`, "shoehorn addon status probe"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want %q in it", err, want)
				}
			}
			if strings.Contains(out, "No log entries found") {
				t.Errorf("printed %q", out)
			}
		})
	}
}

// A loaded addon that has logged nothing still has an empty log, and so does any addon on a
// Shoehorn that doesn't say whether it is loaded (before 0.8.0).
func TestAddonLogs_AnEmptyLogOfALoadedAddonIsStillEmpty(t *testing.T) {
	for name, body := range map[string]string{
		"loaded":            `{"entries":[],"loaded":true}`,
		"an older Shoehorn": `{"entries":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			asTable(t)
			addonServer(t, http.MethodGet, "/api/v1/addons/probe/logs?limit=100", 200, body)

			out, err := runAddonCommand(t, "logs", "probe", "-o", "json")

			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(out) != "[]" {
				t.Errorf("printed %q, want an empty list", out)
			}
		})
	}
}
