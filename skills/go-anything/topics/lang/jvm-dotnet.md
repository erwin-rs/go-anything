# Porting Java (Spring Boot) & C# (.NET) to Go + Laravel for Go

## 1:1 Mapping
- Spring Controllers / ASP.NET Controllers -> `handlers/<resource>/` + `routes/api.go`
- Spring Beans / DI Container -> `services/services.go` (`services.New` + `services.From(ctx)`)
- Spring Data JPA / Entity Framework -> `models/` + `database/migrations/` + `go.laravel.com/db`
- Bean Validation / FluentValidation -> `go.laravel.com/validation` (`r.Validate[T]()`, `validation.For`)
- `@Scheduled` / Hangfire / Quartz -> `commands/schedule.go` + `jobs/` + `workflows/`
- Spring Actuator `/actuator/health` -> Laravel Go `/up` health route (configurable in `bootstrap/app.go`)
- OpenTelemetry / Micrometer -> `go.laravel.com/tracing` + `slog`

## High-Frequency Semantic Traps
1. **Checked/unchecked exceptions -> explicit Go errors**: Return `web.Fail(err)` or domain errors implementing `StatusCode() int`; never use `panic` for expected control flow.
2. **BigDecimal / `decimal`**: Use integer minor units (cents) or a decimal type — never `float64` — for monetary values.
3. **Nullability & `Optional<T>`**: Use pointer fields (`*T`) and explicit nil checks.
4. **JSON camelCase vs snake_case**: Preserve the legacy JSON field casing via explicit struct tags (`json:"firstName"` vs `json:"first_name"`).
5. **Serialization of `Instant`/`DateTimeOffset`**: Verify UTC `Z` vs numeric offset formatting against `probe-http` baseline captures.
