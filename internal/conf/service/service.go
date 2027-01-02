// Package service 实现 conf 业务逻辑，仅依赖 entity 与 repo 接口。
package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/c4forge/server-c4conf/internal/conf/entity"
	"github.com/c4forge/server-c4conf/internal/conf/repo"
	errorpkg "github.com/c4forge/server-c4conf/internal/platform/error"
)

// ConfService 配置业务服务。
type ConfService struct {
	repo repo.ConfRepo
}

// NewConfService 创建 ConfService。
func NewConfService(r repo.ConfRepo) *ConfService {
	return &ConfService{repo: r}
}

// UpdateConf 全量替换或创建配置。
func (s *ConfService) UpdateConf(ctx context.Context, mainKey string, conf map[string]any) (map[string]any, error) {
	if err := validateConfInput(mainKey, conf); err != nil {
		return nil, err
	}
	res, err := s.repo.UpdateConf(ctx, mainKey, conf)
	return res, normalizeError(err, mainKey)
}

// GetConf 查询完整配置。
func (s *ConfService) GetConf(ctx context.Context, mainKey string) (map[string]any, error) {
	if err := validateMainKey(mainKey); err != nil {
		return nil, err
	}
	res, err := s.repo.GetConf(ctx, mainKey)
	return res, normalizeError(err, mainKey)
}

// PatchUpdateConf 浅合并更新配置。
func (s *ConfService) PatchUpdateConf(ctx context.Context, mainKey string, patch map[string]any) (map[string]any, error) {
	if err := validateConfInput(mainKey, patch); err != nil {
		return nil, err
	}
	res, err := s.repo.PatchUpdateConf(ctx, mainKey, patch)
	return res, normalizeError(err, mainKey)
}

// GetConfByKey 读取配置中的单个顶层字段值。
func (s *ConfService) GetConfByKey(ctx context.Context, mainKey, key string) (entity.KeyValue, error) {
	if err := validateMainKey(mainKey); err != nil {
		return entity.KeyValue{}, err
	}
	if strings.TrimSpace(key) == "" || utf8.RuneCountInString(key) > 128 {
		return entity.KeyValue{}, errorpkg.NewValidationError("key 长度须为 1~128 个非空白字符", "invalid key length or whitespace")
	}
	res, err := s.repo.GetConfByKey(ctx, mainKey, key)
	if err != nil {
		return entity.KeyValue{}, normalizeError(err, mainKey)
	}
	return res, nil
}

func validateMainKey(mainKey string) error {
	if strings.TrimSpace(mainKey) == "" || utf8.RuneCountInString(mainKey) > 64 {
		return errorpkg.NewValidationError("main_key 长度须为 1~64 个非空白字符", "invalid main_key length or whitespace")
	}
	return nil
}

func validateConfInput(mainKey string, conf map[string]any) error {
	if err := validateMainKey(mainKey); err != nil {
		return err
	}
	if conf == nil {
		return errorpkg.NewValidationError("conf 必填且必须为 JSON 对象", "nil conf object")
	}
	return nil
}

// normalizeError 透传平台常用错误；其他错误压扁为字符串写入 Cause 转为 InternalError。
func normalizeError(err error, mainKey string) error {
	if err == nil {
		return nil
	}
	var appErr *errorpkg.Error
	if errors.As(err, &appErr) {
		return appErr
	}
	return errorpkg.NewInternalError(fmt.Sprintf("main_key=%s 操作失败: %v", mainKey, err.Error()))
}
