# Sandbox untrusted code

Run a script you did not write with only the access you grant. `--sandbox` denies files, network, environment variables and subprocesses inside the Ramune process, and `--docker` runs a script in a throwaway container. A Go program that embeds Ramune gets the same controls, plus time limits: see [Run untrusted code safely](../go/security.md).

## Deny everything with --sandbox

```ts title="app.ts"
import { readFileSync } from "node:fs";

for (const file of ["data/greeting.txt", "other.txt"]) {
  try {
    console.log(file, "->", readFileSync(file, "utf8").trim());
  } catch (e) {
    console.log(file, "->", (e as Error).message);
  }
}
```

```console
$ ramune run app.ts
data/greeting.txt -> hello from data
other.txt -> secret
$ ramune run --sandbox app.ts
data/greeting.txt -> PermissionDenied: read access to 'data/greeting.txt'. Use --allow-read to grant
other.txt -> PermissionDenied: read access to 'other.txt'. Use --allow-read to grant
```

Without `--sandbox`, a script can do everything your user account can, as in Node.js and Bun. With it, the script can still compute, print, and use `env.KV` and `env.DB` under `ramune serve`, but every file, network, environment and process access fails until you allow it.

## Allow what the script needs

```console
$ ramune run --sandbox --allow-read=./data app.ts
data/greeting.txt -> hello from data
other.txt -> PermissionDenied: read access to 'other.txt'
```

| Flag | Allows |
|---|---|
| `--allow-read=<paths>` | Reading these files, and everything inside these directories. |
| `--allow-write=<paths>` | Writing these files, and everything inside these directories. |
| `--allow-net=<hosts>` | Connecting to these hosts and looking up their addresses. |
| `--allow-env=<names>` | Reading these environment variables. |
| `--allow-run=<programs>` | Starting these programs. |

Separate several values with commas: `--allow-net=api.example.com,cdn.example.com`. Give `true` to allow everything of a kind: `--allow-read=true`.

!!! note "`--allow-*` needs `--sandbox` in `ramune run`"
    Without `--sandbox`, everything is allowed and `ramune run` ignores the `--allow-*` flags.

### Paths

- A path allows itself and everything under it. Relative paths start from the current directory.
- Ramune compares paths after resolving symbolic links, so a link inside an allowed directory does not open a file outside it. It follows a link to a file that does not exist yet to the file that writing through the link would create, and checks the relative target of a new link from the link's directory, where the file system resolves it.
- The sandbox also checks the files your program imports or requires. A program of several files needs read access to them: `ramune run --sandbox --allow-read=. app.ts`.

!!! warning "Use 0.24.2 or later"
    Ramune 0.24.1 and earlier did not follow a link to a file that does not exist yet, and checked the target of a new relative link against the current directory instead of the link's own directory. Through such links, a sandboxed program could write outside the directories it was allowed to write to. 0.24.2 fixes both.

### Hosts

```ts title="net.ts"
for (const url of ["http://127.0.0.1:3999/", "https://example.com/"]) {
  try {
    const res = await fetch(url);
    console.log(url, "->", res.status, (await res.text()).trim());
  } catch (e) {
    console.log(url, "->", (e as Error).message, "|", String((e as Error).cause));
  }
}
```

```console
$ ramune run --sandbox --allow-net=127.0.0.1:3999 net.ts
http://127.0.0.1:3999/ -> 200 local ok
https://example.com/ -> fetch failed | Error: PermissionDenied: network access to 'example.com:443'
```

(A local test server on port 3999 answers `local ok`.)

- `example.com` also allows its subdomains, such as `api.example.com`.
- `host:port` allows that port only; a host without a port allows every port.
- A blocked `fetch()` rejects before it connects, with `TypeError: fetch failed` and the reason in its `cause`.

### Environment variables

```ts title="env.ts"
console.log("REGION:", process.env.REGION);
console.log("TOKEN:", process.env.TOKEN);
```

```console
$ REGION=eu TOKEN=t0k ramune run --sandbox --allow-env=REGION env.ts
REGION: eu
TOKEN: undefined
```

A variable you do not allow reads as `undefined`, as if it were not set.

### Programs

```ts title="run.ts"
import { spawnSync, execSync } from "node:child_process";

try {
  console.log("spawn:", spawnSync("echo", ["hi"]).stdout.toString().trim());
} catch (e) {
  console.log("spawn:", (e as Error).message);
}
try {
  console.log("exec:", execSync("echo hi").toString().trim());
} catch (e) {
  console.log("exec:", (e as Error).message);
}
```

```console
$ ramune run --sandbox --allow-run=echo run.ts
spawn: hi
exec: PermissionDenied: run '/bin/sh'
```

A program is allowed by the name the script starts it with. `exec()`, `execSync()` and the `shell` option start `/bin/sh`, so they need `--allow-run=/bin/sh`, and that allows every shell command.

## Sandbox a server

`ramune serve` takes the same flags:

```bash
ramune serve --sandbox --allow-net=api.example.com worker.ts
```

Or put the policy in a `[permissions]` table of `ramune.toml`:

```toml title="ramune.toml"
[permissions]
net_hosts = ["api.example.com"]
read = "denied"
write = "denied"
env = "denied"
run = "denied"
```

- `net`, `read`, `write`, `env` and `run` are each `"granted"` (the default for a key you leave out) or `"denied"`.
- `net_hosts`, `read_paths`, `write_paths`, `env_vars` and `run_cmds` allow only what they list, as the `--allow-*` flags do.
- An `--allow-*` flag replaces what the table says about its kind of access.
- `--sandbox` ignores the table: everything starts denied, and only the `--allow-*` flags allow.
- With neither `--sandbox` nor a `[permissions]` table, everything is allowed and the `--allow-*` flags are ignored.

`env.KV`, `env.DB` and `env.SECRETS` keep working under the sandbox: Ramune provides them from Go, outside the script's permissions. The rest of `ramune.toml` is in [Serve Workers-style handlers](serve.md#configure-with-ramunetoml).

## Know what the sandbox covers

- **Every way out goes through Go.** Ekuma, the default engine, has no file, network or process APIs of its own. Scripts reach the system only through the Go functions Ramune registers, and those check the permissions before they act. WebAssembly modules run on wazero's interpreter and get only what the script passes them.
- **Paths are checked, then opened.** Ramune checks that a path is inside the allowed directories, and then the system call resolves the path again. A script that swaps a symbolic link between the two, from a worker thread or with asynchronous fs calls, can reach a file outside them. Run code that may be hostile with `--docker`.
- **No limits on time or memory from the CLI.** A script can loop forever or allocate until the process runs out of memory. From Go, `WithResourceLimits` stops a script after a time limit on Ekuma: see [Run untrusted code safely](../go/security.md).
- **One process.** The script shares the process with Ramune. For a second boundary, run it in a container with `--docker`.
- **JavaScriptCore** (`-tags jsc`) checks the same permissions, but its JIT makes a larger attack surface, and it ignores time limits even from Go. Prefer Ekuma for code you don't trust.

## Run a script in a container with --docker

```bash
ramune run --docker app.ts                          # in ubuntu:24.04
ramune run --docker --docker-image node:22 app.ts   # in another image
ramune run --docker --docker-memory 512 app.ts      # with a 512 MB memory limit
ramune run --docker --docker-no-network app.ts      # with no network
ramune run --docker --docker-network mynet app.ts   # on a Docker network
```

Ramune starts a container from the image (pulling it if needed), mounts itself as `/usr/local/bin/ramune` and your script, read-only, under `/work`, and runs the script there. It prints the script's output when the container exits, exits with the script's exit status, and removes the container. A script that runs longer than 10 minutes is stopped.

- It needs a running Docker daemon, which Ramune reaches through `DOCKER_HOST` (`unix://` or `tcp://`) or else `/var/run/docker.sock`.
- It needs a script file; standard input (`-`) does not work. Only that file is mounted: no other local files and no `node_modules`. Use it for single-file scripts.
- `--sandbox`, `--allow-*`, `-p` and script arguments do not apply inside the container.
- The container needs a Linux build of Ramune. On Linux, Ramune mounts its own binary. On macOS, it builds a Linux binary from the Ramune source with Go the first time and caches it, so it needs Go and a checkout of the Ramune repository (run it from inside the checkout).

From Go, `SandboxRuntime` runs scripts the same way and makes Go functions you register available inside the container: see [Run untrusted code safely](../go/security.md).

## Next steps

- [Run untrusted code safely](../go/security.md): permissions, time limits and per-tenant `env` from Go.
- [Serve Workers-style handlers](serve.md): the server these flags protect.
- [Run scripts](run.md): everything else `ramune run` does.
