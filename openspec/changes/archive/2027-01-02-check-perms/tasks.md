# Tasks

> 编码任务标记完成前，必须执行并通过代码格式化（gofmt）、lint（golangci-lint）与单元测试。

## 1. 依赖引入与配置扩展

- [x] 1.1 引入 `github.com/redis/go-redis/v9`、`google.golang.org/grpc` 与 `github.com/c4forge/server-c4auth/proto/auth` 依赖，执行 `go get`、`go mod tidy` 与 `go build ./...` 验证编译通过；确认 `go-kit/apperr` 迁移后 `go test ./go-kit/apperr/...` 通过且无残留 `internal/platform/error` 引用
- [x] 1.2 在 `internal/platform/config` 新增 `RedisConfig`（`addrs`、`db`、`password`、`master_name`、`sentinel_password`）与 `C4AuthConfig`（`host`、`port`、`ca`），加入必填与端口范围校验、CA 文件存在可读校验、环境变量覆盖（含 `REDIS_ADDRS` 逗号分隔）及 `redis.UniversalOptions` 转换；同步补齐 `config_test.go` 旧 fixture 并新增单测覆盖 `addrs` 为空、CA 文件不存在、端口越界与密码不泄露，运行 `go test -race ./internal/platform/config/...` 和 `golangci-lint run ./internal/platform/config/...` 通过

## 2. 公共权限库 go-kit/perm 实现

- [x] 2.1 实现 `go-kit/perm` 的类型骨架与公开 API（`Checker`、`NewChecker(rdb redis.UniversalClient, authClient auth.AuthClient, opts ...Option)`、`Option` 自定义 key 前缀与超时、`WithTraceID`、`CheckPerms(ctx, secretKey, perms ...string) error`），内部将 Redis 命令与 gRPC 调用抽象为未导出接口便于测试替换；实现第一跳 `SMISMEMBER` 全部满足（AND）快速通道与第三跳 gRPC `has_perms`（出站 metadata 带 `trace-id`、单次超时常量 3s 可调、`codes.Unauthenticated` 映射 401、`has_perms=false` 返回 `NewForbiddenError("用户无此接口权限", reason)`）
- [x] 2.2 实现第二跳用户缓存 `HGET c4auth:sk2user-info` 回退校验：按最后一个 `|` 解析 `user_id` 与 `is_active`（`==1` 为激活）；用户不存在或 `is_active` 非 1 返回 `NewUnauthorizedError("认证失败", cause)`（`Cause` 区分原因），缓存 value 格式损坏返回 `NewDependencyError`；保证全程对 Redis 只读不写且不 import 任何 `internal/` 包
- [x] 2.3 实现依赖异常分类与 `Cause` 脱敏：超时（`context.DeadlineExceeded`、`codes.DeadlineExceeded`、`net.Error` 超时）返回 `NewDependencyTimeoutError`，其余依赖失败返回 `NewDependencyError`（`Message` 固定规范文案），`Cause` 压扁字符串、无 `Unwrap` 且对其中出现的完整 secret_key 与 Redis key 做掩码；编写 Mock 单测覆盖全部判定分支、trace-id metadata 透传与脱敏（`go test -race -cover ./go-kit/perm/...` 覆盖率 ≥90%），另写真实 Redis **db 10** 集成测试（独立测试前缀 key、结束清理、不碰 db 0、不开 `t.Parallel()`）验证 `SMISMEMBER`/`HGET` 解析，`go test ./go-kit/perm/...` 与 lint 通过

## 3. HTTP 鉴权中间件与路由挂载

- [x] 3.1 在 `internal/transport/http/auth_middleware.go` 实现 `PermChecker` 接口与 `AuthMiddleware(checker PermChecker, perms ...string) gin.HandlerFunc`：解析 `Authorization` 的 `Bearer <token>`（scheme 大小写不敏感、token 非空且不含空白），通过 `perm.WithTraceID` 把当前 `trace_id` 注入 ctx，缺失或格式非法直接 401 返回且不调用 checker，其余错误直接调 `WriteError`；编写中间件单测覆盖各种合法/非法头、`c.Next()` 放行、checker 返回各类 `go-kit/apperr` 时状态码 401/403/500/502/504 正确且响应不含 `Cause`，运行 `go test -race ./internal/transport/http/...` 与 lint 通过
- [x] 3.2 调整 `internal/conf/handler` 的 `RegisterRoutes` 支持挂载鉴权中间件并声明权限：`update_conf` 要求 `c4conf.add_conf` + `c4conf.change_conf`，`patch_update_conf` 仅 `c4conf.change_conf`，`get_conf` 与 `get_conf_by_key` 为 `c4conf.view_conf`；`internal/transport/http` 中间件顺序保持 Trace → AccessLog → Recovery → Auth，`GET /health` 不挂鉴权；更新 `conf_handler_test.go` 适配鉴权并新增测试覆盖未认证 401 优先于 422、部分权限不足 403 不调 service、具备权限正常返回原响应、`/health` 无凭证 200，运行 `go test -race ./internal/conf/handler/... ./internal/transport/http/...` 与 lint 通过

## 4. main 装配与全量门禁

- [x] 4.1 更新 `cmd/c4conf/main.go`：用 `redis.NewUniversalClient` 创建客户端并带超时 `PingContext` 校验（失败报错退出且日志不含密码），读取 `c4auth.ca` 用 `credentials.NewClientTLSFromFile` 建立 TLS gRPC 连接与 `auth.NewAuthClient`，创建 `perm.NewChecker` 并注入 4 个业务路由的鉴权中间件；优雅停机时依次关闭 HTTP、`gRPC` 连接、`redis.UniversalClient` 与 postgres 且所有 Close 错误均检查记录，保留启动正常日志；执行 `make build` 与 `go vet ./...` 验证通过
- [x] 4.2 补充启动与真实 gRPC 验证测试：验证启动时 Redis 不可达（或连接失败）报错退出且不监听端口、Redis 正常时正常启动；使用本机真实 c4auth gRPC（`127.0.0.1:33002` + `/data/ssl/ca.pem`）测试 `go-kit/perm` 真实 `has_perms` 调用与超时配置（地址支持环境变量覆盖，不可达时测试失败，不写端到端脚本目录）；运行 `go test -race ./...` 通过
- [x] 4.3 全量质量门禁：确认 `gofmt -l .` 输出为空、`golangci-lint run ./...` 无告警、`go test -race ./...` 全部通过，并检查 `go-kit/perm` 与 `go-kit/apperr` 的导入列表不含任何 `/internal/` 路径、代码与日志中没有明文打印密码或完整 secret_key 的地方，核对 `docs/design/20270102-第1个版本.md` 与本变更设计描述一致

## 5. c4auth 包拆分重构

- [x] 5.1 新建公开包 `go-kit/c4auth`（包名 `c4auth`，不 import 任何 `internal/` 包）：封装 `Client` 与 `New(addr, caFile string, opts ...Option)`（内部完成 CA TLS 凭证与 `grpc.NewClient` 创建）、`NewWithClient`（复用外部连接或 Mock）、`Close()`（仅关闭自有 `grpc.ClientConn`）、`WithRPCTimeout`（默认 3s）；实现纯 Go 签名 `HasPerms(ctx, secretKey, perms) (bool, string, error)`、`GetUserInfo(ctx, userID) (*auth.UserInfo, error)` 并导出单方法窄接口 `HasPermsClient`；统一负责单次 RPC 超时与 gRPC 错误到 `go-kit/apperr` 映射（Unauthenticated→401、NotFound→404、DeadlineExceeded/超时→504、其余→502，Cause 压扁并对 secretKey 掩码）；编写 Mock 单测与真实本机 c4auth（`HasPerms`/`GetUserInfo`）调用测试，`go test -race -cover ./go-kit/c4auth/...` 覆盖率 ≥90% 且 lint 通过
- [x] 5.2 重构 `go-kit/perm` 仅依赖 `c4auth.HasPermsClient`（不再 import `auth` proto、`grpc` 主包、`codes`、`status`），`CheckPerms` 第三跳调用其 `HasPerms` 并对 `*go-kit/apperr.Error` 直通、`hasPerms=false` 映射 `ForbiddenError`，`trace-id` 通过 `metadata.AppendToOutgoingContext` 写入 ctx 透传；精简 Mock 无需再写 `GetUserInfo` 桩，更新 `go-kit/perm` 全部单测与集成测试；同步简化 `cmd/c4conf/main.go`（改用 `c4auth.New` + `defer Close()` 保证 gRPC→Redis→DB 关闭顺序，移除 grpc/credentials/proto 直接 import）；运行相关包 `go test -race` 与 lint 通过
- [x] 5.3 同步 `docs/design/20270102-第1个版本.md` 公共包说明与本次重构设计一致性，执行全量门禁（`gofmt -l .` 为空、`golangci-lint run ./...` 0 issues、`go test -race ./...` 全部通过、检查 `pkg/` 下各包均无 `/internal/` import）

## 6. go-kit/ginutil 公共 gin 工具包抽取

- [x] 6.1 新建公开包 `go-kit/ginutil`（包名 `ginutil`，不 import 任何 `internal/` 包）：将 `WriteError`（含 9 种 `go-kit/apperr` 状态码映射、`Cause` 不外泄、5xx 日志带 `trace_id`）与 trace-id 组件（`TraceHeader`、`TraceIDFromContext`、`TraceMiddleware`、32 位小写 hex 生成校验）以及 `AuthMiddleware`（`PermChecker` 接口、`Bearer` 解析、经 `perm.WithTraceID` 注入 trace-id）移入该包；为这三块编写完整单元测试（可覆盖未导出辅助函数），运行 `go test -race ./go-kit/ginutil/...` 与 lint 通过
- [x] 6.2 精简 `internal/transport/http`（删除已迁移的 `error.go`、`auth_middleware.go` 及 trace 代码，`NewEngine` 改挂 `ginutil.TraceMiddleware()`，访问日志与 Recovery 复用 `ginutil`），更新 `main.go`、`conf/handler` 测试及 `transport/http` 测试引用到 `go-kit/ginutil`，保持中间件执行顺序 Trace → AccessLog → Recovery → Auth 与原有 HTTP 行为不变；同步更新 `design.md` 中过时的包路径残留，运行全量门禁（`gofmt`、`golangci-lint`、`go test -race ./...`、`pkg/` 各包零 `/internal/` import 检查）与 `openspec validate --strict`

## 7. ginutil 通用中间件与 Server 收拢

- [x] 7.1 将 `AccessLogMiddleware`（`msg=http`、`trace_id`/`duration`/`proto`/`method`/`path`/`status` 字段）与 `RecoveryMiddleware` 移入 `go-kit/ginutil/middleware.go`（内部直接调用包内 `TraceIDFromContext` 与 `WriteError`），将 `Server`（`NewServer`、`ListenAndServe`、`Shutdown`）移入 `go-kit/ginutil/server.go`；把对应的访问日志、panic 恢复、优雅停机单测迁入 `go-kit/ginutil` 并通过 `go test -race` 与 lint 验证
- [x] 7.2 精简 `internal/transport/http` 为仅保留薄 `NewEngine`（组装 `ginutil.TraceMiddleware`/`AccessLogMiddleware`/`RecoveryMiddleware` 与 `/health`），删除冗余重复单测、保留验证全链路中间件顺序（Trace → AccessLog → Recovery → Auth）与 `/health` 的集成测试；更新 `main.go` 中 `NewServer` 引用到 `ginutil`，同步 `proposal.md`/`design.md` 描述，运行全量门禁（`gofmt`、`golangci-lint`、`go test -race ./...`、`pkg/` 零 `/internal/` import、`openspec validate --strict`）

## 8. 公共包迁移至独立 go-kit 仓库

- [x] 8.1 将 `apperr`、`c4auth`、`perm`、`ginutil` 四个包平铺迁入独立仓库 `github.com/c4crawler/go-kit` 根目录，包间 import 改为该模块路径；测试 Redis 配置改为环境变量读取（默认 `127.0.0.1:6379` 与 db 10）使仓库脱离业务项目配置独立可测；在 go-kit 独立运行 `go mod tidy`、`gofmt`、`golangci-lint` 与 `go test -race` 全过后 commit 并 push 到 GitHub `main`（commit `4008aa31`）
- [x] 8.2 删除 server-c4conf 本地 `pkg/` 目录，全部 Go import 改为 `github.com/c4crawler/go-kit/*`，通过 `go get github.com/c4crawler/go-kit@4008aa31...` 拉取正式版本 `v0.0.0-20270102151736-4008aa31cd7c`（无本地 `replace`、无 `go.work`）；同步更新 OpenSpec 与 `docs/` 中的包路径引用，全量通过 `gofmt`、`golangci-lint` 0 issues 与 `go test -race -count=1 ./...` 及 `openspec validate check-perms --strict`

