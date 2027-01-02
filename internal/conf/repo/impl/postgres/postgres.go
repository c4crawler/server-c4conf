// Package postgres 基于 sqlx + pgx 实现 ConfRepo。
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"

	_ "github.com/jackc/pgx/v5/stdlib" // 注册 pgx stdlib 驱动，driver 名为 pgx

	"github.com/c4forge/server-c4conf/internal/conf/entity"
	errorpkg "github.com/c4forge/server-c4conf/internal/platform/error"
)

const (
	upsertSQL = `INSERT INTO c4conf_conf (main_key, conf, created_time, updated_time)
VALUES ($1, $2, NOW(), NOW())
ON CONFLICT (main_key) DO UPDATE
SET conf = EXCLUDED.conf, updated_time = NOW()
RETURNING conf`

	getConfSQL = `SELECT conf FROM c4conf_conf WHERE main_key = $1`

	patchSQL = `UPDATE c4conf_conf
SET conf = conf || $2, updated_time = NOW()
WHERE main_key = $1
RETURNING conf`

	getByKeySQL = `SELECT (conf ? $2) AS has_key, conf -> $2 AS value FROM c4conf_conf WHERE main_key = $1`
)

// Querier 抽象 *sqlx.DB 与 *sqlx.Tx 共有的单条查询能力，便于测试使用事务隔离。
type Querier interface {
	GetContext(ctx context.Context, dest any, query string, args ...any) error
}

// ConfRepo 基于 PostgreSQL 的 ConfRepo 实现。
type ConfRepo struct {
	q Querier
}

// NewConfRepo 创建 postgres ConfRepo，支持传入 *sqlx.DB 或 *sqlx.Tx。
func NewConfRepo(q Querier) *ConfRepo {
	return &ConfRepo{q: q}
}

// UpdateConf 全量替换或创建配置，返回最终 conf JSON 对象。
func (r *ConfRepo) UpdateConf(ctx context.Context, mainKey string, conf map[string]any) (map[string]any, error) {
	raw, err := marshalConf(conf)
	if err != nil {
		return nil, err
	}
	var outRaw []byte
	if err := r.q.GetContext(ctx, &outRaw, upsertSQL, mainKey, raw); err != nil {
		return nil, mapDBError(err, fmt.Sprintf("update_conf main_key=%s", mainKey))
	}
	return unmarshalConf(outRaw, mainKey)
}

// GetConf 查询完整配置，main_key 不存在返回 NotFoundError。
func (r *ConfRepo) GetConf(ctx context.Context, mainKey string) (map[string]any, error) {
	var outRaw []byte
	err := r.q.GetContext(ctx, &outRaw, getConfSQL, mainKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errorpkg.NewNotFoundError("配置不存在", fmt.Sprintf("main_key=%s not found", mainKey))
	}
	if err != nil {
		return nil, mapDBError(err, fmt.Sprintf("get_conf main_key=%s", mainKey))
	}
	return unmarshalConf(outRaw, mainKey)
}

// PatchUpdateConf 单条 SQL 原子完成顶层浅合并，main_key 不存在返回 NotFoundError。
func (r *ConfRepo) PatchUpdateConf(ctx context.Context, mainKey string, patch map[string]any) (map[string]any, error) {
	raw, err := marshalConf(patch)
	if err != nil {
		return nil, err
	}
	var outRaw []byte
	err = r.q.GetContext(ctx, &outRaw, patchSQL, mainKey, raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errorpkg.NewNotFoundError("配置不存在，无法执行浅合并更新", fmt.Sprintf("patch main_key=%s not found", mainKey))
	}
	if err != nil {
		return nil, mapDBError(err, fmt.Sprintf("patch_update_conf main_key=%s", mainKey))
	}
	return unmarshalConf(outRaw, mainKey)
}

// GetConfByKey 返回 {"value": value}，区分 key 不存在与值本身为 JSON null。
func (r *ConfRepo) GetConfByKey(ctx context.Context, mainKey, key string) (entity.KeyValue, error) {
	var row struct {
		HasKey bool           `db:"has_key"`
		Value  sql.NullString `db:"value"`
	}
	err := r.q.GetContext(ctx, &row, getByKeySQL, mainKey, key)
	if errors.Is(err, sql.ErrNoRows) {
		return entity.KeyValue{}, errorpkg.NewNotFoundError("配置不存在", fmt.Sprintf("main_key=%s not found", mainKey))
	}
	if err != nil {
		return entity.KeyValue{}, mapDBError(err, fmt.Sprintf("get_conf_by_key main_key=%s key=%s", mainKey, key))
	}
	if !row.HasKey {
		return entity.KeyValue{}, errorpkg.NewNotFoundError("配置字段不存在", fmt.Sprintf("main_key=%s key=%s not found", mainKey, key))
	}

	var value any
	if err := json.Unmarshal([]byte(row.Value.String), &value); err != nil {
		return entity.KeyValue{}, errorpkg.NewInternalError(fmt.Sprintf("解析 conf 字段值失败 main_key=%s key=%s: %v", mainKey, key, err))
	}
	return entity.KeyValue{Value: value}, nil
}

func marshalConf(conf map[string]any) (json.RawMessage, error) {
	raw, err := json.Marshal(conf)
	if err != nil {
		return nil, errorpkg.NewValidationError("conf 无法序列化为 JSON 对象", err.Error())
	}
	return json.RawMessage(raw), nil
}

func unmarshalConf(raw []byte, mainKey string) (map[string]any, error) {
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errorpkg.NewInternalError(fmt.Sprintf("解析数据库 conf 字段失败 main_key=%s: %v", mainKey, err))
	}
	return out, nil
}

// mapDBError 将底层数据库错误压扁为字符串写入 Cause，映射为常用依赖错误。
func mapDBError(err error, contextInfo string) error {
	cause := fmt.Sprintf("%s: %v", contextInfo, err)
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return errorpkg.NewDependencyTimeoutError(cause)
	}
	return errorpkg.NewDependencyError(cause)
}
