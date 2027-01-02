# main Specification

## Purpose

定义配置中心服务程序的启动装配与运行期生命周期行为，确保环境配置加载、依赖连通性检查、服务监听与信号驱动的优雅退出可靠且可预期。

## Requirements

### Requirement: 环境选择配置文件加载

程序启动时 SHALL 根据环境变量 `ENV` 加载对应环境的配置文件
`configs/<ENV>.yaml`。当 `ENV` 为空或对应配置文件不存在时，MUST 报错退出，
不得使用隐式默认环境启动。配置覆盖优先级遵循项目开发规范。

#### Scenario: ENV 未设置时启动失败

- **WHEN** 启动进程时环境变量 `ENV` 为空
- **THEN** 程序报错并非零退出，不启动 HTTP 监听

#### Scenario: 指定环境配置文件不存在

- **WHEN** 环境变量 `ENV` 为 `staging` 但 `configs/staging.yaml` 不存在
- **THEN** 程序加载配置失败并报错退出

#### Scenario: 正常加载对应环境配置

- **WHEN** `ENV=dev` 且 `configs/dev.yaml` 存在且关键配置完整
- **THEN** 程序以该文件及环境变量覆盖后的配置初始化运行参数

### Requirement: 关键配置启动校验

程序 MUST 在启动阶段校验关键配置合法性，包括 `http.port` 有效端口范围、数据库
host、port、db、username 等非空、`redis.addrs` 非空，以及 `c4auth.host` 非空、
`c4auth.port` 在合法端口范围、`c4auth.ca` 指向存在可读的 CA 证书文件。校验不通过
MUST 报错退出。

#### Scenario: 数据库关键配置缺失

- **WHEN** 生效配置中数据库 `host` 为空或 `http.port` 超出合法范围
- **THEN** 启动失败退出，并输出说明具体缺失或非法项的错误日志

#### Scenario: Redis 地址配置为空

- **WHEN** 生效配置中 `redis.addrs` 为空列表或未配置
- **THEN** 启动校验失败退出，日志指出 `redis` 配置非法且不打印密码

#### Scenario: c4auth 配置非法或 CA 文件不可读

- **WHEN** `c4auth.host` 为空、`c4auth.port` 超出 1~65535 或 `c4auth.ca` 文件不存在
- **THEN** 启动校验失败退出，并输出说明具体配置项的错误日志

### Requirement: 日志初始化

程序启动时 SHALL 按配置初始化结构化日志，支持 `text`/`json` 格式与配置的
级别过滤，统一输出到 stdout。

#### Scenario: 按配置初始化开发日志

- **WHEN** 配置中日志 `format` 为 `text`、`level` 为 `debug`
- **THEN** 运行期日志以 text 格式输出到 stdout 且 debug 及以上级别可见

### Requirement: 启动装配与依赖连通性检查

程序启动监听前 SHALL 完成数据库连接池初始化与连通性检查、Redis 客户端初始化与
ping 连通性检查以及 c4auth gRPC 连接（使用配置的 CA 进行 TLS 认证）的建立，随后
组装权限检测器、数据访问实现、业务 service、鉴权中间件与 HTTP 服务。数据库或
Redis 不可达、ping 超时时 MUST 报错退出，不得在关键依赖不可用的情况下进入服务状态。

#### Scenario: 数据库不可达时启动失败

- **WHEN** 配置的 PostgreSQL 地址无法连接或握手超时
- **THEN** 程序记录包含原因的错误日志并退出，不对外提供 HTTP 监听

#### Scenario: 依赖就绪后正常提供全部接口

- **WHEN** 配置合法且数据库可连通
- **THEN** HTTP 服务在配置的 `http.port` 上监听，四个 `/api/conf/*` 接口与 `/health` 均可访问

#### Scenario: Redis 不可达时启动失败

- **WHEN** 配置的 Redis 地址无法连接、认证失败或 ping 超时
- **THEN** 程序记录不含密码的错误原因并退出，不进入 HTTP 监听状态

#### Scenario: 启动后鉴权中间件对业务接口生效

- **WHEN** 程序正常启动且依赖均就绪，客户端不带凭证调用任一 `/api/conf/*` 接口
- **THEN** 服务返回 401 `UnauthorizedError`，表明鉴权链路已完成装配并生效

### Requirement: 信号驱动的优雅退出

程序运行期间 SHALL 监听 `SIGINT` 与 `SIGTERM` 信号。收到信号后 MUST 停止接收
新的 HTTP 连接，在限定超时时间内处理完在途请求，然后依次释放 gRPC 连接、Redis
客户端连接与数据库连接并退出。

#### Scenario: 收到 SIGTERM 优雅停机

- **WHEN** 服务正在运行且存在在途请求时收到 `SIGTERM`
- **THEN** 停止接收新连接，在途请求在超时窗口内完成后进程退出，数据库连接被关闭

#### Scenario: 收到 SIGINT 优雅停机

- **WHEN** 服务正在运行且收到 `SIGINT`（如本地 Ctrl+C）
- **THEN** 服务按优雅停机流程处理并退出

#### Scenario: 停机时释放 Redis 与 gRPC 资源

- **WHEN** 服务收到退出信号并完成 HTTP 优雅停机
- **THEN** 程序关闭 c4auth gRPC 连接与 Redis 客户端，释放全部外部依赖连接后退出
