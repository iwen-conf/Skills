# Go Explicit Architecture Templates & Comment Examples (`iwen-example`)

On-demand companion to [go-conventions.md](./go-conventions.md). Load when scaffolding a new Go service/module or checking the full canonical comment example.

## 1. Standard Directory Layout (`iwen-example`)

```text
├── cmd/server/main.go                          # Thin bootstrap, signal handling, graceful drain only
├── configs/                                    # Typed config schemas
├── migrations/{up,down}/                       # Reversible SQL migrations
├── internal/
│   ├── bootstrap/                              # Post-migration & post-repo startup tasks
│   ├── constants/                              # Cross-layer stable constants ONLY (never a catch-all dump)
│   ├── domain/                                 # Plural package names ONLY; no gateways/ports/adapters/clients
│   │   ├── entities/                           # Identity, lifecycle transitions, entity invariants (no JSON/ORM tags)
│   │   ├── events/                             # Domain events
│   │   ├── filters/                            # Domain query filter value types
│   │   ├── repositories/                       # Persistence contracts in domain language + TxManager
│   │   └── services/                           # Pure cross-entity domain rules (zero I/O or logging)
│   ├── usecase/
│   │   ├── shared/                             # Shared pagination params & common application errors
│   │   └── <module>/
│   │       ├── contract.go                     # type Contract interface { ... } (controller-facing boundary)
│   │       ├── main.go                         # type Service struct + func New(...) Contract (<= 200 lines)
│   │       ├── params.go                       # Named business input structs (*Param)
│   │       ├── results.go                      # Named business output structs (*Result; never return raw entities)
│   │       ├── dependencies.go                 # Narrow consumer-owned external capability contracts
│   │       ├── service_<feature>.go            # Cohesive workflows, authz & TxManager orchestration (<= 400 lines)
│   │       └── <feature>_helpers.go            # Cohesive private helpers (validation/mapping)
│   ├── interface/restful/
│   │   ├── router/routes/                      # Route registration & middleware mounting
│   │   ├── middlewares/                        # Auth, trace, recovery, request summary middlewares
│   │   ├── dto/requests/                       # Named transport request DTOs + binding tags
│   │   ├── dto/responses/                      # base.go + meta.go + per-resource response DTOs embedding Base
│   │   └── controllers/                        # Bind DTO -> build Param -> call Contract -> struct-literal Resp (<= 600 lines)
│   ├── infrastructure/
│   │   ├── gateways/
│   │   │   ├── persistence/postgres/{models,repository}/ # DB row structs + Entity <-> Model conversion + TxManager impl
│   │   │   └── <capability>/                   # External protocols (payment, storage, notification) behind contracts
│   │   └── support/<capability>/               # Authz, cache, fulltext, logger, security: contract.go + engine.go + service.go + main.go
│   └── wire/                                   # providers.go, repositories.go, gateways.go, usecases.go, controllers.go, application.go, lifecycle.go
└── pkg/<topic>/                                # Pure zero-business-dep shared utilities + <topic>_test.go
```

## 2. Struct Field Comments & Canonical 4-Tier Function Example

```go
// CreateNoteRequest 创建笔记请求DTO
type CreateNoteRequest struct {
	Title string `json:"title" binding:"required"` // 笔记标题
	Book  Book   `json:"book" binding:"required"`  // 关联书籍信息
}

// Book 书籍信息
type Book struct {
	ISBN   string `json:"isbn"`   // 国际标准书号
	Author string `json:"author"` // 作者姓名
}

// CreateNoteResp 创建笔记响应DTO
type CreateNoteResp struct {
	Base
	Data NoteDTO `json:"data"` // 笔记详情数据
}

// CreateNote 创建笔记
// 请求体
// req CreateNoteRequest 创建笔记请求DTO
// 响应体
// resp CreateNoteResp 创建笔记响应DTO
func (ctrl *NoteController) CreateNote(c *gin.Context) {
	// 1. 绑定并校验HTTP JSON请求DTO
	var req requests.CreateNoteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ctrl.writeBindError(c, err)
		return
	}
	// 2. 调用笔记用例契约执行创建逻辑
	res, err := ctrl.noteUC.CreateNote(c.Request.Context(), req.Title, Book{ISBN: req.Book.ISBN, Author: req.Book.Author})
	if err != nil {
		ctrl.writeDomainError(c, err)
		return
	}
	// 3. 通过嵌入 Base 的结构体字面量直接返回响应DTO
	c.JSON(http.StatusOK, responses.CreateNoteResp{
		Base: responses.SuccessBase,
		Data: responses.NoteDTO{ID: res.ID, CreatedAt: res.CreatedAt.Format(time.RFC3339)},
	})
}

// TraceMiddleware 注入链路追踪ID并记录请求耗时
func TraceMiddleware(c *gin.Context) {
	c.Next()
}

// CreateNote 创建笔记
// 请求体
// ctx 请求上下文
// title 标题
// book 书籍
// 响应体
// result 创建笔记结果
// err 错误信息
func (s *Service) CreateNote(ctx context.Context, title string, book Book) (result NoteResult, err error) {
	// 1. 清洗标题首尾空白并校验必填约束
	cleanTitle := strx.TrimCollapseSpace(title)
	if cleanTitle == "" {
		return NoteResult{}, errs.ErrInvalidNoteTitle
	}
	// 2. 校验书籍标准书号格式合法性
	if !s.isbnValidator.Valid(book.ISBN) {
		return NoteResult{}, errs.ErrInvalidBookISBN
	}
	// 3. 构造纯领域笔记实体并注入 UTC 创建时间
	note := entities.NewNote(cleanTitle, book.ISBN, s.clock.NowUTC())
	// 4. 持久化领域实体到仓储层
	saved, err := s.noteRepo.Create(ctx, note)
	if err != nil {
		return NoteResult{}, fmt.Errorf("create note: %w", err)
	}
	// 5. 直接读取实体字段组装标准响应结果返回
	return NoteResult{ID: saved.ID, CreatedAt: saved.CreatedAt}, nil
}

// TestCreateNoteRejectsBlankTitle 验证空白标题时拒绝创建笔记
func TestCreateNoteRejectsBlankTitle(t *testing.T) {
	// ...
}
```
