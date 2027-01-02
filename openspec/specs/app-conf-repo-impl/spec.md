# app-conf-repo-impl Specification

## Purpose

定义配置数据访问接口在关系数据库上的持久化行为契约，确保全量替换、原子浅合并、字段读取、时间戳维护与存储异常映射在真实数据库上可靠可验证。

## Requirements

### Requirement: 数据持久化与唯一性

系统 SHALL 将配置持久化到 `c4conf_conf` 表，同一 `main_key` 在全表 MUST 唯一。
`main_key` 长度上限为 64，持久化保存 `conf` jsonb 数据以及创建、更新时间。

#### Scenario: 写入后可再次读取

- **WHEN** 成功写入某 `main_key` 的配置并在之后的独立操作中读取
- **THEN** 读取结果与写入的 `conf` JSON 对象一致

#### Scenario: 同一 main_key 不产生重复记录

- **WHEN** 对同一 `main_key` 连续执行多次全量替换写入
- **THEN** 表中该 `main_key` 的记录始终只有一行

### Requirement: 全量替换的时间戳维护

全量写入时，新建记录的 `created_time` 与 `updated_time` SHALL 初始化为当前时间；
覆盖已有记录时 MUST 保持原 `created_time` 不变，并刷新 `updated_time` 为当前时间，
同时将旧 `conf` 中已被删除的 key 一并移除。

#### Scenario: 替换语义删除旧字段并刷新更新时间

- **WHEN** 原配置为 `{"a": 1, "b": 2}`，全量替换为 `{"a": 9}`
- **THEN** 返回与存储的 `conf` 均为 `{"a": 9}`，`created_time` 不变且 `updated_time` 不早于原值

### Requirement: 原子浅合并语义

浅合并更新 MUST 在存储侧以单条原子更新完成，不得在应用层先读后写。合并遵循
jsonb 顶层拼接规则：patch 中的顶层 key 覆盖旧值、嵌套对象整体替换、值为 JSON
null 的 key 保留不删除。更新成功刷新 `updated_time` 且保留 `created_time`。

#### Scenario: 嵌套对象整体替换与 null 保留

- **WHEN** 原配置为 `{"obj": {"x": 1}, "keep": 1}`，提交 patch `{"obj": {"y": 2}, "keep": null}`
- **THEN** 返回合并结果 `{"obj": {"y": 2}, "keep": null}`

#### Scenario: 不存在的 main_key 不插入新行

- **WHEN** 对不存在的 `main_key` 执行浅合并更新
- **THEN** 返回 `NotFoundError`，且数据库中没有新增该 `main_key` 的记录

#### Scenario: 并发浅合并互不覆盖对方字段

- **WHEN** 两个客户端同时向同一 `main_key` 提交修改不同顶层字段的浅合并请求
- **THEN** 两个操作串行生效，最终配置同时包含两边修改后的顶层字段值

### Requirement: 单字段读取的存在性判定

按字段读取时，系统 SHALL 以字段是否存在于 `conf` 顶层为准判定存在性，而不是以
字段值是否为 null 判定。返回结构为 `{"value": value}`。

#### Scenario: 键不存在但配置存在

- **WHEN** 某 `main_key` 存在，但请求了其中不存在的 `key`
- **THEN** 返回 `NotFoundError`

#### Scenario: 键存在且值为复杂 JSON

- **WHEN** 目标 `key` 对应的值是一个嵌套 JSON 对象
- **THEN** 返回的 `{"value": value}` 中 `value` 完整保留该嵌套结构

### Requirement: 存储异常与未找到的区分

数据访问层 SHALL 区分业务上的“记录不存在”与存储系统故障：仅当记录或字段确实
不存在时返回 `NotFoundError`；连接失败、执行报错或超时等存储异常 MUST 分别
转换为 `DependencyError` 或 `DependencyTimeoutError`，原始原因压扁写入 `Cause`。

#### Scenario: 数据库不可达不误报未找到

- **WHEN** 数据库连接失败时调用查询配置操作
- **THEN** 返回 `DependencyError` 而非 `NotFoundError`，且 `Message` 为“依赖服务暂不可用”

#### Scenario: 查询超时报依赖超时错误

- **WHEN** 数据库操作因上下文截止或驱动超时而中断
- **THEN** 返回 `DependencyTimeoutError`，`Message` 为“依赖服务繁忙，请稍后重试”
