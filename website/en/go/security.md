# Run untrusted code safely

If your platform lets customers upload JavaScript, you need to run it without handing them your machine. Ramune gives you layers that stack: a deny-by-default permission policy, Go bridges that check it, execution-time limits, and Docker as an outer wall. This page says what each layer stops and, just as important, what it does not.

## The layers at a glance

| Layer | What it does | Where |
|-------|--------------|-------|
| 1. No ambient I/O | The engine has no file, network or process access of its own. Code reaches the host only through Go functions Ramune registers. | Ekuma (default backend) |
| 2. Permission-gated bridges | Each such function checks `Read`, `Write`, `Net`, `Env` and `Run` permissions on the Go side first. | Both backends |
| 3. Execution-time cap | `MaxExecutionTime` and `EvalWithContext` stop a runaway script. | Ekuma |
| 4. Docker sandbox | The script runs in a container with kernel-level isolation, a memory cap and an optional network cut. | Both backends, needs Docker |

## Set permissions

`Permissions` has five switches (`Read`, `Write`, `Net`, `Env`, `Run`), each `PermGranted` or `PermDenied`, plus allow lists that narrow a granted switch:

```go
rt, _ := ramune.New(
    ramune.NodeCompat(),
    ramune.WithPermissions(&ramune.Permissions{
        Read:      ramune.PermGranted,
        ReadPaths: []string{"/tmp", "/var/data"},
        Write:     ramune.PermDenied,
        Net:       ramune.PermDenied,
    }),
)
```

| Switch | Allow list | What it gates |
|--------|-----------|---------------|
| `Read` | `ReadPaths` | Reading files and directories |
| `Write` | `WritePaths` | Writing files |
| `Net` | `NetHosts` | `fetch`, sockets and DNS. A host entry covers its subdomains, on the port it names or on every port when it names none. |
| `Env` | `EnvVars` | Reading environment variables |
| `Run` | `RunCmds` | Running child processes |

An empty allow list on a granted switch means everything is allowed. Paths are compared as the file system resolves them.

!!! warning "The zero value allows everything"
    `PermGranted` is the zero value, so `&ramune.Permissions{}` grants every permission. Start from `ramune.SandboxPermissions()` (everything denied) and open only what you need. `ramune.AllPermissions()` is the explicit "everything".

A denied call throws inside JavaScript:

```text
Error: PermissionDenied: read access to '/etc/hosts'. Use --allow-read to grant
```

Your own Go functions can use the same checks. A `Permissions` value has `CheckRead`, `CheckWrite`, `CheckNet`, `CheckRun` and `CheckEnv`, and `DeniesFS()` reports whether file access is limited, so you can close filesystem access of your own that would bypass the checks.

## Build an in-process sandbox

On the default Ekuma backend, `SandboxPermissions()` plus `WithResourceLimits` gives you a layered sandbox in one process, with no Docker:

```go
rt, err := ramune.New(
    ramune.NodeCompat(),
    ramune.WithPermissions(ramune.SandboxPermissions()), // deny all I/O by default
    ramune.WithResourceLimits(ramune.ResourceLimits{
        MaxExecutionTime: 5 * time.Second, // stop runaway scripts
    }),
)
```

What each part gives you:

1. **No ambient I/O.** Ekuma is a JavaScript engine written in Go with no file, network or process APIs of its own. Scripts, and the WebAssembly modules they instantiate on wazero's interpreter (which generates no machine code), reach the host only through the Go functions Ramune registers.
2. **Permission-gated Go bridges.** Each of those functions (`fs.readFile`, `fetch`, `child_process.spawn` and so on) checks `CheckRead`, `CheckWrite`, `CheckNet`, `CheckRun` or `CheckEnv` on the Go side before doing anything. Both backends share this gate.
3. **Execution-time caps.** `MaxExecutionTime` stops the running script, WebAssembly included, at its next loop iteration or call once the runtime's time is up. The call returns an error wrapping `context.DeadlineExceeded`. For per-call deadlines, `EvalWithContext` stops the script when its context ends. A runtime whose script was stopped is over: close it and make a new one. Deep recursion throws a catchable `RangeError` instead of crashing the process.

`MaxExecutionTime` is counted from `New`, so the runtime is spent once it fires: every later call fails at once. Create a fresh runtime for each untrusted invocation. With `EvalWithContext`, a runtime can go on until a script passes its deadline.

### Example: run a tenant's script

This function builds a fresh runtime per tenant script. It allows network access to one host only, offers one Go function, and turns a timeout into a clear error:

```go
func RunTenant(code string) (string, error) {
    rt, err := ramune.New(
        ramune.NodeCompat(),
        // Deny everything, then allow only what a tenant needs.
        ramune.WithPermissions(&ramune.Permissions{
            Read:     ramune.PermDenied,
            Write:    ramune.PermDenied,
            Net:      ramune.PermGranted,
            NetHosts: []string{"api.example.com"},
            Env:      ramune.PermDenied,
            Run:      ramune.PermDenied,
        }),
        ramune.WithResourceLimits(ramune.ResourceLimits{
            MaxExecutionTime: 2 * time.Second, // counted from New
        }),
    )
    if err != nil {
        return "", err
    }
    defer rt.Close()

    // A Go function the tenant may call. It checks its own input.
    rt.RegisterFunc("lookupPlan", func(args []any) (any, error) {
        id, ok := args[0].(string)
        if !ok {
            return nil, errors.New("lookupPlan: id must be a string")
        }
        return map[string]any{"id": id, "tier": "free"}, nil
    })

    val, err := rt.EvalAsync(code)
    if err != nil {
        if errors.Is(err, context.DeadlineExceeded) {
            return "", errors.New("tenant script ran out of time")
        }
        return "", err
    }
    defer val.Close()
    return val.String(), nil
}
```

Running it:

```go
RunTenant(`JSON.stringify(lookupPlan("t-42"))`)             // {"id":"t-42","tier":"free"}
RunTenant(`require('fs').readFileSync('/etc/hosts', 'utf8')`) // PermissionDenied: read access to '/etc/hosts'
RunTenant(`(() => { while (true) {} })()`)                   // tenant script ran out of time
```

Treat every Go function you register as an entry point for hostile input. Ramune checks permissions for its own file, network and process functions. It cannot check what your functions do on a script's behalf, so validate their arguments and give them the least power they need.

### What this does not protect against

- **No memory cap.** `MaxMemoryBytes`, `MaxStackBytes` and `GCThresholdBytes` are ignored, so a script can allocate until the process runs out of memory. Run hostile code in its own process under OS limits (cgroups, the Docker sandbox) when that matters.
- **No memory boundary.** Ekuma runs in your process and shares its Go heap. There is no boundary between the engine and your program, unlike a WebAssembly sandbox.
- **Paths are checked, then opened.** The permissions check a path, and then the system call resolves it again, so a script that swaps a symbolic link between the two (from a worker thread or with asynchronous fs calls) can reach a file outside the allowed paths. Run hostile code in the Docker sandbox, whose container is the boundary.
- **Best-effort fairness in a pool.** In a `RuntimePool`, workers are not preempted, so one tenant that burns CPU can starve others.

### Compare with JavaScriptCore

JavaScriptCore (`-tags jsc`) honors permissions (layer 2) and suits trusted-by-default scenarios. It ignores `ResourceLimits`, and `EvalWithContext` cannot stop a script that is already running (it only checks the context before starting). It has a JIT with RWX pages, which is generally well audited but a larger attack surface. For untrusted code, use Ekuma.

## Add Docker as an outer wall

The Docker sandbox is an OS-level layer on top of everything above. Use it when you need kernel-level isolation (namespaces, cgroups, seccomp), a memory cap, or when you are about to run a binary you do not control.

`SandboxRuntime` re-runs your own Go binary inside a container, so your registered Go functions are available there:

```go
rt := ramune.NewSandboxRuntime(ramune.NodeCompat())

// Go functions are available inside the container.
rt.RegisterFunc("multiply", func(args []any) (any, error) {
    return args[0].(float64) * args[1].(float64), nil
})

// Must be called first: it handles the re-exec as the sandbox worker.
if ramune.HandleSandboxWorker(rt) {
    return
}

result, err := rt.SandboxRun("script.js", ramune.SandboxConfig{
    Image:     "ubuntu:24.04",
    MemoryMB:  512,
    NoNetwork: true,
    Timeout:   30 * time.Second,
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(result.Stdout)
```

`SandboxEval(code, cfg)` evaluates a code string instead of a file. `ramune.SandboxAvailable()` reports whether Docker is reachable. The result has `ExitCode`, `Stdout` and `Stderr`.

`SandboxConfig` fields:

| Field | Meaning |
|-------|---------|
| `Image` | Docker image (default `ubuntu:24.04`) |
| `Timeout` | Maximum execution time (default 60 s) |
| `MemoryMB` | Container memory limit in megabytes (0 is unlimited) |
| `CPUs` | CPU limit, for example `1.5` (0 is unlimited) |
| `NoNetwork` | Cut all network access |
| `Network` | Connect to a named Docker network, to reach other services |
| `ExtraHosts` | Host-to-IP entries (`"hostname:ip"`) |
| `Mounts` | Extra bind mounts (`"host:container[:ro]"`) |
| `Env` | Extra environment variables for the container |
| `SocketPath` | Override the Docker socket path |

For the command-line version, see [Sandbox untrusted code](../cli/sandbox.md).

### Drive Docker from JavaScript

Separately from the sandbox, `DockerModule()` gives scripts a dockerode-style client for the Docker Engine API:

```go
rt, _ := ramune.New(ramune.NodeCompat(), ramune.DockerModule())
```

```js
const Docker = require('dockerode');
const docker = new Docker();
await docker.ping();

const container = await docker.createContainer({ Image: 'alpine:latest', Cmd: ['echo', 'hello'] });
await container.start();
const { StatusCode } = await container.wait();
```

It supports `ping`, `pull`, `createContainer`, `start`, `stop`, `remove`, `wait`, `inspect`, `logs`, `createNetwork` and `removeNetwork`. The module loads on first `require('dockerode')`.

!!! warning "Do not give this to untrusted code"
    A script that can talk to Docker can start containers, so it can do nearly anything on the host. Use `DockerModule()` for your own scripts only.

## Next steps

- [Console, GC and limits](config.md): what `ResourceLimits` does on each backend.
- [Sandbox untrusted code](../cli/sandbox.md): the same permissions and Docker sandbox from the CLI.
- [Use every core](pool.md): the pool's fairness caveat.
- [Choose a backend](../backends.md)
