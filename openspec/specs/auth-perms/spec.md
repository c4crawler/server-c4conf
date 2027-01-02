# auth-perms Specification

## Purpose

提供可跨项目复用的 secret_key 认证与权限检测能力：通过 Redis 权限集合快速判断、用户状态缓存校验与 c4auth gRPC 实时查询相结合，在保证合法请求低延迟的同时支持权限变更实时生效，并以统一错误类型供接入方直接使用。

## Requirements

### Requirement: 权限检测能力公开可复用

权限检测核心能力 SHALL 封装在公开包 `go-kit/perm`、c4auth gRPC 双接口客户端能力封装在公开包
`go-kit/c4auth`、gin 通用组件与鉴权中间件封装在公开包 `go-kit/ginutil`（含 `WriteError`
与 trace-id 处理），供外部项目直接 import，三者均不依赖本项目的任何 `internal/` 包。
`go-kit/perm` 仅依赖 `c4auth` 的单方法 `HasPerms` 接口（无需实现 `GetUserInfo`）与
调用方注入的 Redis 客户端；连接的生命周期由调用方管理。检测失败返回 `apperr` 包中的
公共常用错误类型。

#### Scenario: 外部包可独立引用

- **WHEN** 检查 `go-kit/perm`、`go-kit/c4auth` 与 `go-kit/ginutil` 的依赖关系，并由外部项目组装 gin 路由与权限检测实例
- **THEN** 三个公开包均不 import 本项目的任何 `internal/` 包，且错误输出与权限检测返回的错误均为 `go-kit/apperr` 常用错误

#### Scenario: perm 只要求单方法权限查询接口

- **WHEN** 为一个只实现了 `HasPerms` 方法的轻量客户端（未实现 `GetUserInfo`）注入 `go-kit/perm`
- **THEN** 可直接构造权限检测器并完成权限检测

#### Scenario: 连接生命周期由调用方管理

- **WHEN** 权限检测操作执行完成
- **THEN** 被注入的 Redis 客户端与 gRPC 客户端未被关闭，可继续被调用方复用


### Requirement: Redis 权限集合快速判断

对于非空所需权限列表，权限检测 SHALL 先对集合键 `c4auth:sk2perms:{secret_key}`
执行一次集合成员判断，要求列表中的权限全部存在（全部满足 AND）。全部命中时
MUST 立即判定通过，不再查询用户缓存或调用 gRPC。

#### Scenario: 全部所需权限命中直接通过

- **WHEN** 请求权限为 `["c4conf.add_conf", "c4conf.change_conf"]`，集合中两者均存在
- **THEN** 返回通过（无错误），且不查询 `c4auth:sk2user-info`、不发起 gRPC 请求

#### Scenario: 部分权限未命中不直接通过

- **WHEN** 请求权限为 `["c4conf.add_conf", "c4conf.change_conf"]`，集合中仅有 `c4conf.add_conf`
- **THEN** 不直接通过，继续进入用户状态校验步骤

#### Scenario: 权限集合键不存在时进入用户状态校验

- **WHEN** `c4auth:sk2perms:{secret_key}` 集合键不存在，但用户缓存存在该有效用户
- **THEN** 继续查询用户缓存，不直接返回权限不足错误


### Requirement: 用户缓存状态校验

权限集合未全部命中时，SHALL 通过 hash 键 `c4auth:sk2user-info`（字段名为
secret_key，值为 `user_id|int(is_active)` 格式）判断用户是否存在且可用。
`is_active` 为整数 1 视为可用。用户不存在或未激活时 MUST 返回
`UnauthorizedError`，对外 `Message` 统一为“认证失败”。

#### Scenario: 用户不存在返回 401 错误类型

- **WHEN** `c4auth:sk2user-info` 中不包含该 secret_key 字段，且权限集合未命中
- **THEN** 返回 `UnauthorizedError`，`Message` 为“认证失败”，`Cause` 不返回给外部调用方

#### Scenario: 用户被停用返回 401 错误类型

- **WHEN** 缓存值中 `is_active` 为 0 且权限集合未全部命中
- **THEN** 返回 `UnauthorizedError`，`Message` 为“认证失败”，不调用 gRPC 查询权限

#### Scenario: 用户缓存格式损坏拒绝放行

- **WHEN** 缓存值缺少分隔符或 `is_active` 不是合法整数
- **THEN** 判定不通过并返回 `DependencyError`（缓存数据异常），绝不放行


### Requirement: gRPC 实时权限查询回退

当权限集合未全部命中且用户存在、`is_active` 为 1 时，SHALL 调用 c4auth 的
`has_perms` gRPC 接口获取最新权限判定结果，所需权限作为请求中的权限列表传入。
若上下文通过公开接口设置了 trace-id，则 gRPC 请求 metadata 中 MUST 携带值为该
trace-id 的 `trace-id` 条目。单次查询 MUST 设置超时上限。

#### Scenario: gRPC 返回有权限则放行

- **WHEN** 用户激活但权限集合未命中，且 gRPC `has_perms` 返回 `has_perms` 为 true
- **THEN** 权限检测返回通过（无错误）

#### Scenario: gRPC 返回无权限返回 403 错误类型

- **WHEN** 用户激活且 gRPC `has_perms` 返回 `has_perms` 为 false 并带有 `reason` 文本
- **THEN** 返回 `ForbiddenError`，`Message` 固定为“用户无此接口权限”，`reason` 仅记录在 `Cause` 中

#### Scenario: 上下文带 trace-id 时传递给 gRPC

- **WHEN** 调用方上下文包含 trace-id `0123456789abcdef0123456789abcdef` 并触发 gRPC 查询
- **THEN** 发往 c4auth 的 gRPC metadata 包含键 `trace-id` 且值等于该 trace-id

#### Scenario: gRPC 报告未认证

- **WHEN** gRPC `has_perms` 返回 Unauthenticated 状态码错误
- **THEN** 返回 `UnauthorizedError`，`Message` 为“认证失败”


### Requirement: 依赖异常分类与原因压扁

Redis 或 gRPC 调用发生超时或上下文截止时 MUST 返回
`DependencyTimeoutError`（`Message` 固定为“依赖服务繁忙，请稍后重试”）；
其他依赖调用失败 MUST 返回 `DependencyError`（`Message` 固定为“依赖服务暂不可用”）。
错误 `Cause` 由原始原因压扁为字符串写入，不得保留底层错误链，也不得直接当作 401 或 403。

#### Scenario: Redis 超时返回依赖超时错误

- **WHEN** Redis 查询因超时而失败
- **THEN** 返回 `DependencyTimeoutError`，`Message` 为“依赖服务繁忙，请稍后重试”

#### Scenario: gRPC 不可用返回依赖错误

- **WHEN** gRPC 查询因连接拒绝或非超时网络故障失败
- **THEN** 返回 `DependencyError`，`Message` 为“依赖服务暂不可用”，`Cause` 非空且无 `Unwrap` 链

#### Scenario: 依赖错误不外泄 secret_key

- **WHEN** 底层错误字符串中包含带 secret_key 的 Redis key 或请求凭证
- **THEN** 返回的 `Cause` 中完整 secret_key 被剔除或替换为掩码


### Requirement: 本地缓存只读约束

权限检测过程 MUST 对 Redis 中的权限与用户缓存只读不写，不执行新增、修改、删除或设置过期时间操作。缓存的新增与刷新由外部认证服务负责。

#### Scenario: 多次鉴权后缓存内容不变

- **WHEN** 针对同一 secret_key 执行多次包含缓存未命中的权限检测
- **THEN** 本服务未向 Redis 发出任何写命令，缓存键与过期状态保持不变


### Requirement: HTTP Bearer 凭证解析与鉴权顺序

对挂载了权限检测的 HTTP 接口，系统 SHALL 解析请求头 `Authorization` 中的
`Bearer <secret_key>` 凭证（`Bearer` 方案名大小写不敏感，token 非空且不含空白字符）。
缺失或格式不合法时 MUST 直接返回 HTTP 401 `UnauthorizedError`，不调用权限检测、
Redis 或 gRPC。权限校验 MUST 在请求体参数校验和业务处理之前执行。

#### Scenario: 缺失或格式错误的 Authorization 头

- **WHEN** 请求未携带 `Authorization` 头，或为 `Basic abc`、纯 `Bearer`、token 含空白的格式
- **THEN** 返回 HTTP 401 `{"status": "UnauthorizedError", ...}`，且不触发 Redis 或 gRPC 查询

#### Scenario: 小写 bearer 前缀正常识别

- **WHEN** 请求头为 `Authorization: bearer <有效secret_key>` 且权限满足
- **THEN** 凭证被正常提取并进入权限判定

#### Scenario: 未通过鉴权优先于参数校验

- **WHEN** 向受保护接口提交参数不合法甚至非 JSON 的请求体，但未携带有效凭证
- **THEN** 返回 HTTP 401 `UnauthorizedError` 而不是 422，且不执行参数校验与业务逻辑
