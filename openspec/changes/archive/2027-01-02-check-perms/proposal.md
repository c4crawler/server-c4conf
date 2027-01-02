# Proposal

## Why

- 本项目作为通用配置存取中心，第1版已实现4个配置读写接口但完全未鉴权，任何人均可读取或修改配置，存在安全风险
- 权限数据已由 c4auth / c4admin 维护在 Redis 缓存并提供 gRPC 权限查询接口，本次接入统一的接口权限检测

## What Changes

- 实现 secret_key 认证与接口权限检测（Redis 权限集合优先判断，用户缓存校验与 gRPC 回退）
- 在中间件统一处理鉴权，为4个配置接口分别声明所需权限，`/health` 保持免鉴权
- 更新 `configs/` 配置结构与校验（新增 `redis`、`c4auth`），在 main 中装配依赖并随服务优雅退出释放连接

## Capabilities

### New Capabilities

- `auth-perms`: secret_key 认证与接口权限检测能力（Bearer 解析、Redis 缓存只读判断、c4auth gRPC 回退、鉴权中间件）

### Modified Capabilities

- `http-server`: 4 个 `/api/conf/*` 业务接口增加鉴权前置要求（**BREAKING**：未携带有效 `Authorization: Bearer` 或权限不足将返回 401/403，不再直接返回业务结果）
- `main`: 启动配置校验、依赖装配（新增 Redis `UniversalClient` 连通性检查与 c4auth gRPC 连接）与优雅退出释放资源范围变更

## Impact

- **BREAKING**：调用 4 个业务接口必须携带 `Authorization: Bearer <secret_key>` 并满足对应权限要求，否则返回 401/403；`GET /health` 行为不变
- 配置：`configs/` 按环境新增/完善 `redis` 与 `c4auth`（host、port、ca）配置项及启动必填校验，`configs/dev.yaml` 已预置对应配置块
- 新增公共 module 依赖：`github.com/c4crawler/go-kit`（提供 apperr/c4auth/perm/ginutil 包），间接引入其第三方依赖：`github.com/redis/go-redis/v9`、`google.golang.org/grpc` 及 `github.com/c4forge/server-c4auth`（直接引用其已生成的 `proto/auth` 包，无需本地 protoc 编译）
- 公共包抽取至独立仓库 `github.com/c4crawler/go-kit`（含 `apperr`、`c4auth`、`perm`、`ginutil` 四个根目录子包），server-c4conf 删除本地 `pkg/`，通过 `go get` 正式 module 版本依赖它
- 新增可复用公共包 `go-kit/ginutil`（gin 通用组件：统一错误输出 `WriteError`、trace-id 组件、访问日志与 Recovery 中间件、`AuthMiddleware` 鉴权中间件、`Server` 包装，不依赖本项目（server-c4conf）的 `internal/` 包，供其它使用 gin 的项目直接复用）；`internal/transport/http` 仅保留本项目薄 `NewEngine` 组装默认中间件链与 `/health`
- 新增外部运行时依赖：Redis（只读访问 `c4auth:*` 缓存）与 c4auth gRPC 服务；鉴权异常或依赖故障不得打印完整 secret_key
