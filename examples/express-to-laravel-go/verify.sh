#!/usr/bin/env bash
set -euo pipefail

if [ "$#" -gt 1 ]; then echo 'usage: verify.sh [go-anything binary]' >&2; exit 2; fi
example=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo=$(CDPATH= cd -- "$example/../.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/go-anything-laravel.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT

mkdir -p "$tmp/project" "$tmp/release"
cp -R "$example/checks" "$example/migration-app.json" "$example/legacy.mjs" "$example/laravel-app" "$tmp/project/"
# Point local replace directive inside temp copy back to repo's laravel/ module.
sed -i.bak "s|../../../laravel|$repo/laravel|g" "$tmp/project/laravel-app/go.mod" && rm -f "$tmp/project/laravel-app/go.mod.bak"

if [ "$#" -eq 1 ]; then
  cp "$1" "$tmp/project/go-anything"
else
  (cd "$repo" && CGO_ENABLED=0 go build -o "$tmp/project/go-anything" ./cmd/go-anything)
fi

cd "$tmp/project"

# 1. Initialize workspace, analyze, and run native Laravel for Go feature tests!
./go-anything init --profile laravel-api --target laravel-app --database none > "$tmp/init.json"
./go-anything analyze > "$tmp/analyze.json"
grep -q '"has_laravel_go": true' "$tmp/analyze.json"
(cd laravel-app && go test -race ./...)

# 2. Build the standalone Laravel for Go candidate binary and run full app verify.
(cd laravel-app && CGO_ENABLED=0 go build -o ../notes-laravel .)
./go-anything app verify > "$tmp/pass.json"
grep -q '"ready": true' "$tmp/pass.json"

# 3. Lock baseline contract & verify.
./go-anything contract --manifest checks/notes-api.json --write > "$tmp/contract.json"
grep -q '"locked": true' "$tmp/contract.json"

# 4. Run benchmark + PR report.
./go-anything bench --manifest checks/notes-api.json --iterations 2 > "$tmp/bench.json"
./go-anything report --out migration/REPORT.md > /dev/null
grep -q 'Performance Benchmarks' migration/REPORT.md

# 5. Standalone check: run the compiled Laravel for Go binary with ZERO Node.js on PATH.
cp go-anything notes-laravel "$tmp/release/"
printf '{"requests":[{"method":"GET","path":"/api/notes","response_headers":["Content-Type"]}]}' > "$tmp/req.json"
(
  cd "$tmp/release"
  APP_ENV=testing APP_KEY="base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=" \
    PATH=/nonexistent ./go-anything probe-http --ready /up -- ./notes-laravel < "$tmp/req.json" > "$tmp/standalone.json"
)
grep -q '"status":200' "$tmp/standalone.json"

# 6. Inject a deliberate regression into Laravel for Go and prove app verify catches it + diff explains it!
(cd laravel-app && CGO_ENABLED=0 go build -ldflags '-X app/handlers/notes.Persistence=drop' -o ../notes-laravel .)
status=0
./go-anything app verify > "$tmp/bad.json" || status=$?
test "$status" -eq 1
grep -q '"next": "crud-journey"' "$tmp/bad.json"
./go-anything diff --manifest checks/integration.json > "$tmp/diff.json"
grep -q '"http-probe"' "$tmp/diff.json"
grep -q '"http_status"' "$tmp/diff.json"

# 7. Restore clean build and run app lift (emits permanent laraveltest + cutover.sh).
(cd laravel-app && CGO_ENABLED=0 go build -o ../notes-laravel .)
./go-anything app verify > /dev/null
./go-anything app lift --emit-tests --write-cutover --target laravel-app > "$tmp/lift.json"
grep -q '"ready": true' "$tmp/lift.json"
test -f laravel-app/tests/feature/parity_generated_test.go
test -f migration/cutover.sh
(cd laravel-app && go test -race ./...)

printf '%s\n' 'PASS: Laravel for Go full lifecycle verified (analyze, Manifest v2 normalizers, probe-http v2 bindings, contract lock, bench, diff, lift + generated laraveltest, standalone binary)'
