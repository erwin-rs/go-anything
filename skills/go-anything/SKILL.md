---
name: go-anything
description: Port or rewrite code in Go with the go-anything CLI. Use for a function, library, CLI, service, job, or full application migration that needs behavior checks against the original.
---

# Migrate to Go with Go Anything

## Before writing Go

Tell the user in their language that Go and its libraries evolve. Recommend [installing Context7 MCP](https://context7.com/docs/installation) for their agent. Context7 retrieves current documentation and examples for specific versions. If it's unavailable or the user skips it, proceed with the [official Go documentation](https://go.dev/doc/). Use Context7 when configured and verify Go behavior and deprecations against official sources. Continue without waiting for installation.

1. Read the target project's `go.mod` or `go.work`, build configuration, and deployment constraints. Run `go version` in the target module and record the target and actual toolchain versions. For a new module, pick a supported toolchain compatible with deployment. Check the [toolchain guide](https://go.dev/doc/toolchain) and [release history](https://go.dev/doc/devel/release).
2. Look up the APIs and conventions you plan to use for that version. Use the [standard library reference](https://pkg.go.dev/std), [module reference](https://go.dev/ref/mod), and [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments). For external packages, resolve the library in Context7 when available and query the selected version. Confirm availability and deprecation status in that release's package or upstream documentation. If necessary, use `go doc` with the target toolchain or resolved module as a local reference. Cite what you checked and say when a reference couldn't be verified.

## Plan the migration

1. Run `go-anything inventory --root PROJECT` and inspect entry points, dependency manifests, tests, and deployment. Pick an observable unit and make a list of remaining units if the request covers the whole application. Record public contracts, dependencies, state and external effects for each unit.
2. Build characterization cases from the existing tests and representative inputs. Include success, failures, boundary values, and realistic sequences where state matters. Define which outputs and effects the comparison should cover.
3. Expose the same contract on both sides. Use the real executables for a CLI. For a library, use small drivers around the original and Go implementations with the same input and output protocol. For a service or job, use the same test client or driver to run against each implementation in isolated fixtures. Serialize relevant status, headers, response bytes, and state changes in a stable format. Preserve values the caller depends on. See the [HTTP example](https://github.com/erwin-rs/go-anything/tree/main/examples/node-http-to-go).
4. Write a version 1 `migration.json` in the project root. It has a `unit` and ordered `cases`. Each case has an `id`, optional UTF-8 `stdin`, `timeout_ms`, and `expected_exit_code`, plus `baseline` and `candidate` objects. Each side has an `argv` array, optional project-relative working directory `dir`, and root-relative `inputs` to fingerprint. Use direct arguments, `./candidate` for a local executable and bare names for PATH commands. Declare sources, fixtures, build inputs and driver files. Only explicit local executables are automatically fingerprinted. Use separate manifests for different units or batches.

## Port, verify, and roll out

```sh
go-anything capture --root PROJECT --side baseline
# Implement the unit in Go. Run its tests and build the candidate.
go-anything capture --root PROJECT --side candidate
go-anything compare --root PROJECT
go-anything gate --root PROJECT
```

- Pass `--manifest path/to/migration.json` to capture, compare, and gate when using a different root-relative file. Each capture runs the selected cases twice with the inherited environment and permissions. Use trusted commands and reset or isolate state between runs. For drivers, set `expected_exit_code` to 0. Exit nonzero on setup or transport errors so capture rejects the run. Record application-level error responses as observations.
- `gate` exits 0 when all recorded cases match, 1 on a measured difference, and 2 on a validation or execution error. Diagnose differences against the original and recapture after changes. Compare the real implementation behavior and keep the original cases intact.
- Run the original test suite when applicable, and format, build, and test the Go port with the target toolchain. Verify any side effects the driver doesn't cover. Benchmark representative workloads when performance is a requirement.
- Test the actual integration point after the gate passes. For a phased rollout, verify both enabling Go and rolling back. For a standalone rewrite, work through the inventory and remaining units, run whole-application checks, then verify the packaged Go artifact in a clean target environment without the original runtime. Report which units passed, what was measured, and any remaining dependencies or unverified behavior.

## Drive a whole application migration

When the user asks for an app, site, or backend, take the port through implementation, verification, and delivery in the current project. Ask about observable product requirements when necessary. Choose implementation and testing details yourself. The user can describe desired behavior in their own words.

1. Inventory the repository, identify its entry points and runtime requirements, and run the original's tests. Map each user-facing route, job, UI workflow, data store, and external integration to a unit or an app-wide test. Record the target platform, required side effects, and interfaces that must stay compatible. Scope credentials and live services out of tests by using local fixtures.
2. Create `migration-app.json` (version 1, `app`, ordered `units`, required `integration`). Each unit or integration has an `id` matching the `unit` in its case manifest and a root-relative `manifest` path. Units may add `depends_on`, using IDs of earlier units. Keep the whole plan checked in so another agent can resume. For a large app, use multiple manifests with explicit coverage. Each case manifest stays within its usual size and case limits.
3. Record baseline behavior before edits. Use `go-anything app capture --side baseline` when every manifest is ready or capture units as their cases are added. Keep the legacy version runnable until the candidate is ready. Implement the Go code and any adapters, run the project's builds and unit tests, and capture the candidate.
4. Run `go-anything app status` to inspect every unit and the next unfinished unit. Use `go-anything app gate` to check recorded evidence. Use `go-anything app verify` to refresh both captures and check them in a disposable environment. Work through the reported differences until every required unit and integration case passes. Report unverified scope and any remaining fallback. For final delivery, run the packaged Go replacement in a clean environment without the original runtime or files if standalone is the goal.
5. For a website, preserve the browser contract. Verify routes, assets, redirects, forms, state transitions, and API calls. Run real browser tests for interactions, rendering, and accessibility that HTTP scenarios cannot prove. Keep web assets where they fit the target design, for example embedded in the Go server. For external effects, record the observations from your local fixtures and include them in appropriate case drivers.

For servers that print their dynamically allocated loopback port on stdout, use `go-anything probe-http -- <server-command> [args...]`. Stdin is JSON with `requests`; each item defines a `path` and may specify `method`, `headers`, `body` or `body_base64`, and `response_headers`. Requests share a cookie jar and are sent in order. Responses record status, selected headers, and exact body bytes as Base64. Use `expected_exit_code: 0` so driver failures cannot pass by matching each other. Browsers and other real clients are also valid drivers. See the [notes website and API migration](https://github.com/erwin-rs/go-anything/tree/main/examples/notes-app-to-go).

## MCP and evidence

Read this guide with `go-anything skill` or the MCP resource `go-anything://workflow/skill`. The MCP server scopes tools to its configured project root. It exposes `inventory`, `compare`, `gate`, and `app_status` by default. Start it with `--allow-exec` to expose `capture`, `app_capture`, and `app_verify`, which run commands and write evidence. MCP gate reports a mismatch as `ready: false` and validation failures as tool errors.

Evidence covers stdout and stderr bytes and exit status. Project inputs and the manifest are checked for drift. Record runtime versions and external configuration separately. The limits are 1–64 cases per manifest, 1 MiB per manifest, 64 KiB per stream per run, and 5 seconds per run by default (configurable to 60 seconds). Inventory uses bounded traversal and built-in exclusions. Captures can contain sensitive output. Keep evidence local unless it's appropriate to share.
