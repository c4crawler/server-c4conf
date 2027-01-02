# project-rules Specification

## Purpose

约定本项目在代码分层、错误传递、数据库访问、配置与日志、单元测试方面必须遵守的工程约束，保证当前及后续版本实现风格一致、错误对外口径安全可控。

## Requirements

### Requirement: 分层与依赖方向约束

业务代码的数据结构、数据访问接口与业务逻辑 SHALL 保持单向分层依赖，
禁止接口处理层直接访问数据库，禁止跨层调用与循环依赖。
数据访问实现 SHALL 与业务逻辑解耦，通过接口注入。

#### Scenario: 检查接口层依赖范围

- **WHEN** 审查接口处理代码的导入与调用关系
- **THEN** 仅依赖业务 service 接口及传输层自身模型，不直接导入或执行数据库操作

#### Scenario: 检查业务代码与数据库实现的隔离

- **WHEN** 审查业务 entity、repo 接口与 service 代码
- **THEN** 不耦合 Web 框架或具体数据库客户端类型，数据库访问细节只出现在数据访问实现目录内

### Requirement: 统一错误表达与原因压扁

业务与依赖错误 SHALL 转换为本项目统一常用错误类型之一，并携带对外可读的
`Message` 与仅供日志排查的 `Cause`。底层库或数据库错误原因 MUST 压扁为字符串
写入 `Cause`，不保留底层错误链，且 `Cause` MUST NOT 返回给外部调用方。

#### Scenario: 内部依赖错误不泄露内部细节

- **WHEN** 下游依赖返回包含连接串或内部地址的错误
- **THEN** 系统生成对应常用错误，`Message` 为固定对外提示，原始错误字符串只写入 `Cause`

#### Scenario: 内部未知异常对外口径固定

- **WHEN** 系统发生未预期的内部错误或 panic
- **THEN** 对外返回 `InternalError` 且 `Message` 固定为“系统异常”，具体原因仅记录在日志中

### Requirement: SQL 安全与字段显式约束

关系数据库访问 MUST 使用参数化查询，禁止拼接用户输入，禁止 `SELECT *`，
所有查询 MUST 显式列出所需字段。

#### Scenario: 用户输入进入查询条件

- **WHEN** 使用包含引号或 SQL 片段的 `main_key` 执行查询
- **THEN** 系统将其作为普通参数值处理，不改变 SQL 语句结构

### Requirement: 配置外置与优先级

配置 MUST 按环境存放于配置文件并通过环境变量 `ENV` 选择；取值优先级 SHALL
为命令行参数 > 环境变量 > 配置文件 > 默认值。服务启动时 MUST 一次性加载并校验
关键配置，缺失或非法时直接启动失败。

#### Scenario: 环境变量覆盖配置文件

- **WHEN** 配置文件中 `http.port` 为 30031，同时环境变量设置了不同的端口值
- **THEN** 运行时采用环境变量指定的端口

#### Scenario: 关键配置缺失时拒绝启动

- **WHEN** 生效配置缺少数据库地址或端口等关键项
- **THEN** 启动校验失败并退出，不进入监听服务阶段

### Requirement: 结构化日志与脱敏

系统日志 SHALL 使用结构化日志输出到 stdout，支持 `text` 与 `json` 两种格式及
级别配置。请求相关日志 MUST 携带 `trace_id`，错误日志 MUST 包含错误原因与关键
上下文，MUST NOT 打印密码等敏感信息，禁止使用裸 `fmt.Println`。

#### Scenario: 按环境配置输出 JSON 日志

- **WHEN** 配置的日志格式为 `json`、级别为 `info` 时处理一次请求
- **THEN** stdout 输出 JSON 格式日志，包含 `trace_id` 与请求耗时等信息，且不包含密码字段

### Requirement: 单元测试质量与隔离要求

单元测试 SHALL 相互独立、覆盖正常与错误边界路径。service 业务逻辑测试 SHALL
通过 Mock 数据访问接口覆盖分支，覆盖率 MUST 达到 90% 以上。数据访问实现测试
MUST 在真实数据库上验证，禁止 Mock 数据库行为，且各用例数据相互隔离、不并行执行。

#### Scenario: service 测试覆盖与覆盖率检查

- **WHEN** 运行 service 层单元测试并统计覆盖率
- **THEN** 测试不依赖真实数据库，正常与错误分支均被覆盖且覆盖率不低于 90%
