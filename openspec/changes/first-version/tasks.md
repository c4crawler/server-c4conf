# Tasks

> 编码任务标记完成前，必须执行并通过代码格式化（gofmt）、lint（golangci-lint）与单元测试。

## 1. 工程初始化与公共基础

- [x] 1.1 初始化 `go.mod` 并引入已确认依赖（gin、sqlx、pgx/v5、viper、validator/v10），执行 `go mod tidy` 与 `go build ./...` 验证通过
- [x] 1.2 验证已有 `internal/platform/error` 包通过 `go test ./internal/platform/error/...` 与 `go test -race` 检查
- [x] 1.3 实现 `internal/platform/config` 配置结构体、默认值、viper 加载 `configs/<ENV>.yaml`、环境变量覆盖与关键配置校验；编写单测覆盖 `ENV` 为空、文件缺失、环境变量覆盖及端口/DB 配置缺失报错
- [x] 1.4 定义 `internal/conf/entity` 的 `Conf` 结构体（id、main_key、conf json、created_time、updated_time）与对外返回的 JSON 值类型约定，执行 `gofmt -l .` 无输出且 `go test ./...` 通过

## 2. conf repo 接口与 service

- [x] 2.1 在 `internal/conf/repo` 定义 `ConfRepo` 接口（update_conf、get_conf、patch_update_conf、get_conf_by_key），方法首参为 `ctx`、返回 `conf` JSON 对象或 `{"value": value}`，不依赖具体数据库库
- [x] 2.2 在 `internal/conf/service` 实现 `ConfService`（构造注入 `ConfRepo`），校验 `conf` 必须为 JSON 对象（非对象返回 `NewValidationError`），并透传/转换 `internal/platform/error` 常用错误且不保留 `%w` 错误链
- [x] 2.3 为 `ConfService` 编写 MockRepo 单元测试，覆盖 4 个方法正常返回、非对象 `conf` 拒绝、repo 返回 `NotFoundError`/`DependencyError` 透传及未知错误转换；执行 `go test -cover ./internal/conf/service/...` 验证覆盖率 ≥90%

## 3. postgres 数据访问实现

- [x] 3.1 在 `internal/conf/repo/impl/postgres` 实现 `ConfRepo` 及构造函数（sqlx 连接、pgx stdlib 驱动）；实现 `update_conf` 单条 upsert 与 `get_conf`，SQL 显式列字段且参数化、仅返回 `conf`，`sql.ErrNoRows` 映射 `NewNotFoundError`
- [x] 3.2 实现 `patch_update_conf`（单条 `UPDATE ... SET conf = conf || $2, updated_time = NOW() ... RETURNING conf`）与 `get_conf_by_key`（区分 key 不存在与 JSON null，返回 `{"value": value}`）；统一将超时错误映射 `NewDependencyTimeoutError`、其余 DB 异常映射 `NewDependencyError`（`Cause` 压扁为字符串并带上下文）
- [x] 3.3 编写真实库集成测试：读取 `configs/dev.yaml` 连接参数，会话级创建 `test_c4conf` 库并按 DDL 建表、结束删库，每个用例事务回滚且不开启 `t.Parallel()`；覆盖替换删旧 key 与时间戳保留刷新、patch 嵌套整体替换/null 保留/不自动创建/并发不丢字段、key 为 null 与不存在区分、`NotFoundError` 及 SQL 注入串参数化测试；运行 `go test ./internal/conf/repo/impl/postgres/...` 通过

## 4. HTTP 接口与传输服务

- [x] 4.1 在 `internal/conf/handler` 定义请求 DTO（`main_key` 1~64 非空白、`conf` 必填 JSON 对象、`key` 非空）并用 validator 校验，实现 `POST /api/conf/update_conf`、`get_conf`、`patch_update_conf`、`get_conf_by_key` 四个 handler（只校验参数、调 service、组装 200 响应 `conf` 对象本身或 `{"value": value}`，失败交统一错误处理）
- [x] 4.2 在 `internal/transport/http` 实现 gin 引擎与中间件：`X-Trace-Id` 校验复用或生成 32 位小写 hex 并在响应头返回且写入 ctx、slog 访问日志（trace_id、耗时、协议版本、method、path、status）、panic recovery 返回 500 `NewInternalError`；实现 `*platform/error` 按 `Type` 到 9 种状态码的映射与 `{"status": Type.String(), "message": Message}` 响应（不含 `Cause`）及未知错误兜底 500，注册 `GET /health` 返回 `{"status": "OK"}` 并支持优雅关闭
- [x] 4.3 使用 `httptest` 与 MockService 编写 HTTP 测试，覆盖 4 接口正常响应体、各类非法参数与坏 JSON 返回 422 且不调用 service、`NotFoundError` 映射 404、9 种错误状态码映射、响应不含 `Cause`、合法/非法 `X-Trace-Id` 复用与生成、访问日志字段及 panic 恢复返回“系统异常”；运行 `go test -race ./internal/conf/handler/... ./internal/transport/http/...` 通过

## 5. main 装配与端到端验收

- [x] 5.1 在 `cmd/c4conf/main.go` 实现手工组装：按 `ENV` 加载配置并校验 → 按 format/level 初始化 stdout slog → 建立 sqlx `pgx` 连接池并带超时 ping 校验 → 组装 repo/service/handler/server → 启动 HTTP 监听并捕获 `SIGINT`/`SIGTERM` 超时优雅停机并关闭 DB；执行 `go build -o bin/c4conf cmd/c4conf/main.go` 验证编译通过
- [x] 5.2 编写或执行启动行为验证脚本（可重复清理）：断言 `ENV` 为空、`ENV` 指向不存在配置文件、关键配置缺失或 DB 不可达时进程非零退出且不监听端口；断言正常启动后 `/health` 与 4 个 `/api/conf/*` 接口（含 create → patch → get → get_by_key → 404/422）真实跑通且响应头含 `X-Trace-Id`，发送 `SIGTERM` 后进程正常退出
- [x] 5.3 全量质量门禁检查：确认 `gofmt -l .` 输出为空、`golangci-lint run ./...` 无告警、`go test -race ./...` 全部通过，并检查 handler 不直接依赖数据库包、无裸 `fmt.Println` 与硬编码密码日志
