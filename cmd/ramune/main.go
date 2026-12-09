// Command ramune is a JavaScript runtime powered by JavaScriptCore via purego.
//
// Usage:
//
//	ramune run <file.js>                   Run a JavaScript file
//	ramune run -p lodash -p dayjs file.js  Run with npm packages
//	ramune eval "<expression>"             Evaluate a JS expression
//	ramune repl                            Interactive REPL
//
// Environment:
//
//	Node.js compatibility (require, fs, path, crypto, etc.) is always enabled.
//	globalThis.fetch is available for HTTP requests.
//	setTimeout/setInterval work via the built-in event loop.
package main

import (
	"bufio"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/ergochat/readline"
	"github.com/evanw/esbuild/pkg/api"
	"github.com/i2y/ramune"
	"github.com/i2y/ramune/internal/cliflag"
	"github.com/i2y/ramune/internal/importcall"
	"github.com/i2y/ramune/internal/registry"
	"github.com/i2y/ramune/internal/runmain"
	"github.com/i2y/ramune/internal/tsgo/core"
	"github.com/i2y/ramune/tsgotranspile"
	"github.com/i2y/ramune/tui"
)

//go:embed skills
var skillsFS embed.FS

// Set at build time via -ldflags "-X main.version=..."
// Falls back to Go module version from go install.
var version = ""

func getVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

func printLogo() {
	blue := lipgloss.NewStyle().Foreground(lipgloss.Color("12"))
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("242"))
	bubble := lipgloss.NewStyle().Foreground(lipgloss.Color("14"))

	logo := blue.Render("  ┏━┓┏━┓┏┳┓╻ ╻┏┓╻┏━╸") + "  " + bubble.Render("○") + "\n" +
		blue.Render("  ┣┳┛┣━┫┃┃┃┃ ┃┃┗┫┣╸ ") + bubble.Render("○") + "\n" +
		blue.Render("  ╹┗╸╹ ╹╹ ╹┗━┛╹ ╹┗━╸") + " " + bubble.Render("。") + "\n"

	fmt.Fprint(os.Stderr, "\n")
	fmt.Fprint(os.Stderr, logo)
	fmt.Fprintf(os.Stderr, "  %s %s\n\n", dim.Render(getVersion()), dim.Render("· JS/TS runtime for Go ("+backendName+")"))
}

func init() {
	// Pin the main goroutine to the main OS thread before any scheduling.
	// macOS requires WebView/AppKit operations on thread 0.
	goruntime.LockOSThread()
}

func main() {
	ramune.InitWebViewMain()

	done := make(chan struct{})
	go func() {
		defer close(done)
		cliMain()
	}()

	ramune.DrainWebViewMain(done)
}

// execToolchain dispatches a subcommand to the ramune-toolchain binary, which
// owns the tsgo + rslint + gotranspiler trees. Looks beside the current
// executable first, then $PATH.
func execToolchain(subcmd string, args []string) {
	toolchain := ""
	exe, exeErr := os.Executable()
	if exeErr == nil {
		candidate := filepath.Join(filepath.Dir(exe), "ramune-toolchain")
		if _, err := os.Stat(candidate); err == nil {
			toolchain = candidate
		}
	}
	if toolchain == "" {
		if path, err := exec.LookPath("ramune-toolchain"); err == nil {
			toolchain = path
		}
	}
	if toolchain == "" {
		fmt.Fprintln(os.Stderr, "ramune-toolchain not found. Install with `go install github.com/i2y/ramune/cmd/ramune-toolchain@latest` or rebuild from source with `make build-cli`.")
		os.Exit(1)
	}
	c := exec.Command(toolchain, append([]string{subcmd}, args...)...)
	if exeErr == nil {
		// The toolchain runs JavaScript, such as lint configs, with this binary.
		c.Env = append(os.Environ(), "RAMUNE_EXECUTABLE="+exe)
	}
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	if err := c.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintf(os.Stderr, "ramune-toolchain error: %v\n", err)
		os.Exit(1)
	}
}

func cliMain() {
	if len(os.Args) < 2 {
		printLogo()
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "run":
		runCmd(os.Args[2:])
	case "serve":
		serveCmd(os.Args[2:])
	case "eval":
		evalCmd(os.Args[2:])
	case "repl":
		replCmd(os.Args[2:])
	case "test":
		testCmd(os.Args[2:])
	case "check":
		execToolchain("check", os.Args[2:])
	case "fmt":
		execToolchain("fmt", os.Args[2:])
	case "lint":
		execToolchain("lint", os.Args[2:])
	case "init":
		initCmd()
	case "add":
		addCmd(os.Args[2:])
	case "remove":
		removeCmd(os.Args[2:])
	case "install":
		installCmd()
	case "setup-jit":
		setupJITCmd()
	case "x":
		execPkgCmd(os.Args[2:])
	case "build":
		buildCmd(os.Args[2:])
	case "compile":
		execToolchain("compile", os.Args[2:])
	case "transpile":
		execToolchain("transpile", os.Args[2:])
	case "typegen":
		execToolchain("typegen", os.Args[2:])
	case "bench":
		benchCmd(os.Args[2:])
	case "skills":
		skillsCmd(os.Args[2:])
	case "version", "--version", "-v":
		printLogo()
	case "help", "-h", "--help":
		printUsage()
	default:
		// Treat as filename if it ends in .js/.mjs/.ts/.tsx
		ext := filepath.Ext(os.Args[1])
		if ext == ".js" || ext == ".mjs" || ext == ".ts" || ext == ".tsx" {
			runCmd(os.Args[1:])
		} else {
			fmt.Fprintf(os.Stderr, "unknown command: %s\n", os.Args[1])
			printUsage()
			os.Exit(1)
		}
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `Usage: ramune <command> [options] [arguments]

Commands:
  run [file]        Run a JS/TS file (or package.json entry point)
  serve [file]      Serve a Workers-style module (export default { fetch })
  eval "<expr>"     Evaluate an expression (JS/TS)
  test [pattern]    Run test files (*.test.ts, *.spec.js, etc.)
  check [file|dir]  Type-check TypeScript files with tsgo
  fmt [file|dir]    Format JS/TS files
  lint [file|dir]   Lint JS/TS files
  repl              Interactive REPL (JS/TS)
  setup-jit         Sign binary for JSC JIT (-tags jsc, macOS, requires codesign)
  compile [file]    Compile JS/TS to standalone binary
  transpile <files> Transpile TS to Go source (--compile for binary)
  typegen <pkg...>  Generate .d.ts for Go packages (go: imports)
  init              Initialize a new project (creates package.json)
  add <pkg...>      Add npm packages to package.json
  remove <pkg...>   Remove npm packages from package.json
  install           Install packages from package.json
  skills install    Install Ramune Agent Skill for AI agents
  version           Show version
  help              Show this help

Run options:
  -p <package>      Add npm package (repeatable)
  -w, --watch       Watch for file changes and restart
  --check           Type-check before running
  --workers N       Run N parallel workers for Ramune.serve()
  --location <url>  The http(s) URL of globalThis.location: the base of
                    relative fetch() URLs and the origin (run, repl)

Build with -tags jsc to run on JavaScriptCore instead of Ekuma.
Supported file types: .js, .mjs, .ts, .tsx

Examples:
  ramune run script.ts
  ramune run -p lodash -p dayjs app.ts
  ramune run                     # uses package.json entry point
  ramune run -w server.ts        # watch mode
  ramune run --workers 4 server.ts  # multi-worker HTTP server
  ramune serve worker.ts             # serve a Workers-style module
  ramune serve -p hono worker.ts     # with an npm dependency
  ramune eval "const x: number = 42; x"
  ramune test                    # run all test files
  ramune repl`)
}

// locationUsage describes --location, which sets ramune.WithLocation.
const locationUsage = "the http(s) URL of globalThis.location: relative fetch() URLs resolve against it, and its origin is the origin of blob: URLs"

type packageList []string

func (p *packageList) String() string { return strings.Join(*p, ", ") }
func (p *packageList) Set(val string) error {
	*p = append(*p, val)
	return nil
}

func createRuntimeWithOpts(packages []string, extra ...ramune.Option) (*ramune.Runtime, error) {
	opts := []ramune.Option{ramune.NodeCompat(), ramune.WithFetch(), ramune.DockerModule()}
	if len(packages) > 0 {
		opts = append(opts, ramune.Dependencies(packages...))
	}
	opts = append(opts, extra...)
	return createRuntimeFromOpts(opts)
}

func createRuntime(packages []string) (*ramune.Runtime, error) {
	return createRuntimeWithOpts(packages)
}

func createRuntimeFromOpts(opts []ramune.Option) (*ramune.Runtime, error) {
	rt, err := ramune.New(opts...)
	if err != nil {
		return nil, err
	}
	if err := tui.Install(rt); err != nil {
		rt.Close()
		return nil, fmt.Errorf("tui install: %w", err)
	}
	return rt, nil
}

// poolServeInterceptorJS replaces Ramune.serve in multi-worker mode with a
// stub capturing the fetch handler, the port and the hostname. The server
// it returns reports them as Ramune.serve's does: without a hostname the
// pool listens on every interface and reports localhost.
const poolServeInterceptorJS = `
var __workerPort = 3000;
var __workerHostname = "";
var __origServe = Ramune.serve;
Ramune.serve = function(opts) {
	if (opts.port) __workerPort = opts.port;
	if (opts.hostname) __workerHostname = String(opts.hostname);
	globalThis.__bunFetchHandler = opts.fetch;
	var shown = __workerHostname || "localhost";
	var urlHost = shown.indexOf(":") >= 0 && shown.charAt(0) !== "[" ? "[" + shown + "]" : shown;
	return { port: __workerPort, hostname: shown, url: new URL("http://" + urlHost + ":" + __workerPort + "/"), stop: function(){} };
};
Bun.serve = Ramune.serve;
`

// poolServeHandlerJS defines __poolHandle, which returns the fetch
// handler's Response or its Promise. Serialization happens in
// __poolSerializeSync through __bunExtract, the same code the
// single-runtime server uses, so binary bodies and error responses behave
// the same in both modes.
const poolServeHandlerJS = `
globalThis.__poolHandle = function(req) {
	if (!globalThis.__bunFetchHandler) return { status: 500, body: "no handler" };
	var init = {
		method: req.method,
		headers: req.headers,
		body: req.method !== "GET" && req.method !== "HEAD" ? req.body : undefined
	};
	// req.href is the request's URL, already parsed and serialized.
	var wi = globalThis.__ramuneWebInternal;
	var request = wi && typeof wi.createRequest === "function" && typeof req.href === "string"
		? wi.createRequest(req.href, init)
		: new Request("http://localhost" + req.url, init);
	return globalThis.__bunFetchHandler(request);
};
`

func runCmd(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	var packages packageList
	var watch bool
	var typeCheck, sandbox bool
	var docker bool
	var dockerImage string
	var workers int
	var allowRead, allowWrite, allowNet, allowEnv, allowRun string
	fs.Var(&packages, "p", "npm package to include (repeatable)")
	fs.BoolVar(&watch, "w", false, "watch for file changes and restart")
	fs.BoolVar(&watch, "watch", false, "watch for file changes and restart")
	fs.BoolVar(&typeCheck, "check", false, "type-check with tsgo before running")
	fs.IntVar(&workers, "workers", 0, "number of parallel workers for Ramune.serve()")
	fs.BoolVar(&sandbox, "sandbox", false, "deny all permissions by default")
	fs.BoolVar(&docker, "docker", false, "run in Docker container sandbox")
	fs.StringVar(&dockerImage, "docker-image", "ubuntu:24.04", "Docker image for sandbox")
	var dockerNetwork string
	var dockerMemory int
	var dockerNoNet bool
	fs.StringVar(&dockerNetwork, "docker-network", "", "Docker network for sandbox")
	fs.IntVar(&dockerMemory, "docker-memory", 0, "memory limit in MB for sandbox")
	fs.BoolVar(&dockerNoNet, "docker-no-network", false, "disable network in sandbox")
	fs.StringVar(&allowRead, "allow-read", "", "allow file read (comma-separated paths, or true for all)")
	fs.StringVar(&allowWrite, "allow-write", "", "allow file write (comma-separated paths, or true for all)")
	fs.StringVar(&allowNet, "allow-net", "", "allow network access (comma-separated hosts, or true for all)")
	fs.StringVar(&allowEnv, "allow-env", "", "allow env access (comma-separated vars, or true for all)")
	fs.StringVar(&allowRun, "allow-run", "", "allow subprocess execution (comma-separated cmds, or true for all)")
	var envFile string
	fs.StringVar(&envFile, "env-file", "", "load environment variables from file (default: .env, .env.local)")
	var location string
	fs.StringVar(&location, "location", "", locationUsage)
	fs.Parse(args)

	// Watch mode supervises a child process (Node's watch_mode.js design):
	// it never runs the program itself. The branch is early: the watcher
	// needs no runtime, no permissions, nothing but the watch root.
	if watch {
		watchRoot := "."
		if fs.NArg() >= 1 && fs.Arg(0) != "-" {
			if abs, err := filepath.Abs(fs.Arg(0)); err == nil {
				watchRoot = filepath.Dir(abs)
			}
		} else if cwd, err := os.Getwd(); err == nil {
			watchRoot = cwd
		}
		runWatchMode(watchRoot, watchChildArgs(args))
		return
	}

	// Load .env file(s).
	loadDotEnv(envFile)

	filename := ""
	if fs.NArg() >= 1 {
		filename = fs.Arg(0)
	}

	// If no file specified, try package.json in current directory.
	if filename == "" || filename == "." {
		entry, pkgDeps, err := findEntryPoint(".")
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		filename = entry
		packages = append(packages, pkgDeps...)
	}

	// If filename doesn't look like a file, try package.json scripts.
	if filename != "" && filename != "-" {
		if _, statErr := os.Stat(filename); statErr != nil && !strings.Contains(filename, "/") && !strings.Contains(filename, "\\") {
			if cmd, ok := lookupScript(filename); ok {
				execScript(cmd, fs.Args()[1:])
				return
			}
		}
	}

	// Docker sandbox: re-exec self inside a container.
	if docker {
		if filename == "" || filename == "-" {
			fmt.Fprintf(os.Stderr, "error: --docker requires a script file\n")
			os.Exit(1)
		}
		result, err := ramune.SandboxRun(filename, ramune.SandboxConfig{
			Image:     dockerImage,
			Timeout:   10 * time.Minute,
			Network:   dockerNetwork,
			MemoryMB:  dockerMemory,
			NoNetwork: dockerNoNet,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		if result.Stdout != "" {
			os.Stdout.WriteString(result.Stdout)
		}
		if result.Stderr != "" {
			os.Stderr.WriteString(result.Stderr)
		}
		os.Exit(result.ExitCode)
	}

	var code []byte
	var err error

	if filename == "-" {
		code, err = io.ReadAll(os.Stdin)
	} else {
		code, err = os.ReadFile(filename)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	originalCode := code

	// Build permissions.
	var perms *ramune.Permissions
	if sandbox {
		perms = ramune.SandboxPermissions()
		if allowRead != "" {
			perms.Read = ramune.PermGranted
			if allowRead != "true" {
				perms.ReadPaths = strings.Split(allowRead, ",")
			}
		}
		if allowWrite != "" {
			perms.Write = ramune.PermGranted
			if allowWrite != "true" {
				perms.WritePaths = strings.Split(allowWrite, ",")
			}
		}
		if allowNet != "" {
			perms.Net = ramune.PermGranted
			if allowNet != "true" {
				perms.NetHosts = strings.Split(allowNet, ",")
			}
		}
		if allowEnv != "" {
			perms.Env = ramune.PermGranted
			if allowEnv != "true" {
				perms.EnvVars = strings.Split(allowEnv, ",")
			}
		}
		if allowRun != "" {
			perms.Run = ramune.PermGranted
			if allowRun != "true" {
				perms.RunCmds = strings.Split(allowRun, ",")
			}
		}
	}

	var rtOpts []ramune.Option
	if perms != nil {
		rtOpts = append(rtOpts, ramune.WithPermissions(perms))
	}
	if location != "" {
		rtOpts = append(rtOpts, ramune.WithLocation(location))
	}
	rt, err := createRuntimeWithOpts(packages, rtOpts...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	defer rt.Close()

	// The entry as Node takes it: process.argv[1] is its absolute path
	// (path.resolve), and the main module is that file's real path
	// (resolveMainPath in lib/internal/modules/run_main.js).
	argv1 := filename
	if filename != "-" {
		if abs, err := filepath.Abs(filename); err == nil {
			argv1 = abs
		}
		filename = argv1
		if real, err := filepath.EvalSymlinks(argv1); err == nil {
			filename = real
		}
		rt.Exec(fmt.Sprintf(`globalThis.__filename = %q; globalThis.__dirname = %q;`,
			filename, filepath.Dir(filename)))
	}

	// Provide process.argv: ["ramune", <script>, ...remaining args].
	{
		scriptArgs := []string{}
		if fs.NArg() > 1 {
			scriptArgs = fs.Args()[1:]
		}
		argv := []string{"ramune", argv1}
		argv = append(argv, scriptArgs...)
		jsArgv, _ := json.Marshal(argv)
		rt.Exec(fmt.Sprintf(`if(typeof process!=='undefined')process.argv=%s;`, string(jsArgv)))
	}

	if typeCheck && isTypeScript(filename) {
		execToolchain("check-single", []string{filename})
	}

	// Transpile TypeScript if needed. Its import() calls call the program's
	// import function, and an ES module's import.meta its import.meta
	// function (internal/importcall); they are rewritten before tsgo, whose
	// CommonJS emit would make import() calls require() calls.
	if isTypeScript(filename) {
		var rewritten string
		if isTypeScriptModule(filename, code) {
			rewritten = importcall.RewriteModule(string(code), filename, importcall.MetaArguments(filename, true))
		} else {
			rewritten = importcall.Rewrite(string(code), filename)
		}
		code, err = transformTypeScript(filename, []byte(rewritten))
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
	}

	// Transpile ESM if needed.
	esm := isESM(filename, code)
	async := false
	if esm {
		code, async, err = bundleESM(filename, code)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
	} else {
		code = []byte(importcall.Rewrite(string(code), filename))
		async = tsgotranspile.HasTopLevelAwait(string(originalCode), filename)
	}

	// Multi-worker mode: use RuntimePool for parallel HTTP serving.
	// The user's JS defines __poolHandle instead of Ramune.serve().
	if workers > 0 {
		rt.Close()

		var poolOpts []ramune.Option
		poolOpts = append(poolOpts, ramune.NodeCompat(), ramune.WithFetch())
		if perms != nil {
			poolOpts = append(poolOpts, ramune.WithPermissions(perms))
		}
		if location != "" {
			poolOpts = append(poolOpts, ramune.WithLocation(location))
		}
		pool, err := ramune.NewPool(workers, poolOpts...)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		defer pool.Close()

		// Intercept Ramune.serve(): replace with a stub that captures
		// the handler, then use Pool's Go HTTP server for dispatch.
		interceptor := poolServeInterceptorJS
		handler := poolServeHandlerJS

		// Install interceptor, run user code, install pool handler. An ES
		// module's bundle runs in a function of its own.
		script := string(code)
		if esm && async {
			script = "(async function(){\n" + script + "\n})()"
		} else if esm {
			script = "(function() {\n" + script + "\n})();\n"
		}
		setup := interceptor + "\n" + script + "\n" + handler
		if err := pool.Broadcast(setup); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		}

		// Get the listen address from the first worker.
		portVal, _ := pool.Eval("__workerPort")
		portNum := 3000
		if portVal != nil {
			if f, err := portVal.Float64(); err == nil && f > 0 {
				portNum = int(f)
			}
			portVal.Close()
		}
		hostname := "0.0.0.0"
		hostVal, _ := pool.Eval("__workerHostname")
		if hostVal != nil {
			if h, err := hostVal.GoString(); err == nil && strings.TrimSpace(h) != "" {
				// An IPv6 literal may be written in brackets.
				hostname = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(h), "["), "]")
			}
			hostVal.Close()
		}
		addr := net.JoinHostPort(hostname, fmt.Sprintf("%d", portNum))

		fmt.Printf("Ramune multi-worker server (%d workers) on %s\n", workers, addr)
		if err := pool.ListenAndServe(addr, ""); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		}
	}

	// Single runtime execution: the program runs as Node.js runs a main
	// script (process's beforeExit and exit events, process.exitCode, and
	// an uncaught exception ending it with its exit code).
	kind, name := runmain.Main, filename
	if esm {
		kind = runmain.Module
		if filename == "-" {
			name = "[stdin]"
		}
	} else if filename == "-" {
		kind = runmain.Stdin
	}
	exitCode, err := runmain.Run(rt, name, string(code), kind, async)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	if exitCode != 0 {
		os.Exit(exitCode)
	}
	return

}

func replCmd(args []string) {
	fset := flag.NewFlagSet("repl", flag.ExitOnError)
	var packages packageList
	fset.Var(&packages, "p", "npm package to include (repeatable)")
	var location string
	fset.StringVar(&location, "location", "", locationUsage)
	fset.Parse(args)

	// Auto-load dependencies from package.json if no -p flags given.
	if len(packages) == 0 {
		if data, err := os.ReadFile("package.json"); err == nil {
			var pkg struct {
				Dependencies map[string]string `json:"dependencies"`
			}
			json.Unmarshal(data, &pkg)
			for name, version := range pkg.Dependencies {
				packages = append(packages, name+"@"+version)
			}
		}
	}

	var rtOpts []ramune.Option
	if location != "" {
		rtOpts = append(rtOpts, ramune.WithLocation(location))
	}
	rt, err := createRuntimeWithOpts(packages, rtOpts...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	defer rt.Close()

	printLogo()

	// Styles.
	promptStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("99")).Bold(true)
	contStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("242"))
	numStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("14"))   // cyan
	strStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("10"))   // green
	nullStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("242")) // gray
	errStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("9"))    // red

	// Tab completer using JSC globals.
	completer := &jsCompleter{rt: rt}

	// Setup readline.
	historyFile := filepath.Join(os.Getenv("HOME"), ".ramune_history")
	rl, err := readline.NewEx(&readline.Config{
		Prompt:          promptStyle.Render("ramune> "),
		HistoryFile:     historyFile,
		AutoComplete:    completer,
		InterruptPrompt: "^C",
		EOFPrompt:       "exit",
	})
	if err != nil {
		// Fallback to basic mode if readline fails.
		fmt.Fprintf(os.Stderr, "readline init failed, using basic mode: %v\n", err)
		replBasicMode(rt)
		return
	}
	defer rl.Close()

	fmt.Println(lipgloss.NewStyle().Bold(true).Render("ramune REPL") + " (" + backendName + " + TypeScript)")
	fmt.Println(nullStyle.Render("Type .help for commands, .exit or Ctrl+D to quit"))
	fmt.Println()

	var multiline string

	for {
		if multiline != "" {
			rl.SetPrompt(contStyle.Render("  ...> "))
		} else {
			rl.SetPrompt(promptStyle.Render("ramune> "))
		}

		line, err := rl.Readline()
		if err != nil { // EOF or interrupt
			fmt.Println()
			break
		}

		// Commands.
		if multiline == "" {
			switch strings.TrimSpace(line) {
			case ".exit":
				return
			case ".help":
				fmt.Println(lipgloss.NewStyle().Bold(true).Render("  Commands:"))
				fmt.Println("  .exit     Exit the REPL")
				fmt.Println("  .help     Show this help")
				fmt.Println("  .clear    Reset the runtime context")
				fmt.Println()
				fmt.Println(lipgloss.NewStyle().Bold(true).Render("  Features:"))
				fmt.Println("  - TypeScript supported (type annotations are stripped)")
				fmt.Println("  - Up/Down arrows for history")
				fmt.Println("  - Tab for autocomplete")
				fmt.Println("  - Multiline input (auto-detected)")
				continue
			case ".clear":
				rt.Close()
				rt, err = createRuntime(packages)
				if err != nil {
					fmt.Fprintln(os.Stderr, errStyle.Render("Failed to reset: "+err.Error()))
					os.Exit(1)
				}
				fmt.Println(nullStyle.Render("Context cleared"))
				continue
			case "":
				continue
			}
		}

		multiline += line + "\n"

		// Transpile TypeScript. Preserve module shape so REPL expressions
		// land in the runtime's global scope (not wrapped in an exports
		// IIFE). Broken/incomplete input leaves evalCode untouched so
		// the multiline-continuation logic below can catch EOF errors.
		// import() calls call the global import function
		// (internal/importcall), which resolves from the current directory.
		evalCode := importcall.Rewrite(multiline, "repl.ts")
		if r, err := tsgotranspile.Transpile(evalCode, tsgotranspile.Options{
			FileName: "repl.ts",
			Target:   tsgoTarget(),
			Module:   core.ModuleKindPreserve,
		}); err == nil && r.JS != "" && tsgotranspile.FirstError(r.Diagnostics) == nil {
			evalCode = r.JS
		}

		val, evalErr := rt.Eval(evalCode)
		if evalErr != nil {
			errMsg := evalErr.Error()
			if strings.Contains(errMsg, "Unexpected end of script") ||
				strings.Contains(errMsg, "Unexpected EOF") ||
				strings.Contains(errMsg, "Unterminated") {
				continue // multiline input
			}
			fmt.Fprintln(os.Stderr, errStyle.Render(errMsg))
			multiline = ""
			continue
		}

		multiline = ""
		if val != nil {
			if !val.IsUndefined() {
				output := val.String()
				// Use JSON.stringify for arrays and objects.
				if val.IsArray() || strings.HasPrefix(output, "[object") {
					if m, err := val.ToMap(); err == nil {
						if b, e := json.Marshal(m); e == nil {
							output = string(b)
						}
					} else if s, err := val.ToSlice(); err == nil {
						if b, e := json.Marshal(s); e == nil {
							output = string(b)
						}
					}
				}
				// Colorize output based on type.
				if val.IsNull() {
					fmt.Println(nullStyle.Render("null"))
				} else if output == "true" || output == "false" {
					fmt.Println(numStyle.Render(output))
				} else if _, parseErr := fmt.Sscanf(output, "%f", new(float64)); parseErr == nil {
					fmt.Println(numStyle.Render(output))
				} else if strings.HasPrefix(output, "{") || strings.HasPrefix(output, "[") {
					fmt.Println(output)
				} else {
					fmt.Println(strStyle.Render("'" + output + "'"))
				}
			}
			val.Close()
		}
	}
}

// jsCompleter implements readline.AutoCompleter for JSC globals.
type jsCompleter struct{ rt *ramune.Runtime }

func (c *jsCompleter) Do(line []rune, pos int) ([][]rune, int) {
	s := string(line[:pos])
	start := pos
	for start > 0 && (s[start-1] >= 'a' && s[start-1] <= 'z' ||
		s[start-1] >= 'A' && s[start-1] <= 'Z' ||
		s[start-1] >= '0' && s[start-1] <= '9' ||
		s[start-1] == '_') {
		start--
	}
	prefix := s[start:]
	if prefix == "" {
		return nil, 0
	}
	v, err := c.rt.Eval(fmt.Sprintf(
		`(function(){var r=[];for(var k in globalThis){if(k.indexOf(%q)===0)r.push(k)}return JSON.stringify(r.slice(0,20))})()`,
		prefix))
	if err != nil {
		return nil, 0
	}
	raw, _ := v.GoString()
	v.Close()
	var names []string
	json.Unmarshal([]byte(raw), &names)
	var candidates [][]rune
	for _, n := range names {
		candidates = append(candidates, []rune(n[len(prefix):]))
	}
	return candidates, len(prefix)
}

// replBasicMode is a fallback REPL without readline (for non-TTY).
func replBasicMode(rt *ramune.Runtime) {
	scanner := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("> ")
		if !scanner.Scan() {
			break
		}
		line := scanner.Text()
		if line == ".exit" {
			return
		}
		val, err := rt.Eval(line)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		if val != nil && !val.IsUndefined() {
			fmt.Println(val.String())
			val.Close()
		}
	}
}

// loadDotEnv sets the variables of envFile, or else of .env.local and .env,
// that the environment does not have. A variable that is already set wins,
// so the environment wins over both files and .env.local over .env, as in
// Bun.
func loadDotEnv(envFile string) {
	files := []string{".env.local", ".env"}
	if envFile != "" {
		files = []string{envFile}
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			if envFile != "" {
				fmt.Fprintf(os.Stderr, "warning: could not read %s: %v\n", f, err)
			}
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			idx := strings.IndexByte(line, '=')
			if idx < 0 {
				continue
			}
			key := strings.TrimSpace(line[:idx])
			val := strings.TrimSpace(line[idx+1:])
			if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
				val = val[1 : len(val)-1]
			}
			if _, exists := os.LookupEnv(key); !exists {
				os.Setenv(key, val)
			}
		}
	}
}

// lookupScript reads package.json and returns the command for the given script name.
func lookupScript(name string) (string, bool) {
	data, err := os.ReadFile("package.json")
	if err != nil {
		return "", false
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return "", false
	}
	cmd, ok := pkg.Scripts[name]
	return cmd, ok
}

// execScript runs a package.json script command via the shell.
func execScript(command string, extraArgs []string) {
	if len(extraArgs) > 0 {
		command += " " + strings.Join(extraArgs, " ")
	}
	cmd := exec.Command("sh", "-c", command)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// findEntryPoint reads package.json and returns the entry file and dependencies.
func findEntryPoint(dir string) (string, []string, error) {
	pkgPath := filepath.Join(dir, "package.json")
	data, err := os.ReadFile(pkgPath)
	if err != nil {
		// No package.json — try default files.
		for _, name := range []string{"index.ts", "index.js", "main.ts", "main.js"} {
			p := filepath.Join(dir, name)
			if _, err := os.Stat(p); err == nil {
				return p, nil, nil
			}
		}
		return "", nil, fmt.Errorf("no input file or package.json found")
	}

	var pkg struct {
		Main         string            `json:"main"`
		Scripts      map[string]string `json:"scripts"`
		Dependencies map[string]string `json:"dependencies"`
	}
	json.Unmarshal(data, &pkg)

	// Find entry point: main → scripts.start → index.ts → index.js
	entry := ""
	if pkg.Main != "" {
		entry = filepath.Join(dir, pkg.Main)
	} else if start, ok := pkg.Scripts["start"]; ok {
		// Parse "ramune run file.js" or just "file.js"
		parts := strings.Fields(start)
		entry = filepath.Join(dir, parts[len(parts)-1])
	} else {
		for _, name := range []string{"index.ts", "index.js", "main.ts", "main.js"} {
			p := filepath.Join(dir, name)
			if _, err := os.Stat(p); err == nil {
				entry = p
				break
			}
		}
	}

	if entry == "" {
		return "", nil, fmt.Errorf("no entry point found in package.json")
	}

	// Collect dependencies.
	var deps []string
	for name, version := range pkg.Dependencies {
		if version != "" && version != "*" {
			deps = append(deps, name+"@"+version)
		} else {
			deps = append(deps, name)
		}
	}

	return entry, deps, nil
}

// isTypeScript checks if the file is TypeScript.
func isTypeScript(filename string) bool {
	switch filepath.Ext(filename) {
	case ".ts", ".tsx", ".mts", ".cts":
		return true
	}
	return false
}

// transformTypeScript transpiles TypeScript to JavaScript via tsgo's
// emit pipeline. ModuleKindCommonJS makes tsgo produce `exports.foo = foo`
// / `module.exports = …` directly, so no post-processing is needed.
func transformTypeScript(filename string, code []byte) ([]byte, error) {
	// .mjs, .cjs, .mts and .cts force their module kind whatever the
	// options say. Feed them as .js or .ts, so that tsgo emits CommonJS, as
	// the runtime's own loader does (transpileSource in nodecompat_esm.go).
	feedName := filepath.Base(filename)
	switch filepath.Ext(feedName) {
	case ".mjs", ".cjs":
		feedName = strings.TrimSuffix(feedName, filepath.Ext(feedName)) + ".js"
	case ".mts", ".cts":
		feedName = strings.TrimSuffix(feedName, filepath.Ext(feedName)) + ".ts"
	}
	opts := tsgotranspile.Options{
		FileName:               feedName,
		Target:                 tsgoTarget(),
		Module:                 core.ModuleKindCommonJS,
		ExperimentalDecorators: true,
	}
	if filepath.Ext(filename) == ".tsx" {
		// .tsx defaults to the Ramune.tui JSX runtime so users can
		// write Bubbletea-style views as <Box>/<Text>/<Stack> JSX
		// without configuring tsconfig manually.
		opts.JSX = core.JsxEmitReact
		opts.JsxFactory = "Ramune.tui.h"
		opts.JsxFragmentFactory = "Ramune.tui.Fragment"
	}
	r, err := tsgotranspile.Transpile(string(code), opts)
	if err != nil {
		return nil, fmt.Errorf("TypeScript %s: %w", filepath.Base(filename), err)
	}
	if e := tsgotranspile.FirstError(r.Diagnostics); e != nil {
		return nil, fmt.Errorf("TypeScript %s: %w", filepath.Base(filename), e)
	}
	return []byte(r.JS), nil
}

// isESM reports whether the file filename, of code, is an ES module: a .mjs
// file, or one that is not a .cjs or .cts file and that its package scope's
// "type": "module" or its syntax (import and export statements,
// import.meta) makes one.
func isESM(filename string, code []byte) bool {
	switch filepath.Ext(filename) {
	case ".mjs":
		return true
	case ".cjs", ".cts":
		return false
	}
	if filename != "-" && packageScopeType(filename) == "module" {
		return true
	}
	// Check for import/export keywords, and import.meta, which Node's
	// module syntax detection takes too.
	src := string(code)
	importRe := regexp.MustCompile(`(?m)^\s*(import\s+|export\s+(default\s+|const\s+|function\s+|class\s+|let\s+|var\s+|\{))`)
	return importRe.MatchString(src) || importcall.UsesImportMeta(src, filename)
}

// packageScopeType returns the "type" field of the package.json of the
// package scope of the file filename, which Node's GetPackageScopeConfig
// finds: the first package.json in the file's directory or a parent of it,
// up to the root, but not one directly inside a node_modules directory. It
// returns "" when there is none, or when that package.json has no "type"
// or does not parse.
func packageScopeType(filename string) string {
	abs, err := filepath.Abs(filename)
	if err != nil {
		return ""
	}
	for dir := filepath.Dir(abs); filepath.Base(dir) != "node_modules"; {
		if data, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
			var pkg struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &pkg) != nil {
				return ""
			}
			return pkg.Type
		}
		// The root is its own parent: filepath.Dir of "/" is "/", and of
		// a volume such as `C:\` that volume.
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// isTypeScriptModule reports whether the TypeScript file filename, of code,
// is an ES module: a .mts file, or one that is not a .cts file and that the
// package's type or its syntax makes one (isESM).
func isTypeScriptModule(filename string, code []byte) bool {
	switch filepath.Ext(filename) {
	case ".mts":
		return true
	case ".cts":
		return false
	}
	return isESM(filename, code)
}

// esmEntryMeta returns the file whose module is the program's entry, an
// ES module, as its import.meta function takes it, and whether it is the
// main entry: the file absPath, or for the source on standard input
// (filename "-"), which has no file, the empty path, for which the function
// gives the URL Node gives it, and false (node - detects module syntax in
// its input, which does not make the main entry).
func esmEntryMeta(filename, absPath string) (name string, main bool) {
	if filename != "-" {
		return absPath, true
	}
	return "", false
}

// bundleESM uses esbuild Build API with bundling to resolve ESM imports.
// Falls back to transformESM on failure (e.g., no node_modules). It returns
// CommonJS code, and whether that has top-level await.
func bundleESM(filename string, code []byte) ([]byte, bool, error) {
	absPath := filename
	if filename == "-" || !filepath.IsAbs(filename) {
		cwd, _ := os.Getwd()
		if filename == "-" {
			absPath = filepath.Join(cwd, "stdin.mjs")
		} else {
			absPath = filepath.Join(cwd, filename)
		}
	}

	// Write source to temp file for stdin input.
	entryPoint := absPath
	if filename == "-" {
		tmpDir, err := os.MkdirTemp("", "ramune-esm-*")
		if err != nil {
			out, err := transformESM(filename, code)
			return out, true, err
		}
		defer os.RemoveAll(tmpDir)
		entryPoint = filepath.Join(tmpDir, "stdin.mjs")
		os.WriteFile(entryPoint, code, 0o644)
	}

	external := append(append([]string{}, ramune.NodeBuiltins...), "bun:sqlite", "ramune:sockets", "cloudflare:sockets", "native:*")

	// Each module of the bundle has its own import.meta, the entry's that
	// of the program's entry.
	metaName, metaMain := esmEntryMeta(filename, absPath)
	buildOptions := api.BuildOptions{
		EntryPoints: []string{entryPoint},
		Bundle:      true,
		Format:      api.FormatCommonJS,
		Platform:    api.PlatformNode,
		Write:       false,
		External:    external,
		LogLevel:    api.LogLevelSilent,
		MainFields:  importcall.NodeMainFields(),
		Conditions:  importcall.NodeConditions(),
		Plugins:     []api.Plugin{importcall.MetaPlugin(entryPoint, metaName, metaMain)},
	}
	// A require() of a package that esbuild cannot resolve throws when it
	// runs, as in Node.
	result := importcall.Build(&buildOptions)
	if len(result.Errors) == 0 && len(result.OutputFiles) != 0 {
		// esbuild bundles the import() calls of the files it bundles, and
		// leaves those of other modules, which call the program's import
		// function (internal/importcall).
		out := importcall.Rewrite(string(result.OutputFiles[0].Contents), "bundle.js")
		return []byte(out), false, nil
	}

	buildOptions.Format = api.FormatESModule
	buildOptions.Define = map[string]string{"import.meta": "{}"}
	result = api.Build(buildOptions)
	if len(result.Errors) == 0 && len(result.OutputFiles) != 0 {
		out := string(result.OutputFiles[0].Contents)
		if tsgotranspile.HasTopLevelAwait(out, "bundle.js") {
			// Before tsgo, whose CommonJS emit would make import() calls
			// require() calls.
			converted, err := transpileBundledESM(importcall.Rewrite(out, "bundle.js"))
			if err == nil {
				return []byte(converted), true, nil
			}
		}
	}

	// Fall back to regex-based transform if neither bundle shape can run.
	out, err := transformESM(filename, code)
	return out, true, err
}

func transpileBundledESM(source string) (string, error) {
	r, err := tsgotranspile.Transpile(source, tsgotranspile.Options{
		FileName: "bundle.js",
		Target:   tsgoTarget(),
		Module:   core.ModuleKindCommonJS,
	})
	if err != nil {
		return "", err
	}
	if e := tsgotranspile.FirstError(r.Diagnostics); e != nil {
		return "", e
	}
	return r.JS, nil
}

// transformESM transpiles ESM to IIFE using esbuild (single-file, no bundling).
func transformESM(filename string, code []byte) ([]byte, error) {
	absPath := filename
	if filename == "-" {
		absPath = "stdin.mjs"
	}

	// Use esbuild Transform API (not Build) with ESM format, then wrap.
	transformed := api.Transform(string(code), api.TransformOptions{
		Sourcefile: filepath.Base(absPath),
		Loader:     api.LoaderJS,
		Format:     api.FormatESModule,
		Target:     esbuildTarget(),
	})

	result := struct {
		Errors      []api.Message
		OutputFiles []api.OutputFile
	}{
		Errors: transformed.Errors,
	}
	if len(transformed.Errors) == 0 {
		// Wrap in async IIFE to support top-level await.
		// Replace import statements with require() calls.
		out := string(transformed.Code)
		// Convert `import X from "Y"` → `const X = require("Y")`
		// Convert `import { A, B } from "Y"` → `const { A, B } = require("Y")`
		importRe := regexp.MustCompile(`import\s+(\{[^}]+\}|\w+)\s+from\s+("[^"]+"|'[^']+');?\n?`)
		out = importRe.ReplaceAllStringFunc(out, func(match string) string {
			parts := importRe.FindStringSubmatch(match)
			if len(parts) < 3 {
				return match
			}
			binding := parts[1]
			mod := parts[2]
			// Default import: `import X from "Y"` → `const X = require(Y).default || require(Y)`
			if !strings.HasPrefix(binding, "{") {
				return fmt.Sprintf("const %s = (function() { var _m = require(%s); return _m.default !== undefined ? _m.default : _m; })();\n", binding, mod)
			}
			return fmt.Sprintf("const %s = require(%s);\n", binding, mod)
		})
		// Remove export statements: `export default X` → `X`, `export const X` → `const X`
		out = regexp.MustCompile(`export\s+default\s+`).ReplaceAllString(out, "")
		out = regexp.MustCompile(`export\s+(const|let|var|function|class)\s+`).ReplaceAllString(out, "$1 ")
		// Remove export blocks: `export { X, Y };`
		out = regexp.MustCompile(`(?m)^export\s*\{[^}]*\};?\s*$`).ReplaceAllString(out, "")

		// The code runs in an async function (top-level await). Its import()
		// calls call the program's import function, and its import.meta
		// the program's import.meta function (internal/importcall).
		absFile := filename
		if filename != "-" {
			if abs, err := filepath.Abs(filename); err == nil {
				absFile = abs
			}
		}
		metaName, metaMain := esmEntryMeta(filename, absFile)
		result.OutputFiles = []api.OutputFile{{Contents: []byte(importcall.RewriteModule(out, "bundle.js", importcall.MetaArguments(metaName, metaMain)))}}
	}

	if len(result.Errors) > 0 {
		msgs := make([]string, len(result.Errors))
		for i, e := range result.Errors {
			msgs[i] = e.Text
		}
		return nil, fmt.Errorf("ESM transform: %s", strings.Join(msgs, "; "))
	}

	if len(result.OutputFiles) == 0 {
		return code, nil
	}
	return result.OutputFiles[0].Contents, nil
}

type testResult struct {
	Name    string `json:"name"`
	Pass    bool   `json:"pass"`
	MS      int    `json:"ms"`
	Error   string `json:"error"`
	Skipped bool   `json:"skipped"`
	Todo    bool   `json:"todo"`
}

func runTestFile(file string, packages packageList) ([]testResult, error) {
	return runTestFileWithTimeout(file, packages, 0)
}

// runTestFileWithTimeout runs a test file in a runtime of its own: the file
// registers its tests, then the test API runs them, awaiting each, with
// timeoutMS as the default timeout of a test or hook (0 keeps the API's,
// 5000 ms; a negative value means none). When the run stops before it ends (a test waits for something
// nothing can settle), the results so far come back with a failure for the
// test that was running.
func runTestFileWithTimeout(file string, packages packageList, timeoutMS int) ([]testResult, error) {
	code, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}

	rt, err := createRuntime(packages)
	if err != nil {
		return nil, err
	}
	defer rt.Close()

	if err := rt.Exec(testFrameworkJS); err != nil {
		return nil, err
	}
	if timeoutMS != 0 {
		if err := rt.Exec(fmt.Sprintf("__ramuneTest.setDefaultTimeout(%d)", timeoutMS)); err != nil {
			return nil, err
		}
	}

	// Set __filename/__dirname.
	abs, _ := filepath.Abs(file)
	rt.Exec(fmt.Sprintf(`globalThis.__filename = %q; globalThis.__dirname = %q;`,
		abs, filepath.Dir(abs)))

	// Transpile TypeScript, and JavaScript that uses ESM syntax. Its import()
	// calls call the import function of the file (internal/importcall,
	// __filename), rewritten before tsgo, whose CommonJS emit would make
	// them require() calls.
	src := importcall.Rewrite(string(code), file)
	if isTypeScript(file) || isESM(file, code) {
		transformed, err := transformTypeScript(file, []byte(src))
		if err != nil {
			return nil, err
		}
		src = string(transformed)
	}

	if err := rt.Exec(src); err != nil {
		return nil, err
	}

	var results []testResult
	v, runErr := rt.EvalAsync("__ramuneTest.run()")
	if runErr == nil {
		resultsJSON, err := v.GoString()
		v.Close()
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(resultsJSON), &results); err != nil {
			return nil, err
		}
		return results, nil
	}
	p, err := rt.Eval("__ramuneTest.partial()")
	if err != nil {
		return nil, runErr
	}
	partialJSON, _ := p.GoString()
	p.Close()
	var partial struct {
		Results []testResult `json:"results"`
		Running string       `json:"running"`
	}
	if err := json.Unmarshal([]byte(partialJSON), &partial); err != nil {
		return nil, runErr
	}
	name := partial.Running
	if name == "" {
		name = filepath.Base(file)
	}
	return append(partial.Results, testResult{Name: name, Error: runErr.Error()}), nil
}

// testFrameworkJS is ramune test's test API (testframework.js): describe,
// test, expect and the rest, as globals and as the bun:test module.
//
//go:embed testframework.js
var testFrameworkJS string

// isTestFile reports whether a file is a test file, by bun test's names:
// *.test, *_test, *.spec or *_spec, with .js, .ts or .tsx.
func isTestFile(name string) bool {
	for _, ext := range []string{".js", ".ts", ".tsx"} {
		base, ok := strings.CutSuffix(name, ext)
		if !ok {
			continue
		}
		for _, suffix := range []string{".test", "_test", ".spec", "_spec"} {
			if strings.HasSuffix(base, suffix) {
				return true
			}
		}
	}
	return false
}

func testCmd(args []string) {
	fset := flag.NewFlagSet("test", flag.ExitOnError)
	var packages packageList
	fset.Var(&packages, "p", "npm package to include (repeatable)")
	timeoutMS := fset.Int("timeout", 5000, "default timeout of each test and hook, in milliseconds (0 = none)")
	cliflag.Parse(fset, args)

	// Find test files.
	pattern := "."
	if fset.NArg() > 0 {
		pattern = fset.Arg(0)
	}

	var testFiles []string
	filepath.Walk(pattern, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			if info != nil && info.IsDir() && info.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if isTestFile(info.Name()) {
			testFiles = append(testFiles, path)
		}
		return nil
	})

	if len(testFiles) == 0 {
		fmt.Fprintln(os.Stderr, "No test files found")
		os.Exit(1)
	}

	totalPass := 0
	totalFail := 0
	totalSkip := 0
	startTime := time.Now()

	for _, file := range testFiles {
		fmt.Fprintf(os.Stderr, " %s\n", file)

		timeout := *timeoutMS
		if timeout == 0 {
			timeout = -1 // no timeout
		}
		results, err := runTestFileWithTimeout(file, packages, timeout)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  error: %v\n", err)
			totalFail++
			continue
		}

		for _, r := range results {
			if r.Skipped {
				totalSkip++
				fmt.Fprintf(os.Stderr, "  \033[33m○\033[0m %s (skipped)\n", r.Name)
			} else if r.Todo {
				totalSkip++
				fmt.Fprintf(os.Stderr, "  \033[35m◌\033[0m %s (todo)\n", r.Name)
			} else if r.Pass {
				totalPass++
				fmt.Fprintf(os.Stderr, "  \033[32m✓\033[0m %s (%dms)\n", r.Name, r.MS)
			} else {
				totalFail++
				fmt.Fprintf(os.Stderr, "  \033[31m✗\033[0m %s (%dms)\n", r.Name, r.MS)
				fmt.Fprintf(os.Stderr, "    \033[31m%s\033[0m\n", r.Error)
			}
		}
	}

	elapsed := time.Since(startTime)
	fmt.Fprintln(os.Stderr)
	skipStr := ""
	if totalSkip > 0 {
		skipStr = fmt.Sprintf(", \033[33m%d skipped\033[0m", totalSkip)
	}
	if totalFail > 0 {
		fmt.Fprintf(os.Stderr, " \033[32m%d passed\033[0m, \033[31m%d failed\033[0m%s (%v)\n", totalPass, totalFail, skipStr, elapsed.Round(time.Millisecond))
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, " \033[32m%d passed\033[0m%s (%v)\n", totalPass, skipStr, elapsed.Round(time.Millisecond))
}

func setupJITCmd() {
	if !backendJIT {
		fmt.Println("This ramune runs on " + backendName + ", which has no JIT. No setup needed.")
		fmt.Println("A ramune built with -tags jsc runs on JavaScriptCore and its JIT.")
		return
	}
	if goruntime.GOOS != "darwin" {
		fmt.Println("JIT is enabled by default on Linux. No setup needed.")
		return
	}

	// Find the ramune binary.
	binPath, err := exec.LookPath("ramune")
	if err != nil {
		binPath = filepath.Join(os.Getenv("GOPATH"), "bin", "ramune")
		if os.Getenv("GOPATH") == "" {
			home, _ := os.UserHomeDir()
			binPath = filepath.Join(home, "go", "bin", "ramune")
		}
	}

	if _, err := os.Stat(binPath); err != nil {
		fmt.Fprintf(os.Stderr, "Cannot find ramune binary at %s\n", binPath)
		os.Exit(1)
	}

	// Write entitlements to temp file.
	entitlements := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>com.apple.security.cs.allow-jit</key>
    <true/>
    <key>com.apple.security.cs.allow-unsigned-executable-memory</key>
    <true/>
</dict>
</plist>`
	tmpFile := filepath.Join(os.TempDir(), "ramune-entitlements.plist")
	os.WriteFile(tmpFile, []byte(entitlements), 0o644)
	defer os.Remove(tmpFile)

	// Sign.
	cmd := exec.Command("codesign", "--force", "--sign", "-", "--entitlements", tmpFile, binPath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to sign: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("JIT enabled for %s\n", binPath)
	fmt.Println("JavaScriptCore will now use its JIT compiler for full performance.")
}

func initCmd() {
	if _, err := os.Stat("package.json"); err == nil {
		fmt.Fprintln(os.Stderr, "package.json already exists")
		os.Exit(1)
	}
	cwd, _ := os.Getwd()
	name := filepath.Base(cwd)
	pkg := map[string]any{
		"name":         name,
		"version":      "1.0.0",
		"main":         "index.ts",
		"type":         "module",
		"dependencies": map[string]string{},
	}
	data, _ := json.MarshalIndent(pkg, "", "  ")
	os.WriteFile("package.json", append(data, '\n'), 0o644)
	fmt.Println("Created package.json")
}

func addCmd(args []string) {
	// Parse -d flag for devDependencies.
	dev := false
	var packages []string
	for _, a := range args {
		if a == "-d" {
			dev = true
		} else {
			packages = append(packages, a)
		}
	}

	if len(packages) == 0 {
		fmt.Fprintln(os.Stderr, "usage: ramune add [-d] <package> [package...]")
		os.Exit(1)
	}

	// Read or create package.json.
	var pkg map[string]any
	if data, err := os.ReadFile("package.json"); err == nil {
		json.Unmarshal(data, &pkg)
	} else {
		pkg = map[string]any{"name": "app", "version": "1.0.0", "dependencies": map[string]string{}}
	}

	depsKey := "dependencies"
	if dev {
		depsKey = "devDependencies"
	}

	deps, _ := pkg[depsKey].(map[string]any)
	if deps == nil {
		deps = map[string]any{}
	}

	// Resolve each package from the npm registry to get the actual version.
	for _, arg := range packages {
		name := arg
		versionRange := "latest"
		if i := strings.LastIndex(arg, "@"); i > 0 {
			name = arg[:i]
			versionRange = arg[i+1:]
		}

		resolved, err := registry.ResolvePackage(name, versionRange)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		deps[name] = "^" + resolved.Version
		fmt.Printf("+ %s@%s\n", name, resolved.Version)
	}

	pkg[depsKey] = deps
	data, _ := json.MarshalIndent(pkg, "", "  ")
	os.WriteFile("package.json", append(data, '\n'), 0o644)

	// Install packages.
	installCmd()
}

func removeCmd(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: ramune remove <package> [package...]")
		os.Exit(1)
	}

	data, err := os.ReadFile("package.json")
	if err != nil {
		fmt.Fprintln(os.Stderr, "No package.json found")
		os.Exit(1)
	}

	var pkg map[string]any
	json.Unmarshal(data, &pkg)

	deps, _ := pkg["dependencies"].(map[string]any)
	devDeps, _ := pkg["devDependencies"].(map[string]any)
	for _, name := range args {
		delete(deps, name)
		if devDeps != nil {
			delete(devDeps, name)
		}
		os.RemoveAll(filepath.Join("node_modules", name))
		fmt.Printf("- %s\n", name)
	}

	pkg["dependencies"] = deps
	if devDeps != nil {
		pkg["devDependencies"] = devDeps
	}
	out, _ := json.MarshalIndent(pkg, "", "  ")
	os.WriteFile("package.json", append(out, '\n'), 0o644)

	// Update lockfile.
	lf, _ := registry.ReadLockfile("ramune.lock")
	if lf != nil {
		for key := range lf.Packages {
			for _, name := range args {
				if strings.HasPrefix(key, name+"@") {
					delete(lf.Packages, key)
				}
			}
		}
		registry.WriteLockfile("ramune.lock", lf)
	}
}

func installCmd() {
	data, err := os.ReadFile("package.json")
	if err != nil {
		fmt.Fprintln(os.Stderr, "No package.json found")
		os.Exit(1)
	}

	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	json.Unmarshal(data, &pkg)
	// Merge dependencies and devDependencies.
	allDeps := make(map[string]string)
	for name, version := range pkg.Dependencies {
		allDeps[name] = version
	}
	for name, version := range pkg.DevDependencies {
		allDeps[name] = version
	}
	if len(allDeps) == 0 {
		fmt.Println("No dependencies to install")
		return
	}

	// Check for lockfile. It covers the dependencies when it pins a
	// version of each that satisfies package.json's range; then the
	// install needs no resolution, as npm's does.
	lf, _ := registry.ReadLockfile("ramune.lock")
	covered := lf != nil && len(lf.Packages) > 0
	if covered {
		for name, version := range allDeps {
			if !registry.LockSatisfies(lf, name, version) {
				covered = false
				break
			}
		}
	}
	if covered {
		fmt.Println("Installing from ramune.lock...")
		if err := registry.InstallFromLockfile(lf, "node_modules"); err != nil {
			fmt.Fprintf(os.Stderr, "install failed: %v\n", err)
			os.Exit(1)
		}
	} else {
		// Resolve what the lockfile lacks (or everything, without one),
		// keeping the versions it pins where they satisfy the ranges, and
		// write the closure back: the lockfile gains the new packages and
		// keeps the old pins.
		fmt.Println("Resolving packages...")
		resolved, err := registry.ResolveAndInstallWithLock(allDeps, lf, "node_modules")
		if err != nil {
			fmt.Fprintf(os.Stderr, "install failed: %v\n", err)
			os.Exit(1)
		}
		registry.WriteLockfile("ramune.lock", registry.LockfileFromResolved(resolved))
	}
	fmt.Println("Done")
}

func evalCmd(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "error: no expression specified")
		os.Exit(1)
	}

	// import() calls call the global import function (internal/importcall),
	// which resolves from the current directory.
	expr := importcall.Rewrite(strings.Join(args, " "), "eval.ts")

	// Transpile TypeScript type annotations if present. Preserve module
	// shape so a bare expression stays evaluable (no exports IIFE wrap).
	if r, err := tsgotranspile.Transpile(expr, tsgotranspile.Options{
		FileName: "eval.ts",
		Target:   tsgoTarget(),
		Module:   core.ModuleKindPreserve,
	}); err == nil && r.JS != "" && tsgotranspile.FirstError(r.Diagnostics) == nil {
		jsCode := strings.TrimRight(r.JS, "\n\r\t ")
		// If the result contains multiple statements, wrap in an IIFE
		// that returns the last expression.
		lines := strings.Split(jsCode, "\n")
		if len(lines) > 1 {
			last := strings.TrimRight(lines[len(lines)-1], "; ")
			prev := strings.Join(lines[:len(lines)-1], "\n")
			expr = fmt.Sprintf("(function(){%s; return %s})()", prev, last)
		} else {
			expr = strings.TrimRight(jsCode, ";")
		}
	}

	rt, err := createRuntime(nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	defer rt.Close()

	val, err := rt.EvalAsync(expr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	defer val.Close()

	if !val.IsUndefined() && !val.IsNull() {
		fmt.Println(val.String())
	}
}

func skillsCmd(args []string) {
	if len(args) == 0 || args[0] != "install" {
		fmt.Fprintln(os.Stderr, "usage: ramune skills install")
		os.Exit(1)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	data, _ := skillsFS.ReadFile("skills/ramune/SKILL.md")
	targets := []string{
		filepath.Join(home, ".agents", "skills", "ramune"),
		filepath.Join(".claude", "skills", "ramune"),
	}
	for _, dir := range targets {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), data, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
	}
	fmt.Println("+ ramune skill installed")
	fmt.Printf("  %s\n", filepath.Join(home, ".agents", "skills", "ramune", "SKILL.md"))
	fmt.Printf("  %s\n", filepath.Join(".claude", "skills", "ramune", "SKILL.md"))
}

// benchCmd implements `ramune bench [dir|file]`.
// Runs .bench.js/.bench.ts files and reports timing results.
func benchCmd(args []string) {
	fset := flag.NewFlagSet("bench", flag.ExitOnError)
	var packages packageList
	fset.Var(&packages, "p", "npm package to include (repeatable)")
	cliflag.Parse(fset, args)

	pattern := "."
	if fset.NArg() > 0 {
		pattern = fset.Arg(0)
	}

	var benchFiles []string
	filepath.Walk(pattern, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			if info != nil && info.IsDir() && info.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		name := info.Name()
		if strings.HasSuffix(name, ".bench.js") || strings.HasSuffix(name, ".bench.ts") {
			benchFiles = append(benchFiles, path)
		}
		return nil
	})

	if len(benchFiles) == 0 {
		fmt.Fprintln(os.Stderr, "No bench files found (*.bench.js, *.bench.ts)")
		os.Exit(1)
	}

	benchFramework := `
globalThis.__benches = [];

globalThis.bench = function(name, fn, opts) {
	opts = opts || {};
	var iterations = opts.iterations || 1000;
	var warmup = opts.warmup || 100;
	// Warmup
	for (var i = 0; i < warmup; i++) fn();
	// Measure
	var start = Date.now();
	for (var i = 0; i < iterations; i++) fn();
	var elapsed = Date.now() - start;
	var opsPerSec = Math.round(iterations / (elapsed / 1000));
	var nsPerOp = Math.round((elapsed * 1000000) / iterations);
	globalThis.__benches.push({name: name, iterations: iterations, ms: elapsed, opsPerSec: opsPerSec, nsPerOp: nsPerOp});
};
`

	for _, file := range benchFiles {
		fmt.Fprintf(os.Stderr, " %s\n", file)

		code, err := os.ReadFile(file)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  error: %v\n", err)
			continue
		}

		rt, err := createRuntime(packages)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  error: %v\n", err)
			continue
		}

		rt.Exec(benchFramework)

		abs, _ := filepath.Abs(file)
		rt.Exec(fmt.Sprintf(`globalThis.__filename=%q;globalThis.__dirname=%q;`, abs, filepath.Dir(abs)))

		src := importcall.Rewrite(string(code), file)
		if isTypeScript(file) {
			transformed, err := transformTypeScript(file, []byte(src))
			if err != nil {
				fmt.Fprintf(os.Stderr, "  error: %v\n", err)
				rt.Close()
				continue
			}
			src = string(transformed)
		}

		if err := rt.Exec(src); err != nil {
			fmt.Fprintf(os.Stderr, "  error: %v\n", err)
			rt.Close()
			continue
		}

		v, err := rt.Eval("JSON.stringify(globalThis.__benches)")
		if err != nil {
			rt.Close()
			continue
		}
		resultsJSON, _ := v.GoString()
		v.Close()
		rt.Close()

		var results []struct {
			Name       string `json:"name"`
			Iterations int    `json:"iterations"`
			MS         int    `json:"ms"`
			OpsPerSec  int    `json:"opsPerSec"`
			NsPerOp    int    `json:"nsPerOp"`
		}
		json.Unmarshal([]byte(resultsJSON), &results)

		for _, r := range results {
			fmt.Fprintf(os.Stderr, "  %s: %d ops/s (%d ns/op, %d iterations in %dms)\n",
				r.Name, r.OpsPerSec, r.NsPerOp, r.Iterations, r.MS)
		}
	}
}

// buildCmd implements `ramune build <file> [--outdir=dist] [--minify] [--bundle]`.
// Wraps esbuild (already a dependency) as a CLI command.
func buildCmd(args []string) {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	var outdir, outfile, format, platform string
	var minify, bundle, sourcemap bool
	fs.StringVar(&outdir, "outdir", "", "output directory")
	fs.StringVar(&outfile, "outfile", "", "output file (single entry)")
	fs.StringVar(&format, "format", "", "output format: esm, cjs, iife")
	fs.StringVar(&platform, "platform", "browser", "target platform: browser, node")
	fs.BoolVar(&minify, "minify", false, "minify output")
	fs.BoolVar(&bundle, "bundle", false, "bundle dependencies")
	fs.BoolVar(&sourcemap, "sourcemap", false, "generate source maps")
	cliflag.Parse(fs, args)

	entries := fs.Args()
	if len(entries) == 0 {
		fmt.Fprintln(os.Stderr, "usage: ramune build <file...> [--outdir=dist] [--minify] [--bundle]")
		os.Exit(1)
	}

	opts := api.BuildOptions{
		EntryPoints: entries,
		Write:       true,
		LogLevel:    api.LogLevelInfo,
	}

	if outdir != "" {
		opts.Outdir = outdir
	} else if outfile != "" {
		opts.Outfile = outfile
	} else {
		opts.Outdir = "dist"
	}

	if bundle {
		opts.Bundle = true
	}
	if minify {
		opts.MinifySyntax = true
		opts.MinifyWhitespace = true
		opts.MinifyIdentifiers = true
	}
	if sourcemap {
		opts.Sourcemap = api.SourceMapLinked
	}
	switch format {
	case "esm":
		opts.Format = api.FormatESModule
	case "cjs":
		opts.Format = api.FormatCommonJS
	case "iife":
		opts.Format = api.FormatIIFE
	}
	switch platform {
	case "node":
		opts.Platform = api.PlatformNode
	default:
		opts.Platform = api.PlatformBrowser
	}

	result := api.Build(opts)
	if len(result.Errors) > 0 {
		os.Exit(1)
	}
}

// execPkgCmd implements `ramune x <package> [args...]` (like npx).
// It installs the package to a temp dir, finds its bin entry, and runs it.
func execPkgCmd(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: ramune x <package> [args...]")
		os.Exit(1)
	}

	pkgSpec := args[0]
	pkgArgs := args[1:]

	// Parse "cowsay@1" into name + version.
	pkgName := pkgSpec
	if i := strings.LastIndex(pkgSpec, "@"); i > 0 {
		pkgName = pkgSpec[:i]
	}
	// Handle scoped packages: @scope/pkg
	if strings.HasPrefix(pkgSpec, "@") {
		if slash := strings.Index(pkgSpec, "/"); slash > 0 {
			rest := pkgSpec[slash+1:]
			if at := strings.LastIndex(rest, "@"); at > 0 {
				pkgName = pkgSpec[:slash+1+at]
			} else {
				pkgName = pkgSpec
			}
		}
	}

	// Create temp work dir.
	workDir, err := os.MkdirTemp("", "ramune-x-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	defer os.RemoveAll(workDir)

	// Detect package manager.
	pmCmd := "npm"
	if _, err := exec.LookPath("bun"); err == nil {
		pmCmd = "bun"
	}

	// Write minimal package.json.
	os.WriteFile(filepath.Join(workDir, "package.json"), []byte(`{"name":"ramune-x","private":true}`), 0o644)

	// Install the package.
	installArgs := []string{"install", pkgSpec}
	if pmCmd == "npm" {
		installArgs = append(installArgs, "--no-fund", "--no-audit")
	}
	cmd := exec.Command(pmCmd, installArgs...)
	cmd.Dir = workDir
	cmd.Stderr = os.Stderr
	if out, err := cmd.Output(); err != nil {
		fmt.Fprintf(os.Stderr, "install failed: %v\n%s\n", err, out)
		os.Exit(1)
	}

	// Find the bin entry in the installed package.
	binPath := findPackageBin(workDir, pkgName)
	if binPath == "" {
		fmt.Fprintf(os.Stderr, "error: no bin entry found for %s\n", pkgName)
		os.Exit(1)
	}

	// Read the bin script.
	code, err := os.ReadFile(binPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	// Set up runtime.
	rt, err := createRuntimeWithOpts([]string{pkgSpec})
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	defer rt.Close()

	// Provide process.argv.
	jsArgs := `["ramune","` + pkgName + `"`
	for _, a := range pkgArgs {
		jsArgs += `,"` + strings.ReplaceAll(strings.ReplaceAll(a, `\`, `\\`), `"`, `\"`) + `"`
	}
	jsArgs += `]`
	rt.Exec(`if(typeof process!=='undefined')process.argv=` + jsArgs)
	rt.Exec(fmt.Sprintf(`globalThis.__filename=%q;globalThis.__dirname=%q;`, binPath, filepath.Dir(binPath)))

	// Execute: the bin script is the main module.
	exitCode, err := runmain.Run(rt, binPath, string(code), runmain.Main, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	if exitCode != 0 {
		rt.Close()
		os.RemoveAll(workDir)
		os.Exit(exitCode)
	}
}

// findPackageBin looks for the "bin" field in a package's package.json.
func findPackageBin(workDir, pkgName string) string {
	pkgJSONPath := filepath.Join(workDir, "node_modules", pkgName, "package.json")
	data, err := os.ReadFile(pkgJSONPath)
	if err != nil {
		return ""
	}
	var pkg map[string]any
	json.Unmarshal(data, &pkg)

	// "bin" can be a string or an object.
	switch bin := pkg["bin"].(type) {
	case string:
		return filepath.Join(workDir, "node_modules", pkgName, bin)
	case map[string]any:
		// Try the package name first, then any entry.
		baseName := pkgName
		if slash := strings.LastIndex(pkgName, "/"); slash >= 0 {
			baseName = pkgName[slash+1:]
		}
		if path, ok := bin[baseName].(string); ok {
			return filepath.Join(workDir, "node_modules", pkgName, path)
		}
		for _, path := range bin {
			if s, ok := path.(string); ok {
				return filepath.Join(workDir, "node_modules", pkgName, s)
			}
		}
	}

	// Fallback: try "main" field.
	if main, ok := pkg["main"].(string); ok {
		return filepath.Join(workDir, "node_modules", pkgName, main)
	}
	return ""
}
