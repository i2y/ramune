package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Watch mode, as Node's lib/internal/main/watch_mode.js runs it: the
// watcher is a supervisor that runs the program in a child process — the
// same command without --watch — and restarts the child when a file of the
// entry's directory changes. Everything the program does to its process
// (process.exit, process.chdir, signal handlers) stays in the child.

// watchCommandStr is the command the watcher runs, quoted as Node quotes
// it (util.inspect of the words joined): single quotes around it.
func watchCommandStr(childArgs []string) string {
	return "'" + strings.Join(childArgs, " ") + "'"
}

// watchIsTerminal reports whether os.Stdout is a terminal, which decides
// whether Node's colors and the screen clear are written.
func watchIsTerminal() bool {
	fi, err := os.Stdout.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// runWatchMode supervises the child: starts it, restarts it on a change
// (the same files and directories watched before, debounced 100 ms) and
// stops it when the watcher is signaled. watchRoot is the entry's
// directory, childArgs the run arguments without the watch flags. It does
// not return.
func runWatchMode(watchRoot string, childArgs []string) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		fmt.Fprintf(os.Stderr, "watch error: %v\n", err)
		os.Exit(1)
	}
	filepath.WalkDir(watchRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		base := d.Name()
		if path != watchRoot && (base == "node_modules" || strings.HasPrefix(base, ".")) {
			return filepath.SkipDir
		}
		watcher.Add(path)
		return nil
	})

	// Debounced change events, 100 ms after the last write of a batch.
	restart := make(chan struct{}, 1)
	go func() {
		var debounce *time.Timer
		for {
			select {
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if event.Op&(fsnotify.Write|fsnotify.Create) == 0 {
					continue
				}
				ext := filepath.Ext(event.Name)
				if ext != ".js" && ext != ".ts" && ext != ".tsx" && ext != ".mjs" && ext != ".json" {
					continue
				}
				if debounce != nil {
					debounce.Stop()
				}
				debounce = time.AfterFunc(100*time.Millisecond, func() {
					select {
					case restart <- struct{}{}:
					default:
					}
				})
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				fmt.Fprintf(os.Stderr, "watch error: %v\n", err)
			}
		}
	}()

	// Node's colors, empty when the output is not a terminal, and the
	// screen clear 's.
	blue, green, red, white, clear := "", "", "", "", ""
	if watchIsTerminal() {
		blue, green, red, white, clear = "\x1b[34m", "\x1b[32m", "\x1b[31m", "\x1b[39m", "\x1bc"
	}
	commandStr := watchCommandStr(childArgs)

	type childHandle struct {
		cmd  *exec.Cmd
		done chan int // buffered 1: the exit code, or -1 when it is unknown
	}
	start := func() *childHandle {
		// The running executable, as Node's watch mode starts
		// process.execPath: os.Args[0] may be a bare name found in PATH.
		self, err := os.Executable()
		if err != nil {
			self = os.Args[0]
		}
		cmd := exec.Command(self, childArgs...)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "watch error: %v\n", err)
			os.Exit(1)
		}
		tieChildToWatcher(cmd)
		h := &childHandle{cmd: cmd, done: make(chan int, 1)}
		go func() {
			err := cmd.Wait()
			code := -1
			if err == nil {
				code = 0
			} else if exitErr, ok := err.(*exec.ExitError); ok {
				code = exitErr.ExitCode()
			}
			h.done <- code
		}()
		return h
	}
	// stop terminates the child (SIGTERM on Unix, then waits for it;
	// Process.Kill on Windows) and reports its exit code.
	stop := func(h *childHandle) int {
		if goruntime.GOOS == "windows" {
			h.cmd.Process.Kill()
		} else {
			h.cmd.Process.Signal(syscall.SIGTERM)
		}
		return <-h.done
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	child := start()
	var childDone chan int = child.done
	for {
		select {
		case <-restart:
			// Node writes the clear and the Restarting line, then stops
			// the child and starts it again. A child that exited by itself
			// (childDone consumed) needs no stopping.
			fmt.Print(clear)
			fmt.Printf("%sRestarting %s%s\n", green, commandStr, white)
			if childDone != nil {
				stop(child)
			}
			child = start()
			childDone = child.done
		case code := <-childDone:
			childDone = nil // the child is gone; wait for a change or a signal
			waiting := "Waiting for file changes before restarting..."
			if code == 0 {
				fmt.Printf("%sCompleted running %s. %s%s\n", blue, commandStr, waiting, white)
			} else {
				fmt.Printf("%sFailed running %s. %s%s\n", red, commandStr, waiting, white)
			}
		case sig := <-sigCh:
			// SIGINT or SIGTERM to the watcher stops the child with the
			// same signal and exits with its exit code.
			exitCode := 0
			if childDone != nil {
				child.cmd.Process.Signal(sig)
				exitCode = <-child.done
				if exitCode < 0 {
					exitCode = 0
				}
			}
			os.Exit(exitCode)
		}
	}
}

// watchChildArgs filters the watch flags out of the run arguments: the
// child runs the same command without them.
func watchChildArgs(args []string) []string {
	out := make([]string, 0, len(args)+1)
	out = append(out, "run")
	for _, a := range args {
		if a == "--watch" || a == "-w" {
			continue
		}
		out = append(out, a)
	}
	return out
}
