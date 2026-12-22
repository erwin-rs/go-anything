# Porting JavaScript / TypeScript to Go + Laravel for Go

Read before writing Go code for any JS/TS unit (Node, Express, Fastify, NestJS, Next.js, Bun, Deno):

## High-Frequency Semantic Traps
1. **`nil` slice marshaling as `null` instead of `[]`**: In `encoding/json` v1, a `nil` Go slice serializes as `null`, whereas JS always returns `[]`. Initialize slices (`make([]T, 0)`) or use Go 1.27 `encoding/json/v2`!
2. **HTML escaping in JSON (`<`, `>`, `&`)**: Go's `encoding/json.Marshal` escapes `<`, `>`, `&` into `\u003c` etc. Use `encoder.SetEscapeHTML(false)` or `web.JSON` carefully when matching JS `JSON.stringify`.
3. **`undefined` vs `null` vs omitted keys**: Distinguish missing JSON fields from explicit `null` using pointer/optional wrapper types when the API contract cares.
4. **Numbers & BigInt**: JS `number` is IEEE-754 float64 (safe int up to `2^53 - 1`). For 64-bit IDs in Inertia, enable `inertia.PreserveBigIntegers(r)`.
5. **Strings & UTF-16 vs UTF-8**: JS `.length` counts UTF-16 code units; Go `len(s)` counts UTF-8 bytes and `utf8.RuneCountInString(s)` counts code points. Test emoji/surrogates with `go-anything fuzz --traps`.
6. **Regex lookaround & backreferences**: Go's `regexp` uses RE2 (linear time, no `(?=...)`, `(?!...)`, `\1`). Rewrite lookarounds into explicit Go checks or use a vetted PCRE-compatible package only when required.
7. **Trailing slashes & Express middleware**: Laravel for Go's kernel trims trailing slashes (`/users/` -> `/users`) and runs CSRF/sessions on `routes/web.go`. Place stateless JSON APIs in `routes/api.go`.
8. **Date/Time**: JS `Date.toISOString()` always emits `.000Z` milliseconds; Go `time.RFC3339` omits fractional seconds unless using `"2006-01-02T15:04:05.000Z"`.
