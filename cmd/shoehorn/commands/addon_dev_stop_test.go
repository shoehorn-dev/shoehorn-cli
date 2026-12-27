package commands

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

// What the concurrency review found in how `addon dev` stops (CC-10).

// fakeScript is the dev script as stopDev sees it.
type fakeScript struct {
	signalErr, killErr error
	signalled, killed  int
}

func (f *fakeScript) Signal(os.Signal) error { f.signalled++; return f.signalErr }
func (f *fakeScript) Kill() error            { f.killed++; return f.killErr }

// Ctrl+C reaches npm as well as the command. When npm had ended by the time the command went to
// stop it, both calls answered "process already finished", and a clean stop printed a warning.
func TestStopDev(t *testing.T) {
	unsupported := errors.New("not supported by windows")
	for name, tc := range map[string]struct {
		signalErr, killErr error
		wantKill           bool
		wantWarning        string
	}{
		"the script takes the interrupt":                       {},
		"the script has ended already":                         {signalErr: os.ErrProcessDone},
		"it can't be interrupted, and is killed":               {signalErr: unsupported, wantKill: true},
		"it can't be interrupted, and ended before the kill":   {signalErr: unsupported, killErr: os.ErrProcessDone, wantKill: true},
		"it can't be interrupted or killed":                    {signalErr: unsupported, killErr: errors.New("access denied"), wantKill: true, wantWarning: "could not stop the dev script: access denied"},
		"it ended already, wrapped in another error":           {signalErr: &os.PathError{Op: "signal", Err: os.ErrProcessDone}},
		"it can't be interrupted, kill says it ended, wrapped": {signalErr: unsupported, killErr: &os.PathError{Op: "kill", Err: os.ErrProcessDone}, wantKill: true},
	} {
		t.Run(name, func(t *testing.T) {
			script := &fakeScript{signalErr: tc.signalErr, killErr: tc.killErr}
			var warned bytes.Buffer

			stopDev(script, &warned)

			if script.signalled != 1 {
				t.Errorf("interrupted %d times, want once", script.signalled)
			}
			if (script.killed == 1) != tc.wantKill || script.killed > 1 {
				t.Errorf("killed %d times, want kill: %v", script.killed, tc.wantKill)
			}
			if tc.wantWarning == "" && warned.Len() != 0 {
				t.Errorf("warned %q for a stop that worked", warned.String())
			}
			if tc.wantWarning != "" && !strings.Contains(warned.String(), tc.wantWarning) {
				t.Errorf("warned %q, want %q", warned.String(), tc.wantWarning)
			}
		})
	}
}

// A dev script that ignores the interrupt doesn't keep the command for ever: it is killed after a
// while. The command used to wait without a limit, and ignored every Ctrl+C after the first.
func TestWaitForDev_AScriptThatIgnoresTheInterruptIsKilled(t *testing.T) {
	done := make(chan error, 1)
	stopped := make(chan struct{})
	close(stopped)
	asked, killed := 0, 0
	began := time.Now()

	err := waitForDev(done, stopped, time.Minute, 60*time.Millisecond,
		func() { asked++ }, // the script doesn't react
		func() { killed++; done <- errors.New("signal: killed") })

	if err != nil {
		t.Errorf("waitForDev() = %v, want no error: the user stopped it", err)
	}
	if asked != 1 || killed != 1 {
		t.Errorf("asked to stop %d times and killed %d times, want once each", asked, killed)
	}
	if waited := time.Since(began); waited < 60*time.Millisecond {
		t.Errorf("killed after %s, before the script had its time to stop", waited)
	}
}

func TestWaitForDev_AScriptThatStopsInTimeIsNotKilled(t *testing.T) {
	done := make(chan error, 1)
	stopped := make(chan struct{})
	close(stopped)

	err := waitForDev(done, stopped, time.Minute, time.Minute,
		func() { time.AfterFunc(10*time.Millisecond, func() { done <- nil }) },
		func() { t.Error("a script that stopped by itself was killed") })

	if err != nil {
		t.Errorf("waitForDev() = %v, want no error", err)
	}
}

// The command stops when its context ends. The root command ends it on Ctrl+C and on a
// termination signal, which `addon dev` didn't react to: it listened for the interrupt only, and
// the root command had already switched the signal's default action off.
func TestDevStopped_FollowsTheCommandsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	stopped := devStopped(cmd)

	select {
	case <-stopped:
		t.Fatal("stopped before the command's context ended")
	default:
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("not stopped after the command's context ended")
	}

	// A command without a context never stops by it.
	select {
	case <-devStopped(&cobra.Command{}):
		t.Error("a command without a context reported that it was stopped")
	default:
	}
}
