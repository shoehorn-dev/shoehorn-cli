package commands

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/shoehorn-dev/shoehorn-cli/pkg/addon"
	"github.com/spf13/cobra"
)

var addonDevCmd = &cobra.Command{
	Use:   "dev",
	Short: "Start addon development mode with watch and rebuild",
	Long: `Rebuild the addon's bundle on every change, until you stop it with Ctrl+C.

Run this from the addon project directory (where package.json is), after npm install.
It runs the project's own "npm run dev". Nothing is sent to Shoehorn: publish when the
bundle is what you want.`,
	RunE: runAddonDev,
}

func runAddonDev(command *cobra.Command, _ []string) error {
	workDir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}

	if err := addon.ValidateBuildPrereqs(workDir); err != nil {
		return err
	}

	fmt.Println("Starting addon dev mode (esbuild --watch)...")
	fmt.Println("Press Ctrl+C to stop.")
	fmt.Println()

	cmd := exec.Command("npm", "run", "dev")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start dev server: %w", err)
	}

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- cmd.Wait()
	}()

	return waitForDev(doneCh, devStopped(command), interruptGrace, stopGrace,
		func() {
			fmt.Println("\nStopping the dev script...")
			stopDev(cmd.Process, os.Stderr)
		},
		func() {
			if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
				fmt.Fprintf(os.Stderr, "warning: could not stop the dev script: %v\n", err)
			}
		})
}

const (
	// interruptGrace is how long after the dev script ended a stop still counts as its cause.
	interruptGrace = 300 * time.Millisecond
	// stopGrace is how long the dev script gets to end after it was asked to, before it is killed.
	stopGrace = 5 * time.Second
)

// devStopped is closed when the command is told to stop. The root command ends every command's
// context on Ctrl+C and on a termination signal. It has switched off what those signals do by
// default, so a command that waits has to watch the context: `addon dev` listened for the
// interrupt only, and `kill` did nothing to it (CC-10).
func devStopped(command *cobra.Command) <-chan struct{} {
	if ctx := command.Context(); ctx != nil {
		return ctx.Done()
	}
	return nil
}

// stoppable is the dev script's process, as much of it as stopping takes.
type stoppable interface {
	Signal(os.Signal) error
	Kill() error
}

// stopDev asks the dev script to stop: with an interrupt, and with a kill where it can't be
// interrupted (on Windows, Process.Signal only supports os.Kill). A script that has ended by
// itself needs neither. Ctrl+C reaches npm as well as this command, so that is the usual case,
// and it used to print a warning.
func stopDev(script stoppable, warnings io.Writer) {
	err := script.Signal(os.Interrupt)
	if err == nil || errors.Is(err, os.ErrProcessDone) {
		return
	}
	if killErr := script.Kill(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
		_, _ = fmt.Fprintf(warnings, "warning: could not stop the dev script: %v\n", killErr)
	}
}

// waitForDev waits until the dev script ends (done) or the command is told to stop (stopped),
// and reports how it went. Ctrl+C reaches the script as well as this command, and either can
// notice first: when the command does, it calls stop and waits for the script, and when the
// script ends first it gives the stop grace to arrive. A script that is still there killAfter
// after stop is killed. Stopping is never an error. A script that ends without a stop is
// (devEnded).
func waitForDev(done <-chan error, stopped <-chan struct{}, grace, killAfter time.Duration, stop, kill func()) error {
	select {
	case <-stopped:
		stop()
		select {
		case <-done:
		case <-time.After(killAfter):
			kill()
			<-done
		}
		return nil
	case err := <-done:
		select {
		case <-stopped:
			return nil
		case <-time.After(grace):
			return devEnded(err)
		}
	}
}

// devEnded is what the command reports when the dev script ends without having been stopped. A
// script that fails keeps its error. One that ends cleanly has stopped watching, which is how the
// dev script of an older scaffold behaved: it built once and left, and the author published the
// bundle from before their edits.
func devEnded(err error) error {
	if err != nil {
		return fmt.Errorf("the dev script failed: %w", err)
	}
	return errors.New("the dev script ended by itself, so nothing is watching. " +
		"A dev script from an older `shoehorn addon init` builds once and stops. " +
		"In esbuild.config.mjs, replace the build() call that runs under --watch with: " +
		"const watcher = await context(options); await watcher.watch();")
}

func init() {
	addonCmd.AddCommand(addonDevCmd)
}
