# Design

## Context

- 本项目尚未正式开始开发，仅有一些基础规范与设计文件
- c4admin项目（基于django，边车使用）负责本项目的数据表的各种维护

## Goals / Non-Goals

**Goals:**

同 proposal，不重复列出

**Non-Goals:**

- 不用写部署相关文档或配置
- 不用写接口文档
- 不用考虑数据表的管理与迁移（c4admin负责）

## Decisions

### Decision: 明确项目开发规范

- `docs/rules/go服务端开发规范.md`是核心规范文档，必须遵循
- 开发语言：golang
- 重要依赖库
  - Web框架：gin
  - postgres数据库工具库：sqlx + pgx
  - 配置加载：viper
  - api参数检测： go-playground/validator/v10
- 依赖约束：不允许随意引入第三方库，新增依赖需与项目维护者确认
  - 本次依赖：gin、sqlx、pgx（pgx/v5 stdlib 驱动）、viper、validator/v10
- 常用错误包已实现于`internal/platform/error`：
  - 提供`Error{Type, Message, Cause}`、`NewXxxError`构造函数与`ErrXxx`哨兵错误（支持`errors.Is`/`errors.As`，不提供`Unwrap`）
  - 错误压扁原则：底层库错误不通过`%w`保留错误链，直接压扁为字符串（`err.Error()`，附必要上下文）写入`Cause`，`Message`按规范固定或面向调用方；`Cause`只用于日志，不返回给客户端
  - HTTP 层用`errors.As`取`*Error`，按`Type`映射状态码
- 需实现`internal/platform/config`：集中定义配置结构体、默认值与启动校验
- 设计文档中的函数与结构只是伪代码仅供参考，落实到代码上时要严谨化，如：添加context参数、代码风格标准化、字符串常量化

### Decision: 明确conf应用的entity、repo、service

#### entity

##### 1. conf

1. id
2. main_key
3. conf(jsonb)
4. created_time
5. updated_time

entity 用于描述表结构映射；repo/service/http 对外仅返回`conf`字段的 JSON 对象（`get_conf_by_key`除外）。

#### repo

##### 1. ConfRepo

1. update_conf(main_key, conf) -> conf
2. get_conf(main_key) -> conf
3. patch_update_conf(main_key，conf) -> conf
4. get_conf_by_key(main_key, key)

#### service

- service函数中出现错误，要转换/包装为`internal/platform/error`中的错误（原因压扁进`Cause`），以便接口层转换向调用方传递

##### 1. ConfService

1. update_conf: 直接使用`ConfRepo.update_conf`
2. get_conf: 直接使用`ConfRepo.get_conf`
3. patch_update_conf: 直接使用`ConfRepo.patch_update_conf`
4. get_conf_by_key: 直接使用`ConfRepo.get_conf_by_key`

### Decision: 明确conf应用的repo_impl具体实现

- sql表的ddl在`docs/sql/c4conf-ddl.sql`
- 表名`c4conf_conf`，`main_key`有唯一约束，长度上限 64
- sqlx 相关操作逻辑只出现在`internal/conf/repo/impl/postgres`目录内
- 驱动使用`pgx/v5` stdlib（sqlx driver 名为`pgx`）；jsonb 入参显式序列化为`json.RawMessage`/`[]byte`传参
- 所有 SQL 显式列出字段，禁止`SELECT *`；repo/service 仅返回`conf`字段的 JSON 对象本身，不返回整行记录
- 入参`conf`统一为 JSON 对象；非 JSON 对象时由 service 校验并返回`NewValidationError`
- 数据库异常压扁为字符串写入`Cause`后包装：`context.DeadlineExceeded`或 pgx 超时错误用`NewDependencyTimeoutError`，其余用`NewDependencyError`（`Cause`记原始错误与`main_key`等上下文），不直接当作`NotFoundError`

##### 1. ConfRepo

- update_conf(main_key, conf) -> conf（conf JSON 对象）
  - 使用单条`INSERT ... ON CONFLICT (main_key) DO UPDATE`实现 create_or_update（替换式）
  - 插入时`created_time`、`updated_time`取`NOW()`；冲突更新时保留`created_time`，刷新`updated_time = NOW()`，并用`EXCLUDED.conf`整体替换`conf`
  - 通过`RETURNING conf`返回更新后的 conf JSON 对象
- get_conf(main_key) -> conf（conf JSON 对象）
  - 按`main_key`查询`conf`字段；`main_key`不存在（`sql.ErrNoRows`）返回`NewNotFoundError`
  - 成功返回 conf JSON 对象
- patch_update_conf(main_key, conf) -> conf（合并后的 conf JSON 对象）
  - 使用单条 SQL 原子完成顶层浅合并，避免读改写竞态：
    `UPDATE c4conf_conf SET conf = conf || $2, updated_time = NOW() WHERE main_key = $1 RETURNING conf`
  - 合并规则采用 PostgreSQL jsonb `||` 语义：
    - patch 中的顶层 key 覆盖旧值；同名嵌套对象整体替换，不做递归合并
    - patch 中值为 JSON `null` 的 key 保留该 key（值为 null），不删除 key
  - `main_key`不存在（`RETURNING`无行、`sql.ErrNoRows`）返回`NewNotFoundError`，不自动创建
  - 成功返回合并后的 conf JSON 对象
- get_conf_by_key(main_key, key) -> {"value": value}
  - 按`main_key`读取 conf，并判断`key`是否为顶层字段（需区分 key 不存在与值本身为 JSON null）
  - `main_key`不存在或 conf 中无此`key`时返回`NewNotFoundError`
  - 成功返回 `{"value": value}`（`value`为该 key 对应的原始 JSON 值）

### Decision: 实现http的4个接口，组织http服务

#### 实现http的4个接口

- 统一使用 `POST` + JSON 请求体，请求 DTO 与 entity 转换放在 handler 包内
- 公共参数校验（使用 validator）：
  - `main_key`：必填，非空白字符串，长度 1~64
  - `conf`：必填，且必须是 JSON 对象（非数组、非标量、非 null）
  - `key`：必填，非空白字符串，长度 1~128
  - 校验失败返回`NewValidationError`（422）
- 成功统一返回 200；响应直接为 `conf` 字段对应的 JSON 对象本身，不包裹 id、main_key 或时间戳

##### 1. update_conf

- 路径：`POST /api/conf/update_conf`
- 请求参数：main_key, conf
- 响应结果：conf（JSON 对象本身）
- 校验参数后调用 service 层 `update_conf`

##### 2. get_conf

- 路径：`POST /api/conf/get_conf`
- 请求参数：main_key
- 响应结果：conf（JSON 对象本身）
- 校验参数后调用 service 层 `get_conf`

##### 3. patch_update_conf

- 路径：`POST /api/conf/patch_update_conf`
- 请求参数：main_key，conf（作为浅合并 patch）
- 响应结果：合并后的 conf（JSON 对象本身）
- 校验参数后调用 service 层 `patch_update_conf`

##### 4. get_conf_by_key

- 路径：`POST /api/conf/get_conf_by_key`
- 请求参数：main_key, key
- 响应结果：{"value": value}
- 校验参数后调用 service 层 `get_conf_by_key`

#### 组织http服务

- 代码位于`internal/transport/http`，负责 gin 引擎创建、中间件挂载、启动与优雅退出
- trace-id 中间件：
  - 校验请求头`X-Trace-Id`是否为合法的 32 位小写 hex（16 字节），合法则复用，否则重新生成
  - 写入 ctx 并在响应头`X-Trace-Id`返回最终值
- slog 访问日志记录`trace_id`、耗时、http 协议版本、method、path、status
- 使用 recovery 中间件捕获 panic，记录带`Cause`的日志并返回统一内部错误响应（`NewInternalError`，`Message`为"系统异常"）
- 错误转换遵循项目开发规范：通过`errors.As`识别`internal/platform/error`的`*Error`，按`Type`映射状态码（400/401/403/404/422/429/500/502/504），输出`{"status": err.Type.String(), "message": err.Message}`；未识别错误按 500 `InternalError` 处理
- 添加`/health`接口，GET，返回200与`{"status": "OK"}`

### Decision: 组织main函数

- `cmd/c4conf/main.go`：
  1. 加载配置：viper 读取`configs/<ENV>.yaml`（`ENV`为空或配置文件不存在则报错退出），支持环境变量覆盖与关键配置校验（`http.port`、postgresql 各连接项）
  2. 初始化 slog（按配置 format/level，输出 stdout）
  3. 组装依赖：sqlx postgres 连接池（含连通性 ping 校验）→ repo → service → handler/http server
  4. 启动 http 服务，监听 SIGINT/SIGTERM，带超时优雅退出并关闭数据库连接
- 组装逻辑保持简单直接（手工 wire，不引入依赖注入框架）

## Risks / Trade-offs

- repo_impl 测试依赖真实 postgres，CI 环境配置有成本
  - 按开发规范使用`test_<db>`库（如`test_c4conf`），会话级建库建表、结束删库，单测内事务回滚且不开启`t.Parallel()`
- 顶层浅合并（`||`）不会递归合并嵌套对象；调用方更新嵌套字段时需传入该嵌套对象的完整新值
