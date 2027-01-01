# mcp-shellcmds

`mcp-shellcmds` is a Go MCP (Model Context Protocol) server speaking Streamable HTTP at `/mcp`. It scans a single flat **Commands Directory** at startup and exposes every non-hidden executable file as an MCP tool matching its exact filename.

The goal is to let AI agents or other external callers invoke a small, curated set of approved operations (such as reading config, writing config via stdin, or restarting a service) without granting general shell access or leaking server environment secrets.

## Build

Requires **Go 1.25.0+**.

```sh
make build
```

Or build directly with Go linker flags to embed `VERSION`:

```sh
go build -ldflags "-X main.version=$(cat VERSION)" -o dist/mcp-shellcmds ./cmd/mcp-shellcmds
```

Run the test suite:

```sh
go test -race ./...
```

## Usage

```sh
./dist/mcp-shellcmds --host 127.0.0.1 --port 8080 --commands-dir ./commands
```

### CLI Flags

| Flag | Default | Description |
| --- | --- | --- |
| `--host` | `127.0.0.1` | Host address to bind |
| `--port` | `8080` | Port to listen on |
| `--commands-dir` | `./commands` | Path to the **Commands Directory** |
| `--disable-localhost-protection` | `false` | Disable MCP localhost/DNS rebinding `Host` header protection (use only behind a trusted reverse proxy) |
| `--version` | `false` | Print `mcp-shellcmds <version>` and exit |

The server exposes MCP over Streamable HTTP at `http://<host>:<port>/mcp`. There is no built-in authentication or TLS; bind to loopback (`127.0.0.1`) or place it behind a reverse proxy for remote access.

## Command Discovery

At startup, the server resolves `--commands-dir` to an absolute path and performs a single flat (non-recursive) scan. It fails fast if the directory does not exist, is not a directory, or contains invalid specs.

- Exposed as a **Command**: any non-hidden regular file (or symlink resolving to one) with at least one execute bit set. Its MCP tool name is its exact filename (including any extension).
- Ignored: dotfiles (names starting with `.`), subdirectories, and non-executable files without a **Sidecar Spec**.
- Fails fast on startup if:
  - A `.yaml` or `.yml` **Sidecar Spec** has no matching executable **Command** (orphan or non-executable target).
  - A **Command** has both `.yaml` and `.yml` **Sidecar Specs**.
  - A **Command** has both an **Embedded Spec** and a **Sidecar Spec**.
  - Any **Command Spec** has unclosed `# ---` delimiters, invalid YAML, unknown fields, duplicate parameter names, invalid types/`pass_as`/`timeout`, reserved parameter names (`stdin` when `stdin: true`, or `args` when `extra_args: true`), or mismatched `enum`/`default` scalar types.

## Command Spec

Each **Command** may optionally supply metadata via a unified YAML **Command Spec**:

- **Embedded Spec**: a `# ---` ... `# ---` comment block immediately after an optional `#!` shebang (and optional blank lines). Leading `#` (and at most one following space) is stripped from each line before YAML parsing.
- **Sidecar Spec**: a `<filename>.yaml` or `<filename>.yml` file alongside the **Command**.
- **Spec-less fallback**: if neither is present, the **Command** is exposed with description `Execute command <name>`, optional `args` (`string[]`), and optional `stdin` (`string`).

### Example Embedded Spec (`commands/restart-service`)

```sh
#!/usr/bin/env bash
# ---
# description: Restart the target service
# params:
#   - name: service
#     type: string
#     required: true
#     description: Service name to restart
#     enum: [api, worker]
# ---
exec systemctl restart "$2"
```

### Example Sidecar Spec (`commands/write-config.yaml`)

Next to executable `commands/write-config`:

```yaml
description: Write configuration content received on stdin
stdin: true
params:
  - name: target
    type: string
    required: true
    pass_as: positional
    description: Config profile name
```

### Schema Fields

- `description` (`string`, optional): defaults to `Execute command <name>`.
- `stdin` (`bool`, optional): defaults to `false` when a spec is present.
- `timeout` (`string`, optional): Go duration parsed with `time.ParseDuration` (must be `> 0`; defaults to `30s`).
- `extra_args` (`bool`, optional): defaults to `false`; when `true`, allows trailing variadic `args` (`string[]`).
- `params` (list, optional):
  - `name` (`string`, required, unique per **Command**)
  - `type` (`string` | `integer` | `number` | `boolean`, required)
  - `description` (`string`, optional)
  - `required` (`bool`, optional, default `false`)
  - `enum` (list of matching scalar values, optional)
  - `default` (matching scalar value, optional)
  - `pass_as` (`flag` | `positional`, optional, default `flag`)

### Argument Passing Order

For specced **Commands**, arguments are passed in this order:
1. `flag` params: `--<name> <value>` for `string`/`integer`/`number`; `--<name>` when `boolean` is `true` (omitted when `false` or unset).
2. `positional` params in declared spec order.
3. Trailing `args` if `extra_args: true`.

For spec-less **Commands**, `args` elements are passed positionally in order.

## Security & Execution Guardrails

- **No shell wrapper**: every **Command** is executed directly via `os/exec.CommandContext` (never `sh -c`).
- **Working directory**: set to the resolved absolute **Commands Directory**.
- **Minimal environment allowlist**: only `PATH`, `HOME`, `USER`, `LANG`, `LC_ALL`, and `TMPDIR` are forwarded from the server process (when set).
- **Timeouts**: `30s` default (overridable per **Command Spec** via `timeout`). Timed-out processes are terminated (including their process group on Unix) and return `isError: true` with captured output and a timeout message.
- **Size limits**: `stdin` payloads larger than `1 MiB` (`1048576` bytes) are rejected before execution. Merged stdout+stderr output is capped at `1 MiB`; exceeding it retains the first `1 MiB` and appends `\n[output truncated at 1048576 bytes]`.
- **Non-zero exits**: returned as an MCP tool result with `isError: true`, merged output, and exit status.

## Examples

Runnable example **Commands** live under [`examples/commands/`](examples/commands/):

- `read-config`: spec-less **Command** accepting optional `args` (profile name) and `stdin`.
- `write-config` + `write-config.yaml`: **Sidecar Spec** with `stdin: true` and a required positional `target` parameter.
- `restart-service`: **Embedded Spec** using `# ---` delimiters, an `enum` parameter (`api`, `worker`), and an optional boolean flag (`--force`).

Start the server against the examples directory:

```sh
./dist/mcp-shellcmds --commands-dir ./examples/commands
```

## Design Docs

- [GLOSSARY.md](GLOSSARY.md)
- [ADR 0001: Direct execution and minimal environment](docs/adr/0001-direct-exec-and-minimal-env.md)
- [ADR 0002: Unified YAML Command Spec with spec-less fallback](docs/adr/0002-unified-yaml-spec-and-specless-fallback.md)

## CI & Releasing

GitHub Actions (`.github/workflows/ci.yml`) runs `gofmt`, `go vet`, `govulncheck`, `go test -race ./...`, builds static `linux/amd64` and `linux/arm64` binaries, and runs [`scripts/e2e-smoke.sh`](scripts/e2e-smoke.sh) natively on both architectures. Successful builds do not automatically trigger a release.

To promote a successful CI build into a GitHub Release on demand, follow [`docs/agents/release.md`](docs/agents/release.md).

## License

See [LICENSE](LICENSE).
