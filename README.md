# Go Anything

![Go Anything. Migrate code to Go with a coding agent and verify the result.](docs/assets/cover.webp)

Go Anything, formerly Anything Go, is an open-source CLI, MCP server, and coding agent skill for migrating code to Go. Give a coding agent a project to rewrite in Go, from one function to a complete website or service. The agent inventories, implements, and tests the port. Go Anything collects the evidence, tracks unfinished units, and checks the replacement against the original on the same cases.

[Project site](https://erwin-rs.github.io/go-anything/) · [Migration workflow](https://erwin-rs.github.io/go-anything/workflow/) · [Reproducible tests](https://erwin-rs.github.io/go-anything/verification/) · [Español](https://erwin-rs.github.io/go-anything/es/)

## Use with an agent

Install a Go toolchain that meets the minimum in [go.mod](go.mod), then install the CLI. Put your Go binary directory (`GOBIN` or, when unset, `GOPATH/bin`) on `PATH`. [Go installation guide](https://go.dev/doc/install)

```sh
go install github.com/erwin-rs/go-anything/cmd/go-anything@v0.3.0
go-anything --version
```

Open your codebase with a coding agent that can read and edit files and run commands. Give it a request like this, or share the [migration skill](skills/go-anything/SKILL.md) directly.

> Read `go-anything skill`. Migrate this project to a standalone Go application. Inventory what it does, record the original behavior, and build and test the port. Work through the migration plan until its units and the integration gate pass. Report verified behavior and any remaining dependencies.

**Before porting, check the documentation for your target version.** Go and its libraries evolve. We recommend [installing Context7 MCP](https://context7.com/docs/installation) in your agent to retrieve current, version-specific documentation and examples. Context7 is optional. If it's unavailable, continue with the [official Go documentation](https://go.dev/doc/). For idioms and review guidance, see the Go project's [Code Review Comments](https://go.dev/wiki/CodeReviewComments).

## Migrate a whole application

The agent creates a version 1 `migration-app.json` with an application ID, an ordered list of units, and a required integration manifest. Give each unit its own existing-format case manifest. An optional `depends_on` list points to earlier units and lets a new session follow the same order.

```json
{
  "version": 1,
  "app": "notes",
  "units": [
    {"id": "notes-api", "manifest": "checks/notes-api.json"},
    {"id": "web-ui", "manifest": "checks/web-ui.json", "depends_on": ["notes-api"]}
  ],
  "integration": {"id": "browser-journey", "manifest": "checks/browser-journey.json"}
}
```

Use `go-anything app status` to find the first unfinished unit. Once the contracts are in place, run `go-anything app capture --side baseline` before making changes. Capture candidates one at a time with `go-anything capture --manifest <path> --side candidate` or in a batch with `go-anything app capture --side candidate`. Use `go-anything app gate` to check saved evidence, or `go-anything app verify` to capture both sides and gate in one command after both builds are available. Pass `--root` or `--plan` for another project or plan.

The app gate reports all units plus integration. Exit code 2 means at least one check is missing or invalid, even when another measured comparison differs. The report identifies which cases and units need work. Build and run the standalone candidate in its target environment before handing it over.

### Verify a site or backend over HTTP

`probe-http` starts a trusted local server that binds to loopback and prints its port on the first stdout line. Given a sequence, it makes requests in order with a shared cookie jar and records status, selected headers, and response bytes. The same request sequence works with the original runtime and a Go binary.

```sh
printf '%s' '{"requests":[{"path":"/","response_headers":["Content-Type"]}]}' |
  go-anything probe-http -- ./server
```

In each request, set `path` and optionally `method` (GET by default), `headers`, `body` or `body_base64`, and `response_headers`. The probe does not follow redirects. It supports up to 24 requests and 32 KiB of response bodies in a sequence. Use it in case manifests and declare the server source, fixtures, and nested local executables as inputs. See the [complete notes website migration](examples/notes-app-to-go).

## Verify a migration

1. Run `inventory` and pick an observable unit. For a CLI, use its commands directly. For functions, libraries, services, and jobs, build small test drivers that exercise the same contract and emit stable results. For HTTP, that could include status, selected headers, and response bytes.
2. Write a version 1 `migration.json` in the project root with a `unit` and ordered `cases`. Each case has an `id`, optional UTF-8 `stdin`, `timeout_ms`, and `expected_exit_code`, and a `baseline` and `candidate`. Each side has a direct `argv` array, an optional working directory `dir` relative to the root, and root-relative `inputs` to fingerprint. Use paths such as `./candidate` for local executables. Bare names are resolved on `PATH`. [CLI manifest](examples/python-to-go/migration.json) · [HTTP manifest](examples/node-http-to-go/migration.json)
3. Capture the original, write and build the Go replacement, then capture the candidate and run the checks. Set `expected_exit_code` to 0 for test drivers that use nonzero exit codes to signal test setup or transport errors. Drivers can report application-level failures in their output.
4. Test deployment and any side effects you depend on. For a phased rollout, verify that switching to Go and switching back both work. For a standalone migration, test the packaged Go app in the target environment without the original runtime.

```sh
go-anything inventory --root .
go-anything capture --root . --side baseline
# Write, test, and build the Go replacement.
go-anything capture --root . --side candidate
go-anything compare --root .
go-anything gate --root .
```

Pass `--manifest path/to/migration.json` to `capture`, `compare`, or `gate` to select another manifest under the project root. Evidence is stored in `.anything-go/<unit>/` so existing captures can still be used after upgrading from Anything Go v0.1.0. Each capture executes the selected commands twice with the caller's permissions and environment. Use trusted manifests.

| Gate exit code | Meaning |
| --- | --- |
| `0` | Every recorded case matches in stdout, stderr, and exit status. |
| `1` | At least one recorded case differs. |
| `2` | Validation failed, for example because evidence is missing or stale. |

A passing gate covers the cases and observations you recorded. Include contract-relevant side effects in the drivers or verify them in separate tests.

## Run the checked examples

Clone [the repository](https://github.com/erwin-rs/go-anything) and run these scripts from its root. Both examples use temporary directories and fail if the gate accepts an intentionally divergent build.

| Example | Run | Checks |
| --- | --- | --- |
| [Python CLI to Go](examples/python-to-go) | `./examples/python-to-go/demo.sh` | Stdout, stderr, stable nonzero exit, opt-in, rollback, and standalone Go binary. Requires Go, Python 3, and POSIX shell tools. |
| [Node.js notes website and API to Go](examples/notes-app-to-go) | `./examples/notes-app-to-go/verify.sh` | Independent units, stateful integration, and a standalone Go deployment. Requires Go, Node.js, and POSIX shell tools. |
| [Node.js HTTP service to Go](examples/node-http-to-go) | `./examples/node-http-to-go/verify.sh` | Requests over loopback, status, headers, binary response bytes, and probe failure handling. Requires Go, Node.js with built-in `fetch`, and POSIX shell tools. |

## Connect an MCP client

For a local stdio client, use `go-anything` as the command and `["mcp", "--root", "/absolute/path/to/project"]` as its arguments. For Codex CLI:

```sh
codex mcp add go-anything -- go-anything mcp --root /absolute/path/to/project
```

The server serves the guide at `go-anything://workflow/skill` and offers read-only `inventory`, `compare`, `gate`, and `app_status` tools. Add `--allow-exec` to enable `capture`, `app_capture`, and `app_verify`. App tools return a report with `ready`, unit evidence, and integration status. MCP gate returns `ready: false` for a measured difference and a tool error for failed validation.

## Inicio rápido en español

Instalá la CLI con el comando de arriba y abrí tu proyecto con tu agente de código. Podés pedirle:

> Leé la guía con `go-anything skill`. Usá Go Anything para migrar **[parte del proyecto]** a Go. Capturá el comportamiento original, implementá el reemplazo, corré las pruebas y verificá la comparación con `go-anything gate`.

Go y sus bibliotecas cambian. Te recomendamos [instalar Context7 MCP](https://context7.com/docs/installation) para que tu agente consulte documentación y ejemplos de la versión que usás. Si no podés o preferís omitirlo, seguí con la [documentación oficial de Go](https://go.dev/doc/).

## License and acknowledgments

Go Anything is available under the [MIT License](LICENSE). The incremental migration workflow was inspired by [Rust Anything](https://github.com/erkamyaman/rust-anything). The tool-and-evidence handoff for agents was inspired by [REA](https://github.com/morluto/rea). The MCP server uses the [official Go SDK](https://github.com/modelcontextprotocol/go-sdk).

The workshop graphics adapt the Go Gopher designed by Renee French. [Artwork credits and prompts](docs/assets/ARTWORK.md).
