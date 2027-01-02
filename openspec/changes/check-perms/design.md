# Design

## Context

- 第1版已实现4个 `/api/conf/*` 接口、`/health`、`internal/transport/http` 的 trace-id/访问日志/recovery/错误转换中间件，以及 `internal/platform/config`
- `WriteError` 已随公共组件移入 `pkg/ginutil`，支持 401 `UnauthorizedError` 与 403 `ForbiddenError` 等 9 种状态码映射，直接复用
- 权限数据由 c4auth / c4admin 维护，缓存格式见 `docs/rules/secret-key缓存说明.md`；gRPC 接口 `has_perms` 见 `server-c4auth` 的 `proto/auth/auth.proto`
- `server-c4auth` 仓库已提交 `proto/auth` 生成代码（`auth.pb.go`、`auth_grpc.pb.go`），可直接 import
- 权限检测与 c4auth gRPC 客户端后续都会被其它服务复用，因此拆分为 `pkg/c4authclient`（gRPC 客户端封装）与 `pkg/perm`（权限规则）两个公开库（开发规范第 2 节：`pkg/` 存放可被外部复用的通用库）
- `configs/dev.yaml` 已包含 `redis`（`addrs`、`db`、`password`、`master_name`、`sentinel_password`）与 `c4auth`（`host`、`port`、`ca`）配置块；本地 Redis 有密码保护，gRPC 33002 使用 TLS（CA 证书 SAN 含 `127.0.0.1`）

## Goals / Non-Goals

**Goals:**

同 proposal，不重复列出

**Non-Goals:**

- 不用写部署相关文档或接口文档（接口已有的请求参数与响应结构不变，只加鉴权要求）
- 不负责 Redis 权限缓存的写入、同步、主动过期或数据迁移（由 c4auth / c4admin 负责）
- 不改动 `ConfService`、`ConfRepo` 的业务逻辑与方法签名；鉴权逻辑不侵入 handler 业务处理代码
- 不为其它服务单独新建公共仓库或改 module 路径；复用方式为本模块下公开的 `pkg/c4authclient` 与 `pkg/perm` 导出包

## Decisions

### Decision: 拆分为可复用的 pkg/c4authclient 与职责单一的 pkg/perm

- 拆分原因（消费者侧窄接口原则）：c4auth 的 gRPC `AuthClient` 同时包含 `HasPerms` 与 `GetUserInfo` 两个方法，`pkg/perm` 只使用 `HasPerms`。若直接依赖 `AuthClient` 会迫使 `perm` 的调用方和 Mock 实现用不到的 `GetUserInfo`；同时其它服务也需要复用 c4auth 的两个 RPC 接口及 TLS 连接建立逻辑
- 新增公开包 `pkg/c4authclient`（包名 `c4authclient`，放在 `pkg/` 供外部项目直接 import，不 import 任何 `internal/` 包）：
  - 职责：统一封装 c4auth gRPC 的两个方法 `HasPerms` 与 `GetUserInfo`，管理 TLS 证书加载、`grpc.ClientConn` 创建与关闭、单次 RPC 超时（默认 3s，`WithRPCTimeout` 可调）、gRPC 错误到 `pkg/error` 的统一映射与 `Cause` 压扁脱敏
  - 构造与生命周期：`New(addr, caFile string, opts ...Option) (*Client, error)` 内部通过 `credentials.NewClientTLSFromFile` 建立 TLS 连接（`ownsConn=true`）；另提供 `NewWithClient(c auth.AuthClient, opts ...Option)` 供已有连接或 Mock 使用（`ownsConn=false`，`Close()` 为空操作）；`Close() error` 只关闭自有的 `grpc.ClientConn`，错误需检查
  - 纯 Go 方法签名（proto 请求/响应类型封装在包内部，`GetUserInfo` 返回 `*auth.UserInfo`）：
    - `HasPerms(ctx context.Context, secretKey string, perms []string) (hasPerms bool, reason string, err error)`
    - `GetUserInfo(ctx context.Context, userID int64) (*auth.UserInfo, error)`
  - 导出单方法窄接口供 `perm` 使用：`type HasPermsClient interface { HasPerms(ctx context.Context, secretKey string, perms []string) (bool, string, error) }`，`*Client` 直接满足该接口
  - 依赖方向单向：`perm` 依赖 `c4authclient`，`c4authclient` 只依赖 `pkg/error`、proto 生成包与 grpc 库，绝不反向依赖 `perm`，无循环依赖
- `pkg/perm`（公开库，同样不 import 任何 `internal/` 包）：
  - 构造函数调整为 `NewChecker(rdb redis.UniversalClient, authClient c4authclient.HasPermsClient, opts ...Option) *Checker`：只依赖 1 方法的 `HasPerms` 接口，不再 import `auth` proto 或 `grpc` 主包/`codes`/`status`；Mock 实现不再需要写 `GetUserInfo` 空桩
  - 内部仍保留 Redis 的 `SMIsMember`/`HGet` 调用、缓存解析、三跳业务判定与 Redis 错误映射
  - trace-id 传递：`perm.WithTraceID` 继续由调用方使用；第三跳调用 `c4authclient` 前，`perm` 通过 `metadata.AppendToOutgoingContext` 把 `trace-id` 写入 `rpcCtx` 的出站 metadata，`c4authclient` 原样使用该 ctx 调用 gRPC，由 gRPC 原生机制自动透传 metadata（两个包之间无需共享自定义 ctx key）
  - 备选方案：让 `perm` 自己 import proto 并用窄接口 `HasPerms(ctx, *auth.HasPermsReq, ...)`——仍会把 proto/gRPC 类型泄露给所有 `perm` 接入方与 Mock，故采用纯 Go 签名的 `c4authclient.HasPermsClient`

### Decision: 公共错误包 pkg/error 统一复用与分层错误职责

- 公共错误包位于 `pkg/error`（包名 `error`，import 别名 `errorpkg`），所有业务代码与 `pkg/c4authclient`、`pkg/perm`、`pkg/ginutil` 共用这一套错误构造函数，`Error` 无 `Unwrap`（错误原因压扁进 `Cause`）
- `pkg/c4authclient` 负责把 gRPC 传输/RPC 层错误统一映射为 `pkg/error`：
  - `codes.Unauthenticated` → `NewUnauthorizedError("认证失败", cause)`（供上层直接透传为 401）
  - `codes.NotFound` → `NewNotFoundError("用户不存在", cause)`（供 `GetUserInfo` 调用方使用）
  - `codes.DeadlineExceeded`、`context.DeadlineExceeded` 或网络超时 → `NewDependencyTimeoutError(cause)`（`Message` 固定“依赖服务繁忙，请稍后重试”）
  - 其余 gRPC/RPC 错误（如 `codes.Unavailable`、连接失败）→ `NewDependencyError(cause)`（`Message` 固定“依赖服务暂不可用”）
  - `Cause` 为压扁后的 `err.Error()` 加 `trace_id`（若可取），并对参数中的 `secretKey` 做掩码替换，绝不泄露完整 secret_key
- `pkg/perm` 负责权限业务语义错误与 Redis 错误：
  - Redis 错误：`redis.Nil` 表示用户不存在（业务 401 语义），超时返回 `NewDependencyTimeoutError`，其余返回 `NewDependencyError`
  - 第三跳调用 `c4authclient.HasPerms`：若返回的错误已是 `pkg/error` 的 `*error.Error`（用 `errors.As` 判断）则直接透传（保留其 `Message` 与压扁后的 `Cause`）；若是未预期的普通错误则兜底包装为 `NewDependencyError`
  - 仅当 `HasPerms` 返回无错误但 `hasPerms=false` 时，由 `perm` 构造 `NewForbiddenError("用户无此接口权限", reason)`，`reason` 仅写入 `Cause`

### Decision: 缓存与 gRPC 契约（封装在 pkg/perm 内部）

#### 1. Redis 缓存只读约定

- `pkg/perm` 对 Redis 只读不写，不执行任何 `SADD`/`HSET`/`DEL`/过期设置操作（单测中测试自行构造测试数据除外）
- 缓存刷新由 c4auth 侧负责：因此“本地只读不更新缓存”与缓存说明中“RPC 获取真实情况同时缓存更新”不冲突，后者指 c4auth 在 `has_perms` 内部更新缓存
- 权限缓存 key（默认 `c4auth:sk2perms:` 前缀拼接 secret_key）：
  - 类型为 set，成员为权限字符串（如 `c4conf.view_conf`）
  - 使用单条 `SMISMEMBER key perm1 perm2 ...` 一次传所有所需权限，`go-redis` 返回 `[]int64`（或 `SMISMEMBER` 的整数 slice），全为 1 表示全部满足
- 用户信息缓存 key（默认 `c4auth:sk2user-info`）：
  - 类型为 hash，hkey 为 secret_key，使用 `HGET` 查询
  - value 格式为 `"user_id|int(is_active)"`（实测形如 `"3|1"`、`"4|0"`）
  - 解析规则：按最后一个 `|` 分隔，`user_id` 解析为 int64，`is_active` 解析为整数后 `== 1` 视为可用，`0` 视为不可用
  - value 格式非法（无 `|` 或数字解析失败）：视为依赖缓存数据异常，返回 `NewDependencyError` 错误并记录内部原因，绝不放行

#### 2. gRPC has_perms 调用（位于 pkg/c4authclient）

- `pkg/c4authclient` 内部持有 `auth.AuthClient` 与 `grpc.ClientConn`，调用 `HasPerms(ctx, &auth.HasPermsReq{SecretKey: secretKey, Perms: perms})` 时传入带超时的 `rpcCtx`
- 单次 RPC 超时在 `c4authclient` 内通过 `context.WithTimeout(ctx, c.timeout)` 实现（默认 3s，`WithRPCTimeout` 可配）；`ctx` 上的 outgoing metadata（含上层放入的 `trace-id`）会被 gRPC 自动携带到服务端
- `GetUserInfo(ctx, userID)` 同样套用单次超时与统一错误映射规则；返回原始 `*auth.UserInfo` 供需要的业务方使用

### Decision: 鉴权判定流程

`Checker.CheckPerms(ctx, secretKey, perms...)` 的判定步骤：

1. 防御性校验：`perms` 为空时直接返回 nil（业务路由均传非空权限）；`secretKey` 为空白时返回 `NewUnauthorizedError("认证失败", ...)`
2. 第一跳快速通道：调用 Redis `SMISMEMBER` 查 `c4auth:sk2perms:{secretKey}`
   - 所有所需权限返回结果均为 1 → 立即放行返回 nil（最常见合法路径仅需 1 次 Redis 往返，不再查 `sk2user-info`）
   - 未全部命中（含 key 不存在、部分权限为 0）→ 进入第 3 步
3. 第二跳用户状态校验：调用 `HGET c4auth:sk2user-info <secretKey>`
   - 键不存在（`redis.Nil`）→ 返回 `NewUnauthorizedError`（401）
   - 存在但 `isActive` 不为 1 → 返回 `NewUnauthorizedError`（401）
   - 以上失败对外 `Message` 统一为 `"认证失败"`，`Cause` 区分“用户不存在”或“用户未激活”供日志查看，防止枚举 secret_key
   - `isActive=true` → 进入第 4 步
4. 第三跳 RPC 实时查询：构造 `rpcCtx`（外层超时兜底 + `metadata.AppendToOutgoingContext` 写入 `trace-id`），调用 `c4authclient.HasPerms` 接口的 `HasPerms(rpcCtx, secretKey, perms)`
   - 返回 err 为 `*pkg/error.Error`（`c4authclient` 已完成 Unauthenticated→401、超时→504、其它 RPC 失败→502 映射）→ 直接透传
   - 返回普通未分类 err → 包装为 `NewDependencyError`
   - 无 err 且 `hasPerms=true` → 返回 nil 放行
   - 无 err 且 `hasPerms=false` → 返回 `NewForbiddenError`（`Message` 固定 `"用户无此接口权限"`，`Cause` 为脱敏后的 `reason`）

Redis 异常统一规则：

- Redis 超时（`context.DeadlineExceeded`、`net.Error` 超时）→ 返回 `NewDependencyTimeoutError`（`Message` 固定“依赖服务繁忙，请稍后重试”）
- 其他 Redis 调用错误 → 返回 `NewDependencyError`（`Message` 固定“依赖服务暂不可用”）
- 所有日志与 `Cause` 禁止包含完整 secret_key（包装错误时需掩码处理 Redis key 中的 secretKey 部分），记录 `trace_id` 便于追踪

### Decision: 公共 gin 工具包 pkg/ginutil 与接口权限声明

#### 1. `pkg/ginutil` 内容与边界

- 目录与包名：`pkg/ginutil/`，包名 `ginutil`，公开可 import，不 import 任何 `internal/` 包
- 包含三类 gin 通用组件（从原 `internal/transport/http` 迁入）：
  1. 统一错误输出 `WriteError(c *gin.Context, err error)`：按 `pkg/error` 的 `Type` 映射 9 种 HTTP 状态码（400/401/403/404/422/429/500/502/504），输出 `{"status": err.Type.String(), "message": err.Message}`，未识别错误兜底 500 `InternalError`（`Message` 为“系统异常”），`Cause` 仅写服务端 5xx 日志（带 `trace_id`）绝不返回客户端
  2. trace-id 组件：`TraceHeader = "X-Trace-Id"`、`TraceMiddleware()`（32 位小写 hex 校验复用或 `crypto/rand` 生成并写入 ctx 与响应头）、`TraceIDFromContext(ctx) string`
  3. 通用中间件：`AccessLogMiddleware(logger)`（`msg="http"`，字段 `trace_id`/`duration`/`proto`/`method`/`path`/`status`）与 `RecoveryMiddleware(logger)`（捕获 panic 调用包内 `WriteError` 返回 500）
  4. 鉴权中间件 `PermChecker` 接口（`CheckPerms(ctx, secretKey, perms ...string) error`）与 `AuthMiddleware(checker PermChecker, perms ...string) gin.HandlerFunc`
  5. `Server` 包装：`NewServer(port, handler)`（含 `ReadHeaderTimeout` 5s）、`ListenAndServe()`、`Shutdown(ctx)`，供各 gin 服务统一启动与优雅停机
- 包内依赖：`pkg/ginutil` 可依赖 `pkg/perm`（仅为 `perm.WithTraceID` 注入 trace-id）与 `pkg/error` 及 gin；`pkg/perm` 不依赖 `ginutil`，无循环依赖

#### 2. `AuthMiddleware` 内部流程

- 中间件签名保持：`AuthMiddleware(checker PermChecker, perms ...string) gin.HandlerFunc`，构造时复制 `perms` 切片防外部修改
- 执行步骤：
  1. 从请求头 `Authorization` 解析 `Bearer <token>`（scheme 大小写不敏感，token 非空且不含空白字符）
     - 缺失或格式非法 → 直接调用包内 `WriteError` 输出 401 `NewUnauthorizedError("缺少有效的认证凭据", ...)`，不调用 `PermChecker`、不查 Redis/gRPC，`Cause` 不记录原始 token
  2. `checker` 为 nil → 防御性返回 500 `NewInternalError`
  3. 从 `TraceIDFromContext(c.Request.Context())` 取 trace-id 并用 `perm.WithTraceID` 写入子 ctx（调用方 Trace 中间件已先执行，所以必有值）
  4. 调用 `checker.CheckPerms(ctx, secretKey, perms...)`：成功 `c.Next()`，失败直接 `WriteError(c, err)`

#### 3. 引擎挂载与中间件顺序（`internal/transport/http` 薄封装）

- `internal/transport/http` 仅保留一个薄 `NewEngine(logger)`：`gin.New()` 后挂载 `ginutil.TraceMiddleware()` → `ginutil.AccessLogMiddleware(logger)` → `ginutil.RecoveryMiddleware(logger)`，并注册 `GET /health` 返回 `{"status": "OK"}`
- 路由级挂载 `ginutil.AuthMiddleware` 时 gin 的执行顺序自然为：Trace → AccessLog → Recovery → Auth → handler（满足日志记录最终 401/403 状态、鉴权时 trace-id 已存在）
- 路由声明在 `conf/handler.RegisterRoutes`（`main.go` 注入的工厂内部调用 `ginutil.AuthMiddleware`）：
  - `POST /api/conf/update_conf`：`c4conf.add_conf`、`c4conf.change_conf`（AND）
  - `POST /api/conf/patch_update_conf`：`c4conf.change_conf`
  - `POST /api/conf/get_conf`：`c4conf.view_conf`
  - `POST /api/conf/get_conf_by_key`：`c4conf.view_conf`
  - `GET /health`：无需认证（由 `NewEngine` 注册，不挂路由级鉴权）

### Decision: 配置、main 装配与优雅退出调整

#### 1. 配置结构扩展（`internal/platform/config`）

- 新增 `RedisConfig`（mapstructure `redis`）：
  - `Addrs []string`（`addrs`，必填非空，支持环境变量逗号分隔覆盖）、`DB int`（`db`，默认 0）
  - `Password string`（`password`）、`MasterName string`（`master_name`，空为单机、非空走哨兵）、`SentinelPassword string`（`sentinel_password`）
  - 提供转换为 `redis.UniversalOptions` 的方法（或放在 main 转换），密码不写入日志
- 新增 `C4AuthConfig`（mapstructure `c4auth`）：
  - `Host string`（必填非空）、`Port int`（1~65535）、`CA string`（必填且文件存在可读）
- 兼容旧测试：`Validate` 增加上述必填校验后，`config_test.go` 原有不含 `redis`/`c4auth` 段的测试 YAML 需同步补齐字段

#### 2. main 装配顺序与资源释放

- `cmd/c4conf/main.go` 流程：
  1. 加载并校验配置、初始化 slog（不变）
  2. 初始化 sqlx postgres 并 ping 校验（不变）
  3. 用 `redis.NewUniversalClient(opts)` 创建客户端并带超时 `PingContext` 校验连通性，失败报错退出
  4. 调用 `c4authclient.New(cfg.C4Auth.Address(), cfg.C4Auth.CA)` 创建 c4auth 客户端（包内完成 CA TLS 与 `grpc.NewClient`），注册 `defer Close()`（放在 Redis defer 之后，保证 LIFO 关闭顺序）；构造失败直接报错退出
  5. `perm.NewChecker(redisClient, c4authClient)` 创建 checker（`*c4authclient.Client` 满足单方法 `HasPermsClient` 接口）→ 组装鉴权中间件到 4 个业务路由 → 启动监听并输出启动正常日志
  6. 收到 SIGINT/SIGTERM 优雅退出：`http.Server.Shutdown` 等待在途请求完成 → defer LIFO 依次执行 `c4authClient.Close()`（gRPC）→ `rdb.Close()`（Redis）→ `db.Close()`（Postgres），所有 Close 错误均检查记录，不用 `_` 丢弃。`main.go` 不再直接 import proto、grpc 或 credentials 包

### Decision: 单元测试策略

- `pkg/c4authclient` 测试：
  - 通过 `NewWithClient(mockAuthClient)` 注入 Mock 的 `auth.AuthClient`，覆盖 `HasPerms`/`GetUserInfo` 正常返回、各类 gRPC code 到 `pkg/error` 的映射、secretKey 掩码、单次超时触发与自有连接关闭语义，覆盖率 ≥90%
  - 另写针对本机真实 c4auth（`127.0.0.1:33002` + `/data/ssl/ca.pem`）的集成测试：用 `New` 创建客户端验证 TLS 握手、`HasPerms` 与 `GetUserInfo` 真实调用及 `Close` 行为（不可达时测试失败）
- `pkg/perm` 单测：
  - Mock 仅需实现 1 个方法的 `HasPermsClient`（不再需要 `GetUserInfo` 桩）与内部 Redis `cacheStore` 接口，覆盖全部三跳分支、`pkg/error` 错误直通、reason 入 `Cause` 与脱敏，覆盖率 ≥90%
  - 真实 Redis **db 10** 集成测试使用 `c4authclient.HasPermsClient` 的简单桩函数验证 `SMIsMember`/`HGet` 解析与只读不变性；独立测试前缀 key、结束清理、不碰 db 0、不开 `t.Parallel()`
  - 与真实 c4auth 联动的测试通过注入 `c4authclient.New(...)` 构造的真实客户端进行，验证跨包 `HasPerms` 与 metadata 透传
- `pkg/ginutil` 单测：覆盖 `WriteError` 9 种状态码与未识别错误兜底、trace-id 复用/生成/上下文读取、`AuthMiddleware` 头解析与错误直通
- 中间件与 handler 单测：`httptest` + Mock `PermChecker`，覆盖无头/坏 Bearer 头 401 且不调用 checker、checker 各类错误到 HTTP 401/403/500/502/504 的直接映射与 `Cause` 不外泄、权限声明正确、`/health` 免鉴权

## Risks / Trade-offs

- [先查 sk2perms 命中即放行] → 若用户被停用但 `sk2perms` 集合未及时清理，已缓存的权限在缓存清理前仍可能命中放行。这是为换取合法请求“一次 Redis 检测即过”而选择的性能权衡，依赖 c4auth 停用用户时同步清理对应权限集合收敛风险
- [缓存 `sk2perms` 不可信，新增权限可能未包含] → 未命中时不直接拒绝，而是走 gRPC `has_perms` 查真实结果，保证超管新增权限后无需等缓存刷新即可生效
- [错误包路径迁移影响存量代码] → 通过全仓 import 替换、`gofmt`、lint 与 `go test -race ./...` 保证全部引用更新到 `pkg/error`；换来 `pkg/perm` 与外部项目共用同一套标准错误且 HTTP 层零转换直出
- [Redis 或 c4auth gRPC 故障] → 统一返回 502/504 依赖错误并记脱敏日志，不误报为 401/403，也不降级为无鉴权放行
- [敏感信息泄露风险] → secret_key 会出现在 Redis key 中，包装错误字符串时需剔除/掩码 Redis key，避免把完整 secret_key 写进日志
