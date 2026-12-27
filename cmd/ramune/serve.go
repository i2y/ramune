package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/internal/cliflag"
	"github.com/i2y/ramune/workers"
)

// serveCmd implements `ramune serve <entry.ts>` — the Workers-style
// runtime. It reads ramune.toml, resolves npm packages + permissions,
// spawns one or more Runtime instances, and starts an http.Server that
// dispatches requests into the module's default fetch export.
func serveCmd(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	var (
		packages                                            packageList
		port                                                int
		workerCount                                         int
		sqlitePath                                          string
		noSQLite                                            bool
		configPath                                          string
		noConfig                                            bool
		secretsPrefix                                       string
		waitUntilTimeout                                    time.Duration
		envFile                                             string
		errorStacks                                         bool
		sandbox                                             bool
		allowRead, allowWrite, allowNet, allowEnv, allowRun string
	)
	fs.Var(&packages, "p", "npm package to include (repeatable; merged with ramune.toml)")
	fs.IntVar(&port, "port", 3000, "listening port")
	fs.IntVar(&workerCount, "workers", 1, "number of parallel JS VMs (round-robined)")
	fs.StringVar(&sqlitePath, "sqlite", "", "SQLite DB for env.DB/env.KV (default: .ramune/data.db)")
	fs.BoolVar(&noSQLite, "no-sqlite", false, "disable env.DB/env.KV entirely")
	fs.StringVar(&configPath, "config", "ramune.toml", "path to ramune.toml (use --no-config to skip)")
	fs.BoolVar(&noConfig, "no-config", false, "skip loading ramune.toml")
	fs.StringVar(&secretsPrefix, "secrets-prefix", "", "env.SECRETS variable prefix (default RAMUNE_SECRET_)")
	fs.DurationVar(&waitUntilTimeout, "wait-until-timeout", 30*time.Second, "ctx.waitUntil promise timeout (0 = wait indefinitely)")
	fs.StringVar(&envFile, "env-file", "", "load environment variables from file (default: .env, .env.local)")
	fs.BoolVar(&errorStacks, "error-stacks", false, "answer a fetch handler's uncaught exception with its stack, for development (default: Internal Server Error)")
	fs.BoolVar(&sandbox, "sandbox", false, "deny all permissions by default")
	fs.StringVar(&allowRead, "allow-read", "", "allow file read (comma-separated paths, or true for all)")
	fs.StringVar(&allowWrite, "allow-write", "", "allow file write (comma-separated paths, or true for all)")
	fs.StringVar(&allowNet, "allow-net", "", "allow network access (comma-separated hosts, or true for all)")
	fs.StringVar(&allowEnv, "allow-env", "", "allow env access (comma-separated vars, or true for all)")
	fs.StringVar(&allowRun, "allow-run", "", "allow subprocess execution (comma-separated cmds, or true for all)")
	cliflag.Parse(fs, args)

	if fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: ramune serve <entry.ts> [options]")
		os.Exit(1)
	}
	entry := fs.Arg(0)

	loadDotEnv(envFile)

	// --- ramune.toml ----------------------------------------------------
	var tomlDerived workers.TOMLDerived
	if !noConfig {
		parsed, err := workers.LoadRamuneTOML(configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "serve: %v\n", err)
			os.Exit(1)
		}
		if parsed != nil {
			tomlDerived, err = workers.ApplyRamuneTOML(parsed)
			if err != nil {
				fmt.Fprintf(os.Stderr, "serve: %v\n", err)
				os.Exit(1)
			}
		}
	}
	// Merge dependencies from CLI + TOML, deduplicating by name.
	mergedDeps := dedupStrings(append(append([]string{}, packages...), tomlDerived.Dependencies...))

	// --- workers.Option list --------------------------------------------
	wkOpts := make([]workers.Option, 0, len(tomlDerived.Options)+3)
	wkOpts = append(wkOpts, tomlDerived.Options...)
	wkOpts = append(wkOpts, workers.WithWaitUntilTimeout(waitUntilTimeout))
	if secretsPrefix != "" {
		wkOpts = append(wkOpts, workers.WithSecretsPrefix(secretsPrefix))
	}
	if errorStacks {
		wkOpts = append(wkOpts, workers.WithErrorStacks())
	}
	if !noSQLite {
		resolved := sqlitePath
		if resolved == "" {
			if err := os.MkdirAll(".ramune", 0o755); err == nil {
				resolved = filepath.Join(".ramune", "data.db")
			}
		}
		if resolved != "" {
			wkOpts = append(wkOpts, workers.WithSQLite(resolved))
		}
	}

	// --- permissions ----------------------------------------------------
	if err := allowFlagsError(fs, sandbox || tomlDerived.Permissions != nil); err != nil {
		fmt.Fprintf(os.Stderr, "serve: %v\n", err)
		os.Exit(1)
	}
	perms := resolvePermissions(tomlDerived.Permissions, sandbox, allowRead, allowWrite, allowNet, allowEnv, allowRun)

	// --- read source file ----------------------------------------------
	absEntry, err := filepath.Abs(entry)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve: %v\n", err)
		os.Exit(1)
	}
	src, err := os.ReadFile(absEntry)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve: read %s: %v\n", entry, err)
		os.Exit(1)
	}

	if !workers.IsWorkersStyle(string(src)) {
		fmt.Fprintf(os.Stderr, "serve: %s does not export a default handler (expected `export default { fetch, ... }`)\n", entry)
		os.Exit(1)
	}

	// --- spawn runtimes -------------------------------------------------
	if workerCount < 1 {
		workerCount = 1
	}
	handlers, closers, err := spawnServeWorkers(workerCount, absEntry, string(src), mergedDeps, perms, wkOpts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "serve: %v\n", err)
		os.Exit(1)
	}
	defer func() {
		for _, c := range closers {
			_ = c()
		}
	}()

	mux := roundRobinHandler(handlers)

	addr := fmt.Sprintf(":%d", port)
	srv := &http.Server{Addr: addr, Handler: mux}

	// Graceful shutdown on SIGINT/SIGTERM.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	fmt.Printf("ramune serve %s on http://localhost%s (%d worker%s)\n",
		filepath.Base(entry), addr, workerCount, plural(workerCount))
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "serve: %v\n", err)
		os.Exit(1)
	}
}

// spawnServeWorkers creates N Runtimes in parallel, attaches the same
// pre-transpiled module to each, and returns the per-worker handlers
// plus close functions.
func spawnServeWorkers(n int, entryAbs, src string, deps []string, perms *ramune.Permissions, wkOpts []workers.Option) ([]http.Handler, []func() error, error) {
	prepared, err := workers.Prepare(entryAbs, src)
	if err != nil {
		return nil, nil, err
	}

	rtOpts := []ramune.Option{ramune.NodeCompat(), ramune.WithFetch()}
	if len(deps) > 0 {
		rtOpts = append(rtOpts, ramune.Dependencies(deps...))
	}
	if perms != nil {
		rtOpts = append(rtOpts, ramune.WithPermissions(perms))
	}

	type result struct {
		i       int
		handler http.Handler
		closer  func() error
		err     error
	}
	results := make([]result, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rt, err := ramune.New(rtOpts...)
			if err != nil {
				results[i] = result{i: i, err: fmt.Errorf("ramune.New worker %d: %w", i, err)}
				return
			}
			h, err := workers.AttachPrepared(rt, prepared, wkOpts...)
			if err != nil {
				rt.Close()
				results[i] = result{i: i, err: fmt.Errorf("workers.AttachPrepared worker %d: %w", i, err)}
				return
			}
			// Closing the handler first drains the requests' waitUntil
			// work and detaches the runtime from the module's schedules.
			closer := func() error {
				if c, ok := h.(io.Closer); ok {
					_ = c.Close()
				}
				return rt.Close()
			}
			results[i] = result{i: i, handler: h, closer: closer}
		}(i)
	}
	wg.Wait()

	handlers := make([]http.Handler, 0, n)
	closers := make([]func() error, 0, n)
	var firstErr error
	for _, r := range results {
		if r.err != nil {
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		handlers = append(handlers, r.handler)
		closers = append(closers, r.closer)
	}
	if firstErr != nil {
		for _, c := range closers {
			_ = c()
		}
		return nil, nil, firstErr
	}
	return handlers, closers, nil
}

// roundRobinHandler returns an http.Handler that dispatches requests
// across the supplied handlers in round-robin order.
func roundRobinHandler(handlers []http.Handler) http.Handler {
	if len(handlers) == 1 {
		return handlers[0]
	}
	var next atomic.Uint64
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		idx := next.Add(1) - 1
		handlers[idx%uint64(len(handlers))].ServeHTTP(w, r)
	})
}

// resolvePermissions combines TOML permissions with CLI --sandbox /
// --allow-* overrides. CLI flags trump TOML values when set.
func resolvePermissions(tomlPerms *ramune.Permissions, sandbox bool, allowRead, allowWrite, allowNet, allowEnv, allowRun string) *ramune.Permissions {
	var perms *ramune.Permissions
	switch {
	case sandbox:
		perms = ramune.SandboxPermissions()
	case tomlPerms != nil:
		cp := *tomlPerms
		perms = &cp
	}
	if perms == nil {
		return nil
	}
	applyAllowFlag(&perms.Read, &perms.ReadPaths, allowRead)
	applyAllowFlag(&perms.Write, &perms.WritePaths, allowWrite)
	applyAllowFlag(&perms.Net, &perms.NetHosts, allowNet)
	applyAllowFlag(&perms.Env, &perms.EnvVars, allowEnv)
	applyAllowFlag(&perms.Run, &perms.RunCmds, allowRun)
	return perms
}

func applyAllowFlag(state *ramune.PermissionState, list *[]string, flag string) {
	if flag == "" {
		return
	}
	*state = ramune.PermGranted
	if flag != "true" {
		*list = strings.Split(flag, ",")
	} else {
		*list = nil
	}
}

// dedupStrings preserves order and removes duplicates.
func dedupStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
