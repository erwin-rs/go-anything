# Node.js HTTP API & Web App -> Laravel for Go (`go.laravel.com`)

End-to-end reproducible migration from a Node.js web/API server (`legacy.mjs`) to a real **Laravel for Go (`go.laravel.com v0.4.0`, Go 1.27+)** application (`laravel-app/`) with:

- **Zero proprietary server hacks**: both Node.js and Laravel for Go (`./notes-laravel`) listen on `PORT` / `SERVER_PORT` and expose `/up` readiness checks (`probe-http` v2).
- **Dynamic fields verified cleanly**: Manifest v2 normalizes dynamic UUIDs and RFC3339 timestamps (`masks: ["uuid", "rfc3339"]`, `json_semantic: true`) transparently.
- **Stateful CRUD response bindings**: `POST /api/notes` extracts `{{note_id}}` via `json:$.id`, then `GET /api/notes/{{note_id}}` and `DELETE /api/notes/{{note_id}}` verify full lifecycle parity.
- **Strangler Fig ready**: `bootstrap/app.go` wires `github.com/erwin-rs/go-anything/laravel` when `GO_ANYTHING_LEGACY_URL` is configured.
- **Real `laraveltest` feature tests**: `laravel-app/tests/feature/notes_test.go` passes under `go test -race ./...`.
- **Full lifecycle proof**: `./examples/express-to-laravel-go/verify.sh` runs `analyze`, `obligations --sync`, `app verify`, `contract --write`, `bench`, `report`, regression detection with JSONPath `diff`, `app lift --emit-tests --write-cutover`, and standalone execution with `PATH=/nonexistent`.
