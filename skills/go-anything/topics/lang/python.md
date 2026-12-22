# Porting Python to Go + Laravel for Go

Read before porting FastAPI, Django, Flask, Celery, Click/Typer, or Python scripts:

## High-Frequency Semantic Traps
1. **Negative division & modulo**: Python `-7 // 3 == -3` and `-7 % 3 == 2` (floor division); Go `-7 / 3 == -2` and `-7 % 3 == -1` (truncation toward zero). Write an explicit floor-mod helper when porting numeric logic.
2. **Arbitrary-precision `int`**: Python integers never overflow; Go `int64` wraps. Use `math/big` for crypto/finance/large counters.
3. **Truthiness & `None`**: Empty lists/dicts/strings/`0` are falsy in Python; Go has strict booleans and zero values. Never confuse missing/None with `0` or `""` — use pointers (`*int`, `*string`).
4. **JSON formatting**: Python `json.dumps` adds spaces after `,` and `:` by default (`{"a": 1, "b": 2}`); Go `json.Marshal` emits compact JSON (`{"a":1,"b":2}`). Use Manifest v2 `json_semantic: true` unless exact spacing is a contract requirement.
5. **FastAPI / Pydantic -> Laravel Go Validation**: Port Pydantic schemas to structs implementing `Rules() validation.Rules` with `r.Validate[T]()` and `r.Query[T]()`; match HTTP `422` error shapes if clients depend on FastAPI's `detail` schema.
6. **Celery / Beat -> `jobs/` + `workflows/` + `commands/schedule.go`**: Register every job in `jobs.All` and durable workflow in `workflows.All`.
7. **Regex & Unicode `\w`/`\d`**: Python 3 regex matches Unicode digits/letters by default; Go RE2 `\w`/`\d` is ASCII-only unless using Unicode classes (`\p{L}`, `\p{Nd}`).
