# Go Explicit Architecture & Engineering Standards (`iwen-example`)

Applied by `arc-plan`, `arc-code`, and `arc-audit` on Go repos. Tree, comment templates, `pkg/ctxkey` & `.golangci.yml`: [go-examples.md](./go-examples.md).

## 0. Scope & Legacy Boundary

- **Greenfield / `iwen-example` / 3-Part-Comment Repos**: Enforce §§1–5 (`gate.sh check` blocks dynamic `any`/`interface{}`, raw `ctx.Value`, `.go > 1200` lines, missing `go-comments`).
- **External OSS Go Repos**: Keep repo layout, public error/DTO shapes, and English GoDoc (`// FuncName ...`); enforce strong typing, `errors.Is`/`As`, bounded goroutines, SQL CAS, and tests.

## 1. Explicit Architecture & Import Matrix

`cmd/server -> internal/wire -> internal/interface/restful -> internal/usecase -> internal/domain` (`infrastructure -> domain`; `pkg/<topic>` & `github.com/iwen-conf/utils-pkg` shared).

| Layer | Strictly Must NOT Import |
|---|---|
| `internal/domain` | `infrastructure`, `usecase`, `interface`, DTOs, Gin, `pgx`/`database/sql`, Redis, `zap`, SDKs |
| `internal/usecase` | Gin, `net/http`, `pgx`/`database/sql`, `interface/restful/*`, persistence `models` |
| `interface/restful/controllers` | `domain/repositories`, `pgx`/`database/sql`, `pgxpool`, persistence `models` |
| `dto/requests`, `dto/responses` | `domain`, `usecase`, `repositories`, persistence `models`, Gin, drivers |

- Only `internal/wire` wires concrete infra (`InitXxx`, `NewXxx`, `EnsureXxx`, `SeedXxx`, `RegisterXxx`).
- Vocabulary: `Contract`, `Params`, `Results`, `Service`, `Repository`, `Model`, `Engine`; ban `Port`/`Adapter` and `var _ Contract = (*Service)(nil)`. Suffix repos `Repo`; validate required `Engine` in `NewService` ([go-examples.md](./go-examples.md) §1).

## 2. Composition, Zero Dynamic `any` & Typed Context (`pkg/ctxkey`)

- **Named Fields**: Inject named private fields; ban `Base*` anonymous embedding and embedding DB pools, mutexes, or SDK clients.
- **DTO Literals**: Embed `responses.Base` (`SuccessBase`), return struct literals in `c.JSON(...)`. Ban `gin.H`, `echo.Map`, `fiber.Map`, `logrus.Fields`, `c.Set`/`c.MustGet` bags, untyped `Data`, `responses.NewXxx(...)`, and `entity.ToDTO()`.
- **Narrow Interfaces**: Boundary-only (`Contract`, `repositories`, `dependencies.go`, `Engine`); never mirror full SDKs or wrap same-package helpers.
- **Zero Dynamic `any` / `interface{}`**: Ban dynamic `any`, `interface{}`, inline `interface{...}`, and `[any]`. Generic type params (`Key[T any]`) only for typed generics. Replace with named structs, `json.RawMessage`, tagged-union `Kind` structs, or `switch`-dispatched typed SQL.
- **Typed Context (`pkg/ctxkey`)**: Lock `context.WithValue`/`ctx.Value` inside `pkg/ctxkey` ([go-examples.md](./go-examples.md) §§3–4); business/controller layers never call them or use string keys. Carry cross-boundary metadata only (Trace, Auth claims, Tenant/Locale, deadline).

## 3. File Budgets, Reuse & Anti-Wrapper Rules

- **Hard Caps**: `.go`/`*_test.go <= 1200` lines (`go-file-lines`). `iwen-example`: `controllers <= 600`, `usecase/*/main.go <= 200`, `service_*.go <= 400`, `<= 2` private funcs/file (split `<feature>_helpers.go`, ban `helpers_1.go`).
- **Reuse**: stdlib (`slices`, `maps`, `cmp`, `time.DateTime`/`RFC3339`, `http.Status*`) -> `utils-pkg` & `arc idx` -> `pkg/<topic>` with tests. Ban `util`/`utils`/`common`/`misc`/`helper`.
- **No Wrappers**: Inline field reads & 1-line checks; extract only for `>= 2` callers, invariants, or `Contract`. Never format `func ... { ... }` on one line.

## 4. Mandatory Comment Conventions (`gate.sh` `go-comments`)

- Document fields **inside `struct` only**—never duplicate fields in func headers.

| Category | External Header | Internal `// 1. xxx` |
|---|---|---|
| `controllers` (`c *gin.Context`) | 三段式（`// 函数名 功能` + `// 请求体` DTO + `// 响应体` DTO） | 必须 |
| 业务 / 仓储 / 工具函数 | 三段式（无项写 `// 无`） | 必须 |
| 非 `controllers` 中间件 / 路由 | 单行 `// 函数名 功能` | 按需 |
| `*_test.go` (`Test*`/`Bench*`/`Fuzz*`) | 单行 `// TestXxx 验证xxx` | 按需 |
| `main()` / `init()` | 免模板头 | 按需 |

- Pair steps with `// N. <动作与意图>`, keep `if err != nil` attached, nesting `<= 3`, **`只补缺失，不动已有`** ([go-examples.md](./go-examples.md) §2).

## 5. Idiomatic Go Standards

- **Enums & Naming**: `MixedCaps`/`mixedCaps` (ban `ALL_CAPS`/`SNAKE_CASE`); closed enums start at `Unknown`/`Unspecified`, implement `String()`, validate at entry, `switch` with `default`.
- **Errors**: `fmt.Errorf("<op>: %w", err)`; use `errors.Is`/`As` (ban `err == target`); log once at boundary.
- **Concurrency**: `ctx` first arg (never on structs); bound goroutines via `errgroup` + drain; no `defer` in loops; no business `panic`.
- **Tx & CAS SQL**: Multi-row writes via `usecase` `TxManager`; `WHERE status = expected` CAS + `RowsAffected()`.
- **Logging (`zap`)**: Init once in `wire`/`support/logger`; zero logger in `domain`; request summary in middleware (no routine `200`, per-row, or secret logs).
