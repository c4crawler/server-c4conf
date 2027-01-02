# Spec Delta

## MODIFIED Requirements

### Requirement: 全量更新配置接口

系统 SHALL 提供 `POST /api/conf/update_conf` 接口，接收 JSON 请求体（`main_key`、
`conf`）。该接口 MUST 通过权限检测且同时要求具备 `c4conf.add_conf` 与
`c4conf.change_conf` 权限，通过后执行全量替换。成功返回 HTTP 200，响应体为
`conf` JSON 对象本身，不额外包裹 `id`、`main_key` 或时间戳字段；未认证或权限不足时
MUST 返回 401 或 403 且不执行写入。

#### Scenario: 成功创建并返回配置对象

- **WHEN** 向 `/api/conf/update_conf` 提交 `{"main_key": "sys", "conf": {"a": 1}}`
- **THEN** 返回 200 且响应体 JSON 为 `{"a": 1}`

#### Scenario: 同时具备两项权限时写入成功

- **WHEN** 请求携带有效的 `Authorization: Bearer <secret_key>` 且用户具备 `add_conf` 与 `change_conf`，提交合法配置
- **THEN** 鉴权通过并执行替换，返回 200 与 `conf` JSON 对象

#### Scenario: 仅具备其中一项权限被拒绝

- **WHEN** 用户仅有 `c4conf.add_conf` 或仅有 `c4conf.change_conf`，其余条件合法
- **THEN** 返回 403 `ForbiddenError`，响应 `message` 为“用户无此接口权限”，原有配置不被修改

### Requirement: 查询配置接口

系统 SHALL 提供 `POST /api/conf/get_conf` 接口，接收 `main_key` 查询配置。该接口
MUST 要求具备 `c4conf.view_conf` 权限。鉴权通过且业务成功时返回 HTTP 200 及该配置
的 `conf` JSON 对象本身；`main_key` 不存在时返回 404 `NotFoundError`。

#### Scenario: 成功读取配置

- **WHEN** 向 `/api/conf/get_conf` 提交已存在的 `main_key`
- **THEN** 返回 200，响应体为该 `main_key` 对应的 `conf` JSON 对象

#### Scenario: 读取不存在的配置

- **WHEN** 向 `/api/conf/get_conf` 提交不存在的 `main_key`
- **THEN** 返回 404，响应体 `status` 为 `NotFoundError`

#### Scenario: 无 view_conf 权限拒绝读取

- **WHEN** 请求携带有效 secret_key 但不具备 `c4conf.view_conf` 权限
- **THEN** 返回 403 `ForbiddenError`，不返回配置内容

### Requirement: 浅合并更新配置接口

系统 SHALL 提供 `POST /api/conf/patch_update_conf` 接口，接收 `main_key` 与作为
patch 的 `conf` JSON 对象。该接口 MUST 要求具备 `c4conf.change_conf` 权限（不要求
`c4conf.add_conf`），通过后执行顶层浅合并。成功返回 HTTP 200 及合并后的完整
`conf` JSON 对象；`main_key` 不存在返回 404，非对象 patch 返回 422。

#### Scenario: 成功浅合并返回合并结果

- **WHEN** 原配置为 `{"a": 1}`，向 `/api/conf/patch_update_conf` 提交 `{"main_key": ..., "conf": {"b": 2}}`
- **THEN** 返回 200 且响应体为 `{"a": 1, "b": 2}`

#### Scenario: 浅合并不存在的主键

- **WHEN** 对不存在的 `main_key` 调用 `/api/conf/patch_update_conf`
- **THEN** 返回 404 `NotFoundError`，且不创建新配置

#### Scenario: 仅有 change_conf 权限即可浅合并

- **WHEN** 用户具备 `c4conf.change_conf` 但不具备 `c4conf.add_conf`，提交合法 patch
- **THEN** 鉴权通过，返回 200 与合并后的 `conf` JSON 对象

#### Scenario: 无 change_conf 权限拒绝浅合并

- **WHEN** 用户不具备 `c4conf.change_conf` 权限
- **THEN** 返回 403 `ForbiddenError`，原配置保持不变

### Requirement: 按字段读取配置接口

系统 SHALL 提供 `POST /api/conf/get_conf_by_key` 接口，接收 `main_key` 与 `key`。
该接口 MUST 要求具备 `c4conf.view_conf` 权限。鉴权通过且成功时返回 HTTP 200 与
`{"value": value}`；`main_key` 或 `key` 不存在时返回 404 `NotFoundError`。

#### Scenario: 成功按字段读取

- **WHEN** 向 `/api/conf/get_conf_by_key` 提交存在的 `main_key` 和 `key`
- **THEN** 返回 200 与 `{"value": <该字段的 JSON 值>}`

#### Scenario: 字段不存在

- **WHEN** 请求读取目标配置中不存在的 `key`
- **THEN** 返回 404 `NotFoundError`

#### Scenario: 无 view_conf 权限拒绝按字段读取

- **WHEN** 用户不具备 `c4conf.view_conf` 权限而调用该接口
- **THEN** 返回 403 `ForbiddenError`，不返回字段值

### Requirement: 请求参数校验

所有业务接口 MUST 校验请求体为合法 JSON 且参数满足约束：`main_key` 为必填
非空白字符串且长度 1~64，`conf` 为必填 JSON 对象（不接受数组、标量或 null），
`key` 为必填非空白字符串且长度 1~128。任一校验失败 MUST 返回 HTTP 422 `ValidationError`，
不调用后续业务处理。参数校验仅在请求已通过鉴权后执行。

#### Scenario: main_key 为空或超长

- **WHEN** 请求中 `main_key` 为空字符串、纯空白或超过 64 个字符
- **THEN** 返回 422，响应 `status` 为 `ValidationError`

#### Scenario: 请求体不是合法 JSON 或 conf 非对象

- **WHEN** 请求体 JSON 语法错误或 `conf` 为数组、数字、字符串或 null
- **THEN** 返回 422 `ValidationError`

#### Scenario: key 为空或超长

- **WHEN** 调用 `get_conf_by_key` 时未传 `key`、传空白字符串或长度超过 128 字符
- **THEN** 返回 422 `ValidationError`

#### Scenario: 鉴权失败的非法请求优先返回 401

- **WHEN** 请求携带无效凭证或缺失凭证，且请求体同时不满足参数约束
- **THEN** 返回 401 `UnauthorizedError` 而非 422，且不执行参数校验

### Requirement: 健康检查接口

系统 SHALL 提供 `GET /health` 接口，返回 HTTP 200 与 JSON `{"status": "OK"}`。
该接口不参与权限检测，无需提供认证凭据。

#### Scenario: 调用健康检查

- **WHEN** 向 `/health` 发起 GET 请求
- **THEN** 返回 200，响应体 JSON 为 `{"status": "OK"}`

#### Scenario: 未携带凭证调用健康检查

- **WHEN** 请求不携带 `Authorization` 头向 `/health` 发起 GET 请求
- **THEN** 仍返回 200 与 `{"status": "OK"}`
