package ramune

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
	"time"
)

// syncChildOptions are the options the JavaScript port of Node's internal
// spawnSync hands the Go port of SyncProcessRunner. MaxBuffer is -1 for
// Infinity, which JSON does not carry.
type syncChildOptions struct {
	Cwd                      string           `json:"cwd"`
	EnvPairs                 []string         `json:"envPairs"`
	ArgsAreArgv              bool             `json:"argsAreArgv"`
	Stdio                    []childStdioSpec `json:"stdio"`
	Timeout                  int64            `json:"timeout"`
	MaxBuffer                float64          `json:"maxBuffer"`
	KillSignal               int              `json:"killSignal"`
	WindowsVerbatimArguments bool             `json:"windowsVerbatimArguments"`
}

// runSyncChild is src_spawn_sync.cc's SyncProcessRunner: spawn, write the
// stdio input, read every output pipe with one shared buffer limit, and
// wait for the process, the timeout killing it with killSignal. The result
// is what spawn_sync.spawn returns, with output as payload ids because the
// bytes do not survive JSON.
func runSyncChild(payloads *bytePayloadStore, command string, args []string, opts syncChildOptions) map[string]any {
	cmd := childCommand(command, args, childOptions{Cwd: opts.Cwd, EnvPairs: opts.EnvPairs})
	if opts.ArgsAreArgv && len(args) != 0 {
		cmd.Args = append([]string(nil), args...)
	}
	setChildCommandLine(cmd, opts.WindowsVerbatimArguments)

	// The payloads belong to the runner once JavaScript hands them over;
	// take them even when the process never starts, so they cannot leak.
	inputFor := make(map[int][]byte)
	for i, spec := range opts.Stdio {
		if spec.InputPayload != 0 {
			inputFor[i] = payloads.take(spec.InputPayload)
		}
	}

	setup, setupErr := setupChildStdio(cmd, opts.Stdio)
	if setupErr != nil {
		return syncStartFailure(setupErr)
	}
	startErr := cmd.Start()
	setup.closeAfterStart()
	if startErr != nil {
		setup.closeParentPipes()
		return syncStartFailure(startErr)
	}

	pid := cmd.Process.Pid
	var mu sync.Mutex
	runErr := 0
	pipeErr := 0
	exited := false
	setError := func(errno int) {
		if errno == 0 {
			return
		}
		mu.Lock()
		if runErr == 0 {
			runErr = errno
		}
		mu.Unlock()
	}
	setPipeError := func(errno int) {
		if errno == 0 {
			return
		}
		mu.Lock()
		if pipeErr == 0 {
			pipeErr = errno
		}
		mu.Unlock()
	}
	getError := func() int {
		mu.Lock()
		defer mu.Unlock()
		if runErr != 0 {
			return runErr
		}
		return pipeErr
	}

	// killSignal is the signal of the last kill that succeeded, 0 for none:
	// libuv's exit_signal, which a Windows child's exit reports (on Unix the
	// wait status has the signal).
	killSignal := 0
	killed := func(sig int) {
		mu.Lock()
		killSignal = sig
		mu.Unlock()
	}
	var killOnce sync.Once
	kill := func() {
		killOnce.Do(func() {
			mu.Lock()
			alreadyExited := exited
			mu.Unlock()
			if !alreadyExited {
				errno := signalChild(cmd.Process, opts.KillSignal)
				if errno == 0 {
					killed(opts.KillSignal)
				} else if errno != uvErrorNumber("ESRCH") {
					setError(errno)
					// An invalid or unsupported kill signal falls back to
					// SIGKILL, as SyncProcessRunner.Kill does.
					if signalChild(cmd.Process, int(syscall.SIGKILL)) == 0 {
						killed(int(syscall.SIGKILL))
					}
				}
			}
			// A descendant can keep a pipe open after its parent exits; as
			// Kill closes every stdio pipe, so does this.
			setup.closeParentPipes()
		})
	}

	// Write the input of every readable pipe. A pipe with no input shuts down
	// at once, which is what tells a child reading it that it ended.
	var writeWg sync.WaitGroup
	for index, inputPipe := range setup.inputs {
		writeWg.Add(1)
		go func(index int, inputPipe io.WriteCloser) {
			defer writeWg.Done()
			input := inputFor[index]
			for len(input) != 0 {
				n, err := inputPipe.Write(input)
				if n > 0 {
					input = input[n:]
				}
				if err != nil {
					setPipeError(childErrnoOf(err))
					break
				}
				if n == 0 {
					break
				}
			}
			if end, ok := inputPipe.(*childPipeEnd); ok {
				_ = end.ShutdownWrite()
			} else {
				_ = inputPipe.Close()
			}
		}(index, inputPipe)
	}

	// Read every output pipe. maxBuffer counts the output of all pipes
	// together, as SyncProcessRunner's buffered_output_size_ does.
	var readWg sync.WaitGroup
	type syncOutput struct {
		mu  sync.Mutex
		buf bytes.Buffer
	}
	outputs := make(map[int]*syncOutput)
	var buffered float64
	maxBuffer := opts.MaxBuffer
	for index, pipe := range setup.outputs {
		out := &syncOutput{}
		outputs[index] = out
		readWg.Add(1)
		go func(pipe io.ReadCloser, out *syncOutput) {
			defer readWg.Done()
			chunk := make([]byte, 64*1024)
			for {
				n, err := pipe.Read(chunk)
				if n > 0 {
					out.mu.Lock()
					_, _ = out.buf.Write(chunk[:n])
					out.mu.Unlock()
					mu.Lock()
					buffered += float64(n)
					over := maxBuffer > 0 && buffered > maxBuffer
					mu.Unlock()
					if over {
						setError(uvErrorNumber("ENOBUFS"))
						kill()
					}
				}
				if err != nil {
					if err != io.EOF {
						setPipeError(childErrnoOf(err))
					}
					return
				}
			}
		}(pipe, out)
	}

	done := make(chan struct{})
	stateCh := make(chan *os.ProcessState, 1)
	go func() {
		state, waitErr := cmd.Process.Wait()
		stateCh <- state
		mu.Lock()
		exited = true
		mu.Unlock()
		// The process can read no more input.
		for _, inputPipe := range setup.inputs {
			_ = inputPipe.Close()
		}
		writeWg.Wait()
		readWg.Wait()
		_ = waitErr
		_ = state
		close(done)
	}()

	if opts.Timeout > 0 {
		// ValidateInteger allows values past the milliseconds a time.Duration
		// can hold. Clamp those to the longest timer rather than overflowing
		// into an immediate timeout; either is effectively forever here.
		timeout := opts.Timeout
		const maxTimerMilliseconds = int64((1<<63 - 1) / int64(time.Millisecond))
		if timeout > maxTimerMilliseconds {
			timeout = maxTimerMilliseconds
		}
		timer := time.NewTimer(time.Duration(timeout) * time.Millisecond)
		select {
		case <-timer.C:
			setError(uvErrorNumber("ETIMEDOUT"))
			kill()
			<-done
		case <-done:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
	} else {
		<-done
	}

	// Process.Wait handed the state to the waiter before done closed.
	state := <-stateCh
	code, signal := 0, 0
	if state != nil {
		mu.Lock()
		sig := killSignal
		mu.Unlock()
		code, signal = childExit(state, sig)
	}

	// output has one entry per stdio entry of the child, null except for a
	// pipe the parent reads. Payload ids keep the bytes outside JSON.
	count := len(opts.Stdio)
	outputPayloads := make([]any, count)
	for i := 0; i < count; i++ {
		outputPayloads[i] = nil
		if out := outputs[i]; out != nil {
			out.mu.Lock()
			data := append([]byte(nil), out.buf.Bytes()...)
			out.mu.Unlock()
			outputPayloads[i] = payloads.add(data)
		}
	}

	status := any(nil)
	if signal == 0 {
		status = float64(code)
	}
	signalName := any(nil)
	if signal != 0 {
		signalName = signoString(signal)
	}
	result := map[string]any{
		"pid":           float64(pid),
		"status":        status,
		"signal":        signalName,
		"outputPayload": outputPayloads,
	}
	if errno := getError(); errno != 0 {
		result["error"] = float64(errno)
	}
	return result
}

// syncStartFailure is a result for a process that never started: output is
// null, status and signal are null, and the pid is 0.
func syncStartFailure(err error) map[string]any {
	errno := childStartErrno(err)
	var spawnErr *childSpawnError
	if errors.As(err, &spawnErr) {
		errno = spawnErr.errno
	}
	return map[string]any{
		"pid":           float64(0),
		"status":        nil,
		"signal":        nil,
		"outputPayload": nil,
		"error":         float64(errno),
	}
}

// goSpawnProcessSync is the native behind internalBinding('spawn_sync'):
// [file, argsJSON, optionsJSON] -> JSON of the SyncProcessRunner result.
func goSpawnProcessSync(payloads *bytePayloadStore, args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("spawnSync: file required")
	}
	file, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("spawnSync: file must be string")
	}
	var cmdArgs []string
	if len(args) > 1 {
		if s, ok := args[1].(string); ok && s != "" {
			_ = json.Unmarshal([]byte(s), &cmdArgs)
		}
	}
	var opts syncChildOptions
	if len(args) > 2 {
		if s, ok := args[2].(string); ok && s != "" {
			if err := json.Unmarshal([]byte(s), &opts); err != nil {
				return nil, err
			}
		}
	}
	result := runSyncChild(payloads, file, cmdArgs, opts)
	out, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return string(out), nil
}
