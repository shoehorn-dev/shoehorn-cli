package commands

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// resetInitState clears addon init's flags for a test and puts them back afterwards.
func resetInitState(t *testing.T) {
	t.Helper()
	prevTier, prevSDK := addonInitTier, addonInitSDK
	addonInitTier, addonInitSDK = "scripted", ""
	t.Cleanup(func() { addonInitTier, addonInitSDK = prevTier, prevSDK })
}

// `addon init` is the one start path (SDK-034): its next steps are the ones that work, in order.
func TestAddonInit_SaysTheStepsThatWork(t *testing.T) {
	resetInitState(t)
	t.Chdir(t.TempDir())

	out := captureStdout(t, func() {
		if err := runAddonInit(nil, []string{"my-addon"}); err != nil {
			t.Fatalf("runAddonInit() = %v", err)
		}
	})

	steps := []string{"cd my-addon", "npm install", "npm test", "shoehorn addon dev", "shoehorn addon publish"}
	at := 0
	for _, step := range steps {
		next := strings.Index(out[at:], step)
		if next < 0 {
			t.Fatalf("the next steps don't have %q after the earlier ones:\n%s", step, out)
		}
		at += next
	}
	if _, err := os.Stat(filepath.Join("my-addon", "src", "index.test.ts")); err != nil {
		t.Errorf("the scaffold has no test file: %v", err)
	}
}

func TestAddonInit_SDKFlagReachesThePackage(t *testing.T) {
	resetInitState(t)
	sdk := t.TempDir()
	addonInitSDK = sdk
	t.Chdir(t.TempDir())

	captureStdout(t, func() {
		if err := runAddonInit(nil, []string{"my-addon"}); err != nil {
			t.Fatalf("runAddonInit() = %v", err)
		}
	})

	raw, err := os.ReadFile(filepath.Join("my-addon", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		t.Fatal(err)
	}
	if got, want := pkg.DevDependencies["@shoehorn-dev/addon-sdk"], "file:"+filepath.ToSlash(sdk); got != want {
		t.Errorf("the SDK dependency is %q, want %q", got, want)
	}
}

// A declarative addon has nothing to install: its steps don't say npm.
func TestAddonInit_DeclarativeStepsHaveNoNpm(t *testing.T) {
	resetInitState(t)
	addonInitTier = "declarative"
	t.Chdir(t.TempDir())

	out := captureStdout(t, func() {
		if err := runAddonInit(nil, []string{"my-addon"}); err != nil {
			t.Fatalf("runAddonInit() = %v", err)
		}
	})

	if strings.Contains(out, "npm") {
		t.Errorf("a declarative addon's steps name npm:\n%s", out)
	}
	if !strings.Contains(out, "shoehorn addon publish") {
		t.Errorf("the steps don't end at publish:\n%s", out)
	}
}

// A dev script that ends by itself leaves nothing watching (SDK-091): the author edits, publishes,
// and ships the bundle from before the edits. The command says so and fails.
func TestDevEnded(t *testing.T) {
	t.Run("the script ended by itself without an error", func(t *testing.T) {
		err := devEnded(nil)
		if err == nil {
			t.Fatal("a dev script that ended by itself is reported as fine")
		}
		for _, want := range []string{"nothing is watching", "esbuild.config.mjs", "context(", "watch()"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("the message has no %q: %s", want, err)
			}
		}
	})
	t.Run("the script failed", func(t *testing.T) {
		failed := errors.New("exit status 1")
		err := devEnded(failed)
		if !errors.Is(err, failed) {
			t.Errorf("devEnded(%v) = %v, want it to keep the script's error", failed, err)
		}
		if strings.Contains(err.Error(), "nothing is watching") {
			t.Errorf("a script that failed gets the advice for one that stopped watching: %s", err)
		}
	})
}

// Ctrl+C reaches the dev script as well as the command, and either can notice first. Stopping is
// never reported as the script ending by itself or failing.
func TestWaitForDev(t *testing.T) {
	const grace = 50 * time.Millisecond
	failed := errors.New("exit status 0xc000013a")

	cases := map[string]struct {
		done        error // what the script ends with
		interrupted bool  // the user pressed Ctrl+C
		scriptFirst bool  // the script ended before the command saw the interrupt
		wantErr     string
		wantStop    bool
	}{
		"the script ended by itself":                       {wantErr: "nothing is watching"},
		"the script failed":                                {done: failed, wantErr: "the dev script failed"},
		"Ctrl+C, the command sees it first":                {interrupted: true, wantStop: true},
		"Ctrl+C, the script ends first":                    {interrupted: true, scriptFirst: true},
		"Ctrl+C, the script ends first and with an error":  {done: failed, interrupted: true, scriptFirst: true},
		"Ctrl+C, the command sees it first, script errors": {done: failed, interrupted: true, wantStop: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			interrupt := make(chan struct{})
			stopped := false
			stop := func() {
				stopped = true
				done <- tc.done // stopping the script makes it end
			}

			switch {
			case !tc.interrupted:
				done <- tc.done
			case tc.scriptFirst:
				done <- tc.done
				time.AfterFunc(grace/5, func() { close(interrupt) })
			default:
				close(interrupt)
			}

			err := waitForDev(done, interrupt, grace, time.Minute, stop, func() { t.Error("a script that ended was killed") })

			if tc.wantErr == "" && err != nil {
				t.Errorf("waitForDev() = %v, want no error: the user stopped it", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Errorf("waitForDev() = %v, want an error with %q", err, tc.wantErr)
			}
			if stopped != tc.wantStop {
				t.Errorf("the script was stopped by the command: %v, want %v", stopped, tc.wantStop)
			}
		})
	}
}
