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
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/ergochat/readline"
	"github.com/evanw/esbuild/pkg/api"
	"github.com/i2y/ramune"
	"github.com/i2y/ramune/internal/cliflag"
	"github.com/i2y/ramune/internal/importcall"
	"github.com/i2y/ramune/internal/modformat"
	"github.com/i2y/ramune/internal/namedscript"
	"github.com/i2y/ramune/internal/nodecolor"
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
	case "install", "i":
		installCmd(os.Args[2:])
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
  add <pkg...>      Add npm packages to package.json and install them
  remove <pkg...>   Remove npm packages from package.json and node_modules
  install [pkg...]  Install packages from package.json (with packages, add them)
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

// allowFlagsError is the error for --allow-* flags of fs without a policy
// that they would be exceptions to: the script would run with every
// permission, where the flags read as if it had only those.
func allowFlagsError(fs *flag.FlagSet, restricted bool) error {
	if restricted {
		return nil
	}
	var given []string
	fs.Visit(func(f *flag.Flag) {
		if strings.HasPrefix(f.Name, "allow-") {
			given = append(given, "--"+f.Name)
		}
	})
	if len(given) == 0 {
		return nil
	}
	return fmt.Errorf("%s without --sandbox restricts nothing: add --sandbox to deny everything else", strings.Join(given, ", "))
}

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

	if err := allowFlagsError(fs, sandbox); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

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
				if sandbox || docker {
					fmt.Fprintf(os.Stderr, "error: %q is a script of package.json, which runs in a shell outside the sandbox: name the file to run instead\n", filename)
					os.Exit(1)
				}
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

	// An ES module entry is the module loader's. TypeScript's module
	// formats stay TypeScript for it (the loader compiles them), and the
	// runtime compiles a CommonJS file from its source (runmain.File).
	// Only the code of the multi-worker server and of standard input is
	// compiled here.
	var esm bool
	if isTypeScript(filename) {
		esm = modformat.IsTypeScriptModule(filename, code)
	} else {
		esm = modformat.IsESM(filename, code)
	}
	async := false
	if !esm && (workers > 0 || filename == "-") {
		if isTypeScript(filename) {
			rewritten := importcall.Rewrite(string(code), filename)
			code, err = transformTypeScript(filename, []byte(rewritten))
			if err != nil {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				os.Exit(1)
			}
		}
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
		// module runs through each runtime's module loader. A file's URL is
		// its own; standard input, which has no file, is a data URL.
		script := string(code)
		if esm {
			var entryURL string
			if filename == "-" {
				entryURL = "data:text/javascript;base64," + base64.StdEncoding.EncodeToString(code)
			} else {
				slash := filepath.ToSlash(filename)
				if !strings.HasPrefix(slash, "/") {
					slash = "/" + slash
				}
				entryURL = (&url.URL{Scheme: "file", Path: slash}).String()
			}
			quotedURL, _ := json.Marshal(entryURL)
			script = "import(" + string(quotedURL) + ").catch(function(error) { setTimeout(function() { throw error; }, 0); });\n"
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
	kind, name, entry := runmain.Main, filename, code
	if esm {
		kind = runmain.Module
		if filename == "-" {
			name = "[stdin]"
		}
	} else if filename == "-" {
		kind = runmain.Stdin
	} else {
		// The runtime compiles a file's CommonJS entry from its source, as
		// RunFile does, so that its stack frames show the source's
		// positions.
		kind, entry = runmain.File, originalCode
	}
	exitCode, err := runmain.Run(rt, name, string(entry), kind, async)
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
			// The input stays sloppy code, as in Node's REPL, and a
			// declaration's value is undefined, not the directive's.
			NoImplicitUseStrict: true,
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
	// A CommonJS file stays as strict as its source, as Node runs it, and
	// an ES module is strict code, also one without import or export.
	var esm bool
	if isTypeScript(filename) {
		esm = modformat.IsTypeScriptModule(filename, code)
	} else {
		esm = modformat.IsESM(filename, code)
	}
	opts := tsgotranspile.Options{
		FileName:               feedName,
		Target:                 tsgoTarget(),
		Module:                 core.ModuleKindCommonJS,
		ExperimentalDecorators: true,
		NoImplicitUseStrict:    !esm,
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

	// The framework is the runtime's own code.
	if err := namedscript.ExecInternal(rt, namedscript.Internal, testFrameworkJS); err != nil {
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
	if isTypeScript(file) || modformat.IsESM(file, code) {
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
	useColor := nodecolor.ShouldColorizeFD(2)
	color := func(code, text string) string {
		if !useColor {
			return text
		}
		return "\033[" + code + "m" + text + "\033[0m"
	}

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
				fmt.Fprintf(os.Stderr, "  %s %s (skipped)\n", color("33", "○"), r.Name)
			} else if r.Todo {
				totalSkip++
				fmt.Fprintf(os.Stderr, "  %s %s (todo)\n", color("35", "◌"), r.Name)
			} else if r.Pass {
				totalPass++
				fmt.Fprintf(os.Stderr, "  %s %s (%dms)\n", color("32", "✓"), r.Name, r.MS)
			} else {
				totalFail++
				fmt.Fprintf(os.Stderr, "  %s %s (%dms)\n", color("31", "✗"), r.Name, r.MS)
				fmt.Fprintf(os.Stderr, "    %s\n", color("31", r.Error))
			}
		}
	}

	elapsed := time.Since(startTime)
	fmt.Fprintln(os.Stderr)
	skipStr := ""
	if totalSkip > 0 {
		skipStr = fmt.Sprintf(", %s", color("33", fmt.Sprintf("%d skipped", totalSkip)))
	}
	if totalFail > 0 {
		fmt.Fprintf(os.Stderr, " %s, %s%s (%v)\n", color("32", fmt.Sprintf("%d passed", totalPass)), color("31", fmt.Sprintf("%d failed", totalFail)), skipStr, elapsed.Round(time.Millisecond))
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, " %s%s (%v)\n", color("32", fmt.Sprintf("%d passed", totalPass)), skipStr, elapsed.Round(time.Millisecond))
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
	name, _ := json.Marshal(initPackageName(filepath.Base(cwd)))
	content := "{\n  \"name\": " + string(name) + ",\n  \"version\": \"1.0.0\",\n  \"main\": \"index.ts\",\n  \"type\": \"module\",\n  \"dependencies\": {}\n}\n"
	if err := os.WriteFile("package.json", []byte(content), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Created package.json")
}

// initPackageName is the name npm init gives a project in a directory:
// the directory's name without a node- prefix or a .js or -js suffix,
// with whitespace as hyphens, lowercased.
func initPackageName(dir string) string {
	n := strings.TrimPrefix(dir, "node-")
	for _, suffix := range []string{".js", "-js"} {
		n = strings.TrimSuffix(n, suffix)
	}
	return strings.ToLower(strings.Join(strings.Fields(n), "-"))
}

// parseInstallArgs reads the packages and save flags of ramune add and
// ramune install.
func parseInstallArgs(cmd string, args []string) registry.Options {
	opts := registry.Options{Dir: "."}
	for _, a := range args {
		switch a {
		case "-d", "-D", "--dev", "--save-dev":
			opts.SaveType = "dev"
		case "-O", "--optional", "--save-optional":
			opts.SaveType = "optional"
		case "-P", "--save-prod":
			opts.SaveType = "prod"
		case "-E", "--exact", "--save-exact":
			opts.SaveExact = true
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(os.Stderr, "error: unknown flag %s\n", a)
				fmt.Fprintf(os.Stderr, "usage: ramune %s [-D|--dev] [-O|--optional] [-E|--exact] <package> [package...]\n", cmd)
				os.Exit(1)
			}
			opts.Add = append(opts.Add, a)
		}
	}
	return opts
}

func addCmd(args []string) {
	opts := parseInstallArgs("add", args)
	if len(opts.Add) == 0 {
		fmt.Fprintln(os.Stderr, "usage: ramune add [-D|--dev] [-O|--optional] [-E|--exact] <package> [package...]")
		os.Exit(1)
	}
	runInstall(opts)
}

func removeCmd(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: ramune remove <package> [package...]")
		os.Exit(1)
	}
	for _, name := range args {
		fmt.Printf("- %s\n", name)
	}
	runInstall(registry.Options{Dir: ".", Remove: args})
}

// installCmd installs package.json's dependencies; with packages, it adds
// them as ramune add does.
func installCmd(args []string) {
	runInstall(parseInstallArgs("install", args))
}

// runInstall installs as npm install does and reports as npm reports.
func runInstall(opts registry.Options) {
	start := time.Now()
	// An interrupt cancels the install, which then removes what it
	// downloaded.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	res, err := registry.Install(ctx, opts)
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(os.Stderr, "warn: %s\n", w)
	}
	if len(res.InstallScripts) > 0 {
		fmt.Fprintf(os.Stderr, "note: Ramune does not run install scripts; these packages have them: %s\n", strings.Join(res.InstallScripts, ", "))
	}
	for _, s := range res.Saved {
		fmt.Printf("+ %s\n", s)
	}
	fmt.Println(installSummary(res, time.Since(start)))
}

// installSummary is npm's summary line: what node_modules gained, lost and
// got again, or up to date.
func installSummary(res *registry.Result, took time.Duration) string {
	var parts []string
	for _, c := range []struct {
		verb string
		n    int
	}{{"added", res.Added}, {"removed", res.Removed}, {"changed", res.Changed}} {
		if c.n == 1 {
			parts = append(parts, c.verb+" 1 package")
		} else if c.n > 1 {
			parts = append(parts, fmt.Sprintf("%s %d packages", c.verb, c.n))
		}
	}
	summary := "up to date"
	if len(parts) > 0 {
		summary = strings.Join(parts, ", ")
	}
	if took < time.Second {
		return fmt.Sprintf("%s in %dms", summary, took.Milliseconds())
	}
	return fmt.Sprintf("%s in %.0fs", summary, took.Seconds())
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
		// The code stays sloppy, as node --eval runs it.
		NoImplicitUseStrict: true,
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

		namedscript.ExecInternal(rt, namedscript.Internal, benchFramework)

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

// execPkgCmd implements `ramune x <command|package[@version]> [args...]`,
// which runs what npm exec (npx) runs: a local bin, an installed package
// that meets the spec, or the package installed into Ramune's cache.
func execPkgCmd(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: ramune x <command|package[@version]> [args...]")
		os.Exit(1)
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	bin, res, err := registry.ExecBin(ctx, cwd, pkgExecCacheDir(), args[0])
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	if res != nil {
		for _, w := range res.Warnings {
			fmt.Fprintf(os.Stderr, "warn: %s\n", w)
		}
		if len(res.InstallScripts) > 0 {
			fmt.Fprintf(os.Stderr, "note: Ramune does not run install scripts; these packages have them: %s\n", strings.Join(res.InstallScripts, ", "))
		}
	}
	os.Exit(runBinFile(bin, args[1:]))
}

// pkgExecCacheDir is where ramune x installs packages, beside the bundles
// of Dependencies.
func pkgExecCacheDir() string {
	if d := os.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, "ramune", "x")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "ramune", "x")
}

// runBinFile runs a package's bin and returns its exit code. A script for
// node (or one without #!) runs as ramune run runs a file: process.argv[1]
// is the path given, the main module its real path. Another file (a #!
// script for another interpreter, a binary) runs as a process.
func runBinFile(bin string, args []string) int {
	argv1, err := filepath.Abs(bin)
	if err != nil {
		argv1 = bin
	}
	filename := argv1
	if real, err := filepath.EvalSymlinks(argv1); err == nil {
		filename = real
	}
	code, err := os.ReadFile(filename)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if !isNodeScript(code) {
		cmd := exec.Command(argv1, args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				return exitErr.ExitCode()
			}
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}

	rt, err := createRuntimeWithOpts(nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	defer rt.Close()
	names, _ := json.Marshal([]string{filename, filepath.Dir(filename)})
	rt.Exec(fmt.Sprintf(`(function(n){globalThis.__filename=n[0];globalThis.__dirname=n[1];})(%s);`, names))
	argv, _ := json.Marshal(append([]string{"ramune", argv1}, args...))
	rt.Exec(fmt.Sprintf(`if(typeof process!=='undefined')process.argv=%s;`, argv))

	kind := runmain.File
	if isTypeScript(filename) && modformat.IsTypeScriptModule(filename, code) || !isTypeScript(filename) && modformat.IsESM(filename, code) {
		kind = runmain.Module
	}
	exitCode, err := runmain.Run(rt, filename, string(code), kind, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	return exitCode
}

// isNodeScript reports whether a bin is JavaScript for node: its #! line
// names node (or bun), or it has none and is text.
func isNodeScript(code []byte) bool {
	if line, ok := bytes.CutPrefix(code, []byte("#!")); ok {
		line, _, _ = bytes.Cut(line, []byte("\n"))
		return bytes.Contains(line, []byte("node")) || bytes.Contains(line, []byte("bun"))
	}
	return !bytes.ContainsRune(code[:min(len(code), 8000)], 0)
}
