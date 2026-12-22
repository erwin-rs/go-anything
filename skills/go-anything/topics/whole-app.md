# Whole-App Migration Playbook (Agent-First)

## 1. Grill-Me Interview -> `migration/DECISIONS.md`
Before writing a single Go handler, run `go-anything analyze --root .` and settle every open decision with the user in numbered rounds (each with a recommended default):
- **Q1 Profile**: `laravel-fullstack` (default), `laravel-api`, `laravel-worker`, `laravel-cli`, `laravel-package`, or escape hatch `go-library` / `go-minimal`.
- **Q2 Database**: PostgreSQL (Laravel Go default), SQLite, MySQL/MariaDB, or none.
- **Q3 Frontend**: Inertia v3 + React + Tailwind v4 + Vite Plus (SSR optional), `resources/views/` (`html/template`), or API-only.
- **Q4 Equivalence bar**: Byte-exact vs Manifest v2 normalizers (`uuid`, `rfc3339`, `csrf`, `laravel_cookie`, `json_semantic`, `float_tolerance`).
- **Q5 Cutover**: Incremental Strangler Fig (`github.com/erwin-rs/go-anything/laravel`) vs standalone big-bang switch.

Record every decision as a numbered ADR in `migration/DECISIONS.md` and never renumber ADRs (supersede instead).

## 2. Multi-Session & Multi-Agent Memory
Keep four lightweight files under `migration/`:
- `DECISIONS.md`: Source of truth for settled architecture & human waivers/attestations.
- `MAP.md`: Wave plan + active unit claims (`claimed by <agent> <UTC timestamp>`). Claims older than 2 hours without renewal lapse. Never edit paths claimed by another active agent.
- `GLOSSARY.md`: Legacy domain/route/table -> Laravel for Go package/model/route naming table.
- `RULES.md`: Managed with `go-anything rules --add "<rule>"`. Read before every unit; never repeat a corrected mistake.
- `HANDOFF.md`: Written at each wave checkpoint with links (not copies!) to `MAP.md`, active ADRs, and last `app status` / `obligations` output.

## 3. Anti-Gaming & Independent Review Rules
- **Never edit a recorded baseline or weaken normalizers to turn a red gate green.** Lock contracts with `go-anything contract --write`.
- **Never waive or attest an obligation autonomously.** Present each open blocker from `go-anything obligations --check` to the user item by item; only run `--waive` / `--attest` on explicit user instruction.
- **Review before done**: Have a fresh agent (without your editing history) diff each ported unit against the legacy source looking for silent zero-value defaults, swallowed errors, missing edge cases, and unexercised failure paths. Turn every finding into a recorded test case or fix.
