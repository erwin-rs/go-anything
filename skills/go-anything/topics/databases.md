# Databases & Data Parity in Laravel for Go

1. **Choose the matching driver**:
   - PostgreSQL (`go.laravel.com/db/postgres`): default in `laravel new --go`.
   - SQLite (`go.laravel.com/db/sqlite`): swap driver in `bootstrap/app.go`, run `go mod tidy`, set `DATABASE_URL=sqlite:storage/database.sqlite` (and `sqlite::memory:` in unit tests).
   - MySQL / MariaDB (`go.laravel.com/db/mysql`): supported with identical forward-only migrations.
2. **Schema translation**:
   - Prisma (`schema.prisma`), Drizzle, SQLAlchemy/Alembic, ActiveRecord (`db/schema.rb`), and Laravel PHP migrations map to `database/migrations/` + `models/`.
   - Preserve unique constraints, foreign keys, `ON DELETE` behavior, column nullability (`*string` / `sql.Null*`), and decimal precision (never use `float64` for money!).
3. **Deterministic parity with `probe-db`**:
   - Use `go-anything probe-db` inside a Manifest v2 case (with `reset_argv` and `normalize.masks: ["uuid", "rfc3339"]`) to verify both legacy and Laravel Go produce identical tables and rows after executing mutations.
4. **Transactions & Tests**:
   - Use `db.Transaction(ctx, ...)` and `db.AfterCommit` for job dispatch / webhooks.
   - Use `laraveltest.RefreshDatabase` in `tests/tests.go` (each test runs in an isolated rolled-back transaction; never assert hardcoded auto-increment ID `1`).
