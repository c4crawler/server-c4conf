# go服务端开发规范

## 1. 总则

1. 简洁有序、可读优先、兼顾性能
2. 业务代码`entity、repo、service`不要耦合任何后端框架或数据库
3. 项目专注于业务，不要做运维层的活，如通用限流、证书维护等

## 2. 工程结构

- 常用目录与职责：
  - `cmd/<目标程序1>/`：程序入口，只做装配与启动
  - `internal/`：业务实现，不对外暴露
    - `<业务模块1>/`：依赖方向单向向下
      - `handler/`：http接口实现，按需添加版本目录
      - `server/`：grpc接口实现，按需添加版本目录
      - `worker/`：后台任务/异步处理
      - `service/`：业务逻辑、依赖entity与repo接口
      - `repo/`：数据访问接口、只依赖entity
        - `impl/`：数据访问的具体实现，service不依赖具体实现
      - `entity/`：业务数据结构
    - `platform/`：通用功能、不包含业务、也不依赖transport
      - `config/`：配置加载、初始化
    - `transport/`：传输层
      - `http/`：http服务创建、启动、优雅退出，中间件、异常转换等
      - `grpc/`：grpc服务创建、启动、优雅退出，拦截器、异常转换等
  - `pkg/`：可被外部复用的通用库，慎放（通用公共库统一放 `go-kit` 仓库 `github.com/c4crawler/go-kit`，不在业务项目内重复建设）
  - `proto/`：proto与生成代码存放处，按需添加版本目录
  - `configs/`：配置文件
  - `deployments/`：部署相关
  - `docs/`：文档
  - `bin/`：build生成的程序，不提交git

- 务必遵循上述代码布局
- `http/grpc接口、数据库`等用到的数据结构、及与`entity`转换的逻辑，都放在`http/grpc接口、数据库`相关代码内部
- 禁止跨层调用，如：`handler、server`只能调用`service`不直接访问数据库
- 禁止循环依赖，出现循环时抽出接口或下沉公共包
- 包名，要全小写、简短、不用复数
- 单个包聚焦一个职责；单一文件过大按职责拆分

### 常用三方库

  - postgres数据库工具库：sqlx + pgx
  - redis: go-redis
  - 配置加载：viper
  - api参数检测： go-playground/validator/v10
  - redis: go-redis

## 3. 代码风格

- 布尔变量用 `is`/`has`/`can` 等前缀
- 变量缩写词整体大小写一致：`userID`、`ServeHTTP`
- 代码必须通过`gofmt`格式化、`golangci-lint`检查
- 避免可修改全局变量
- 类型断言必须用 comma-ok 形式
- 函数组织顺序：类型定义 → 构造函数 → 导出方法 → 私有方法
- 单函数保持单一职责，过长时拆分
- `service`中复杂业务规则、分支判断，要添加说明注释
- 所有阻塞操作必须支持 `context.Context`：
  - ctx 作为第一个参数，命名为 `ctx`
  - 禁止把 ctx 存进结构体字段
- 锁的使用：
  - `Lock` 后立即 `defer Unlock`
  - 锁内不做 IO、不发 RPC、不调用外部回调

## 4. 错误处理

- 所有错误必须处理，禁止 `_` 静默丢弃
- 判断用 `errors.Is` / `errors.As`，不比较字符串
- `github.com/c4crawler/go-kit/apperr`提供的常用错误，用于业务使用及向调用方传递，这些错误可以很容易转换为`http、grpc`异常；增减要慎重
  - 代码中出现的依赖库错误，若不能处理，就需要压扁成字符串、包装为常用错误、向调用方传递；若可以处理，则记录处理日志
  - 错误2个字符串，`Message`是会传递给调用方的，`Cause`用于记录真实原因，2个值不要相同、相同时Cause可以为空
  - 当错误不是由请求方引起的（内部未知错误、依赖服务错误），错误信息不应直接传递时
    - 如：未知的panic，`Cause`要记录清晰，`Message`固定为“系统异常”
    - 如：数据库连接失败，`Cause`要记录清晰，`Message`固定为“依赖服务暂不可用”
    - 如：数据库连接超时，`Cause`要记录清晰，`Message`固定为“依赖服务繁忙，请稍后重试”

### 常用错误

| 序号 | 常用错误               | http状态码 | grpc状态码          | 用途             |
| ---- | ---------------------- | ---------- | ------------------- | ---------------- |
| 1    | BusinessRuleError      | 400        | FAILED_PRECONDITION | 业务相关错误     |
| 2    | UnauthorizedError      | 401        | UNAUTHENTICATED     | 认证失败         |
| 3    | ForbiddenError         | 403        | PERMISSION_DENIED   | 没有权限         |
| 4    | NotFoundError          | 404        | NOT_FOUND           | 找不到xx         |
| 5    | ValidationError        | 422        | INVALID_ARGUMENT    | 请求参数校验失败 |
| 6    | RateLimitError         | 429        | RESOURCE_EXHAUSTED  | 限速             | 
| 7    | InternalError          | 500        | INTERNAL            | 服务端相关错误   |
| 8    | DependencyError        | 502        | UNAVAILABLE         | 依赖出现了错误   |
| 9    | DependencyTimeoutError | 504        | DEADLINE_EXCEEDED   | 依赖出现了超时   |


## 5. http与grpc服务

- 分页必须有默认值与上限
- 认证鉴权在中间件统一处理
- trace-id使用标准的16字节随机值，32位小写hex

### http

- 通常使用`post` + `json`的方式通讯，而非全部 REST 风格；按需使用其它method与form-data
- 路径名要体现功能、动作，如：`/auth/login`
- 若有版本，版本放在路径中
- 若请求头X-Trace-Id中有合法的trace-id，则复用；若没有或不合法，则生成；并在响应中返回最终使用的trace-id
- handler 只做三件事：校验请求参数 → 调 service → 组装响应
- 成功时，状态码统一为`200`，结构根据业务结构来
- 失败时，状态码为`4xx`或`5xx`，当异常属于客户端造成的时状态码`4xx`，当异常由服务端（包含依赖服务）造成时`5xx`
- 失败时的统一数据结构，如：`{"status": "ForbiddenError", "message": "用户无此接口权限"}`

### grpc

- 若请求的metadata中有合法的trace-id，则复用；若没有或不合法，则生成；并在响应metadata中返回最终使用的trace-id
- proto文件一个文件一个service

## 6. Worker

- worker必须`recover panic`并记录，防止进程崩溃
- worker也要优雅退出，收到信号 → 停止接单 → 等待存量完成 → 释放资源

## 7. 数据库

### sql数据库

- SQL 必须参数化，禁止字符串拼接用户输入
- 事务范围尽量小
- 禁止 `SELECT *`，明确列出字段
- 列表查询必须有索引支撑与分页，禁止全表扫描
- 可以使用一个django项目做边车，以便于`migration`的维护、表的快速搭建，本项目就不用考虑相关问题了

### redis

- 使用`UniversalClient`，因为开发时使用单一节点、但生产会配置哨兵+主从
- 多步操作、可以合并为一次pipeline执行时，要使用pipeline
- bpop列表时，要使用timeout+循环监听的方式，并select 信号 channel

## 8. 配置管理

- 配置与代码分离，按环境区分（dev / test / prod），值在环境变量`ENV`中设定
- 优先级：命令行参数 > 环境变量 > 配置文件 > 默认值
- 启动时一次性加载并校验，缺失关键配置直接失败退出
- 配置结构体集中定义，带默认值与合法性校验
- 需要热更新的配置走配置中心，读取加并发保护

## 9. 日志

- 禁止裸 `fmt.Println`
- 日志使用`log/slog`库，可选`text`或`json`2种格式stdout输出，通常开发时`text`、上生产`json`
- 级别约定：
  - Debug：开发调试细节
  - Info：关键业务节点、请求出入口
  - Warn：需要关注，但可能会自愈的异常
  - Error：需要人介入的失败
- 每条日志必须可定位，如：带 `trace_id`，全链路透传，或带模块名、关键业务id
- 错误日志必须包含 err与重要的上下文参数
- 禁止在循环内打高频日志，必要时采样
- 禁止打印密码、token、身份证号等敏感信息
- 日志输出到 stdout / 文件，由采集组件统一收集

## 10. 单元测试

- 测试相互独立：不依赖执行顺序、不共享外部状态
- 边界与错误路径必须覆盖，不只测 happy path
- 按需使用 go -race
- `repo/impl`的单元测试，不能Mock数据库的表现，要在真实的库上跑
  - sql相关的测试可以像django的单元测试那样
    - postgres库若是xxx、则在test_xxx上跑测试，生命周期由测试流程管理（会话开始创建库与表、结束时删除库）
    - 每个测试用事务回滚、相互隔离
  - dev.yaml的数据库就是用来单元测试的，有足够的权限
  - redis在单元测试时，可以使用db号10，这个库专门给单元测试用的，可以在需要时清库
  - `repo/impl`相关的单元测试，不开启`t.Parallel()`
- `service`业务逻辑可以包含Mock、如MockRepo，测试覆盖率要达到90%以上

## 11. 性能调优

- 先测量后优化：pprof 定位热点，禁止凭感觉优化
- 热路径上遵循：
  - 基本类型转字符串用 `strconv`，不用 `fmt`
  - 避免重复的 string ↔ []byte 转换
  - slice / map 初始化时预分配容量
- 大结构体传指针，避免值拷贝
- 高频小对象可考虑 `sync.Pool`，注意生命周期
- JSON 序列化是常见热点，必要时换高性能库
- 性能敏感改动必须附 benchmark 对比
