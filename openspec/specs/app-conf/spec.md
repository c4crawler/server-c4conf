# app-conf Specification

## Purpose

定义通用配置存取核心业务的输入输出与业务约束，向调用方提供配置全量替换、查询、浅合并更新和按字段读取能力，并统一业务层错误与校验口径。

## Requirements

### Requirement: 全量替换配置业务操作

系统 SHALL 提供按 `main_key` 全量替换配置的业务操作：配置存在时整体替换其
`conf` JSON 对象，不存在时创建。返回结果为最终的 `conf` JSON 对象本身。

#### Scenario: 替换已有配置

- **WHEN** 对已存在的 `main_key` 提交新的 `conf` JSON 对象
- **THEN** 返回新的 `conf` JSON 对象，后续查询读取到的新值与提交内容一致

#### Scenario: 拒绝非 JSON 对象的配置内容

- **WHEN** 提交数组、字符串、数字或 null 作为 `conf`
- **THEN** 操作失败并返回 `ValidationError`，不修改原有配置

### Requirement: 查询完整配置业务操作

系统 SHALL 提供按 `main_key` 查询配置的业务操作，成功时返回存储的 `conf`
JSON 对象本身；`main_key` 不存在时返回 `NotFoundError`。

#### Scenario: 查询存在的配置

- **WHEN** 使用已存在的 `main_key` 查询配置
- **THEN** 返回该配置对应的 `conf` JSON 对象

#### Scenario: 查询不存在的配置

- **WHEN** 使用不存在的 `main_key` 查询配置
- **THEN** 返回 `NotFoundError`

### Requirement: 浅合并更新配置业务操作

系统 SHALL 提供按 `main_key` 对 `conf` 做顶层浅合并更新的业务操作，返回合并后
的完整 `conf` JSON 对象。`main_key` 不存在时 MUST 返回 `NotFoundError`，
不得自动创建。非 JSON 对象的 `conf` MUST 返回 `ValidationError`。

#### Scenario: 浅合并覆盖与新增顶层字段

- **WHEN** 原配置为 `{"a": 1, "b": {"x": 1}}`，提交 patch `{"b": {"y": 2}, "c": 3}`
- **THEN** 返回 `{"a": 1, "b": {"y": 2}, "c": 3}`，其中 `b` 被整体替换而非递归合并

#### Scenario: 浅合并不自动创建不存在的配置

- **WHEN** 对不存在的 `main_key` 提交浅合并更新
- **THEN** 返回 `NotFoundError`，且系统中仍未创建该 `main_key`

#### Scenario: 浅合并拒绝非对象内容

- **WHEN** 对浅合并更新提交非 JSON 对象的 `conf`
- **THEN** 返回 `ValidationError`，原配置保持不变

### Requirement: 按字段读取配置值业务操作

系统 SHALL 提供按 `main_key` 与 `key` 读取单个顶层字段值的业务操作，成功时
返回 `{"value": value}` 结构，其中 `value` 为该字段对应的原始 JSON 值（包括
JSON null、对象、数组或标量）。

#### Scenario: 读取存在的字段值

- **WHEN** `main_key` 存在且其 `conf` 包含字段 `"timeout": 30`，请求读取 `key` 为 `"timeout"`
- **THEN** 返回 `{"value": 30}`

#### Scenario: 读取值为 null 的字段

- **WHEN** 目标字段存在于 `conf` 中但值是 JSON null
- **THEN** 返回 `{"value": null}` 而不是 `NotFoundError`

#### Scenario: 配置或字段不存在

- **WHEN** `main_key` 不存在，或该 `main_key` 的 `conf` 中不包含指定 `key`
- **THEN** 返回 `NotFoundError`

### Requirement: 业务层错误对外转换

业务操作返回给接口层的错误 SHALL 属于统一常用错误类型（`ValidationError`、
`NotFoundError`、`DependencyError`、`DependencyTimeoutError` 等），
不得直接向接口层泄露未转换的数据库或第三方库原始错误。

#### Scenario: 底层异常被转换为统一错误

- **WHEN** 数据访问层返回未预期内部错误或存储依赖异常
- **THEN** 业务层返回统一常用错误类型，并保留仅供日志查看的 `Cause`
