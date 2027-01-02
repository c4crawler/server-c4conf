// Package repo 定义 conf 业务的数据访问接口，仅依赖 entity 与标准库。
package repo

import (
	"context"

	"github.com/c4forge/server-c4conf/internal/conf/entity"
)

// ConfRepo 配置数据访问接口。
// 所有方法返回的 conf 均为 JSON 对象本身；错误统一为 platform/error 常用错误。
type ConfRepo interface {
	// UpdateConf 按 mainKey 全量替换或创建配置，返回最终 conf JSON 对象。
	UpdateConf(ctx context.Context, mainKey string, conf map[string]any) (map[string]any, error)
	// GetConf 按 mainKey 查询配置，不存在返回 NotFoundError。
	GetConf(ctx context.Context, mainKey string) (map[string]any, error)
	// PatchUpdateConf 对 mainKey 做顶层浅合并，不存在返回 NotFoundError，不自动创建。
	PatchUpdateConf(ctx context.Context, mainKey string, patch map[string]any) (map[string]any, error)
	// GetConfByKey 返回 {"value": value}；mainKey 或 key 不存在返回 NotFoundError。
	GetConfByKey(ctx context.Context, mainKey, key string) (entity.KeyValue, error)
}
