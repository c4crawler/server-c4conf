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
  - sql数据库工具库：sqlx
  - 配置加载：viper
  - api参数检测： go-playground/validator/v10
- 依赖约束：不允许随意引入第三方库，新增依赖需与项目维护者确认
- 设计文档中的函数与结构只是伪代码仅供参考，落实到代码上时要严谨化，如：添加context参数、代码风格标准化、字符串常量化

### Decision: 明确auth应用的entity、repo、service

#### entity

##### 1. conf

1. id
2. main_key
3. conf(jsonb)
4. created_time
5. updated_time

#### repo

##### 1. ConfRepo

1. update_conf(main_key, conf) -> conf
2. get_conf(main_key) -> conf
3. patch_update_conf(main_key，conf) -> conf
4. get_conf_by_key(main_key, key)

#### service

- service函数中出现错误，要包装为`internal/platform/error`中的错误，以便接口层转换向调用方传递

##### 1. ConfService

1. update_conf: 直接使用`ConfRepo.update_conf`
2. get_conf: 直接使用`ConfRepo.get_conf`
3. patch_update_conf: 直接使用`ConfRepo.patch_update_conf`
4. get_conf_by_key: 直接使用`ConfRepo.get_conf_by_key`

### Decision: 明确conf应用的repo_impl具体实现

- sql表的ddl在`docs/sql/c4conf-ddl.sql`
- sqlx 相关操作逻辑只出现在`internal/auth/repo/impl/postgres`目录内
- 数据库操作出现异常要区分并包装为`DependencyError`或`DependencyTimeoutError`，返回给调用端

##### 1. ConfRepo

- update_conf(main_key, conf) -> conf
  - 根据main_key，create_or_update(一行SQL实现此功能) conf
  - 成功返回全部conf
- get_conf(main_key) -> conf
  - 根据main_key，成功返回全部conf；失败返回`NotFoundError`
- patch_update_conf(main_key，conf) -> conf
  - (待完善实现逻辑)
  - 成功返回全部conf
- get_conf_by_key(main_key, key)
  - 成功返回 {"value": value}；失败返回`NotFoundError`

### Decision: 实现http的4个接口，组织http服务

#### 实现http的4个接口

##### 1. update_conf

- 请求参数：main_key, conf
- 响应结果：conf
- 直接使用service层对应方法

##### 2. get_conf

- 请求参数：main_key
- 响应结果：conf
- 直接使用service层对应方法

##### 3. patch_update_conf

- 请求参数：main_key，conf
- 响应结果：conf
- 直接使用service层对应方法

##### 4. get_conf_by_key

- 请求参数：main_key, key
- 响应结果：{"key": value}
- 直接使用service层对应方法

#### 组织http服务

- slog日志记录trace-id、耗时、http协议版本、method、path、status
- 使用recovery中间件捕获panic，记录日志并返回统一内部错误响应
- 错误转换遵循项目开发规范
- 添加`/health`接口，GET，返回200与`{"status": "OK"}`

### Decision: 组织main函数

- `cmd/c4conf/main.go`：
  1. 加载配置：viper 读取配置文件（根据`ENV` 环境变量，若值为空则报错退出）
  2. 初始化 slog（按配置 format/level，输出 stdout）
  3. 组装依赖：postgres → repo → service → handler/server
  4. 启动 http 服务，监听 SIGINT/SIGTERM 优雅退出
- 组装逻辑保持简单直接（手工 wire，不引入依赖注入框架）

## Risks / Trade-offs

- repo_impl 测试依赖真实 postgres，CI 环境配置有成本
