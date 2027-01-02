# secret-key缓存说明

- 设定c4auth:sk2user-info可信：通过c4admin人工管理用户，所有用户信息一定存在（若出现缓存异常，人工同步一次可恢复）
  - 普通服务可用此缓存判定用户是否存在、以及是否可用
- 设定c4auth:sk2perms不可信，如：新增了一些权限，但superuser的缓存中没有这些权限
  - 普通服务检测到用户没有这个权限时，可通过rpc请求获取真实的情况（同时缓存更新）
- 所以缓存不做主动过期

## 1. 用户信息

- `main_key`: c4auth:sk2user-info
- `category`: hash
- `hkey`: secret_key
- `value`: user_id|int(is_active)

## 2. 用户权限

- `main_key`: c4auth:sk2perms:{secret_key}
- `category`: set
- `value`: perms set
