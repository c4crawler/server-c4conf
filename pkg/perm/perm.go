// Package perm 提供可跨项目复用的 secret_key 认证与权限检测能力。
// 本包依赖公开包 pkg/c4authclient（窄接口 HasPermsClient）与 pkg/error，不依赖本项目任何 internal 包。
package perm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc/metadata"

	"github.com/c4forge/server-c4conf/pkg/c4authclient"
	errorpkg "github.com/c4forge/server-c4conf/pkg/error"
)

const (
	// DefaultPermSetKeyPrefix 默认权限集合 key 前缀，完整键为前缀加 secret_key。
	DefaultPermSetKeyPrefix = "c4auth:sk2perms:"
	// DefaultUserInfoKey 默认用户状态 hash 键名。
	DefaultUserInfoKey = "c4auth:sk2user-info"
	// DefaultRPCTimeout 单次权限查询外层超时时间。
	DefaultRPCTimeout = 3 * time.Second

	traceMetadataKey = "trace-id"

	msgAuthFailed   = "认证失败"
	msgNoPermission = "用户无此接口权限"
	maskReplacement = "***"
)

// Option 配置 Checker 的可选参数。
type Option func(*Checker)

// WithPermSetKeyPrefix 自定义权限集合 key 前缀。
func WithPermSetKeyPrefix(prefix string) Option {
	return func(c *Checker) {
		if strings.TrimSpace(prefix) != "" {
			c.permSetKeyPrefix = prefix
		}
	}
}

// WithUserInfoKey 自定义用户信息 hash 键名。
func WithUserInfoKey(key string) Option {
	return func(c *Checker) {
		if strings.TrimSpace(key) != "" {
			c.userInfoKey = key
		}
	}
}

// WithRPCTimeout 自定义权限查询外层超时时间（须为正数）。
func WithRPCTimeout(timeout time.Duration) Option {
	return func(c *Checker) {
		if timeout > 0 {
			c.rpcTimeout = timeout
		}
	}
}

// cacheStore 抽象本包用到的 Redis 只读命令，便于单元测试替换为内存 Mock。
type cacheStore interface {
	isMembers(ctx context.Context, key string, members []string) ([]bool, error)
	getHashField(ctx context.Context, key, field string) (string, error)
}

// redisStore 基于 go-redis UniversalClient 的只读缓存实现。
type redisStore struct {
	rdb redis.UniversalClient
}

func (s *redisStore) isMembers(ctx context.Context, key string, members []string) ([]bool, error) {
	if s == nil || s.rdb == nil {
		return nil, errors.New("redis client is nil")
	}
	args := make([]any, 0, len(members))
	for _, m := range members {
		args = append(args, m)
	}
	return s.rdb.SMIsMember(ctx, key, args...).Result()
}

func (s *redisStore) getHashField(ctx context.Context, key, field string) (string, error) {
	if s == nil || s.rdb == nil {
		return "", errors.New("redis client is nil")
	}
	return s.rdb.HGet(ctx, key, field).Result()
}

// Checker 权限检测器。不拥有也不关闭调用方注入的客户端连接。
type Checker struct {
	store            cacheStore
	authClient       c4authclient.HasPermsClient
	permSetKeyPrefix string
	userInfoKey      string
	rpcTimeout       time.Duration
}

// NewChecker 创建权限检测器。authClient 仅需满足单方法 HasPermsClient 接口（通常传 *c4authclient.Client）。
// 注入的 Redis 与权限查询客户端生命周期由调用方管理。
func NewChecker(rdb redis.UniversalClient, authClient c4authclient.HasPermsClient, opts ...Option) *Checker {
	c := &Checker{
		store:            &redisStore{rdb: rdb},
		authClient:       authClient,
		permSetKeyPrefix: DefaultPermSetKeyPrefix,
		userInfoKey:      DefaultUserInfoKey,
		rpcTimeout:       DefaultRPCTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// WithTraceID 将 trace-id 写入上下文，供权限查询调用前写入 gRPC 出站 metadata 使用。
func WithTraceID(ctx context.Context, traceID string) context.Context {
	return context.WithValue(ctx, traceIDContextKey{}, traceID)
}

// CheckPerms 检查 secret_key 是否具备全部指定权限。
// 顺序：权限集合快速判断 -> 用户状态缓存校验 -> 权限查询客户端实时查询。
func (c *Checker) CheckPerms(ctx context.Context, secretKey string, perms ...string) error {
	traceID := traceIDFromContext(ctx)
	if strings.TrimSpace(secretKey) == "" {
		return errorpkg.NewUnauthorizedError(msgAuthFailed, formatCause("secret_key 为空", traceID, secretKey))
	}
	if len(perms) == 0 {
		return nil
	}

	// 第一跳：权限集合全部命中即放行（最常见路径仅一次 Redis 往返）
	hasAll, err := c.hasAllPermSet(ctx, secretKey, perms)
	if err != nil {
		return mapRedisError(err, traceID, secretKey, "查询权限集合失败")
	}
	if hasAll {
		return nil
	}

	// 第二跳：权限集合未全部命中，校验用户是否存在且 is_active 为 1
	isActive, err := c.checkUserActive(ctx, secretKey, traceID)
	if err != nil {
		return err
	}
	if !isActive {
		return errorpkg.NewUnauthorizedError(msgAuthFailed, formatCause("用户未激活或不可用", traceID, secretKey))
	}

	// 第三跳：调用权限查询接口获取最新权限判定
	return c.checkPermsByRemote(ctx, secretKey, perms, traceID)
}

func (c *Checker) hasAllPermSet(ctx context.Context, secretKey string, perms []string) (bool, error) {
	if c.store == nil {
		return false, errors.New("cache store is nil")
	}
	results, err := c.store.isMembers(ctx, c.permSetKeyPrefix+secretKey, perms)
	if err != nil {
		return false, err
	}
	if len(results) != len(perms) {
		return false, nil
	}
	for _, ok := range results {
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func (c *Checker) checkUserActive(ctx context.Context, secretKey, traceID string) (bool, error) {
	if c.store == nil {
		return false, mapRedisError(errors.New("cache store is nil"), traceID, secretKey, "查询用户缓存失败")
	}
	val, err := c.store.getHashField(ctx, c.userInfoKey, secretKey)
	if errors.Is(err, redis.Nil) {
		return false, errorpkg.NewUnauthorizedError(msgAuthFailed, formatCause("用户不存在", traceID, secretKey))
	}
	if err != nil {
		return false, mapRedisError(err, traceID, secretKey, "查询用户缓存失败")
	}

	// value 格式为 user_id|int(is_active)，按最后一个竖线分隔
	idx := strings.LastIndex(val, "|")
	if idx < 0 {
		return false, errorpkg.NewDependencyError(formatCause("用户缓存格式缺少分隔符: "+maskSecret(val, secretKey), traceID, secretKey))
	}
	if _, parseErr := strconv.ParseInt(strings.TrimSpace(val[:idx]), 10, 64); parseErr != nil {
		return false, errorpkg.NewDependencyError(formatCause("用户缓存 user_id 非法: "+parseErr.Error(), traceID, secretKey))
	}
	isActiveInt, parseErr := strconv.Atoi(strings.TrimSpace(val[idx+1:]))
	if parseErr != nil {
		return false, errorpkg.NewDependencyError(formatCause("用户缓存 is_active 非法: "+parseErr.Error(), traceID, secretKey))
	}
	return isActiveInt == 1, nil
}

func (c *Checker) checkPermsByRemote(ctx context.Context, secretKey string, perms []string, traceID string) error {
	if c.authClient == nil {
		return mapRedisError(errors.New("has_perms client is nil"), traceID, secretKey, "调用权限查询接口失败")
	}

	rpcCtx, cancel := context.WithTimeout(ctx, c.rpcTimeout)
	defer cancel()
	if traceID != "" {
		// 写入标准 outgoing metadata，gRPC 客户端发起调用时会自动透传给服务端
		rpcCtx = metadata.AppendToOutgoingContext(rpcCtx, traceMetadataKey, traceID)
	}

	hasPerms, reason, err := c.authClient.HasPerms(rpcCtx, secretKey, perms)
	if err != nil {
		// c4authclient 返回的已是压扁映射好的 pkg/error，直接透传保留其 Message/Cause
		var appErr *errorpkg.Error
		if errors.As(err, &appErr) {
			return appErr
		}
		return mapRedisError(err, traceID, secretKey, "调用权限查询接口失败")
	}

	if hasPerms {
		return nil
	}
	cause := maskSecret(reason, secretKey)
	if traceID != "" {
		if cause != "" {
			cause += "; "
		}
		cause += "trace_id=" + traceID
	}
	return errorpkg.NewForbiddenError(msgNoPermission, cause)
}

type traceIDContextKey struct{}

func traceIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(traceIDContextKey{}).(string); ok {
		return v
	}
	return ""
}

func maskSecret(text, secretKey string) string {
	if secretKey == "" {
		return text
	}
	return strings.ReplaceAll(text, secretKey, maskReplacement)
}

func formatCause(reason, traceID, secretKey string) string {
	safeReason := maskSecret(reason, secretKey)
	if traceID != "" {
		return fmt.Sprintf("%s (trace_id=%s)", safeReason, traceID)
	}
	return safeReason
}

func isTimeoutErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func mapRedisError(err error, traceID, secretKey, op string) error {
	cause := formatCause(op+": "+err.Error(), traceID, secretKey)
	if isTimeoutErr(err) {
		return errorpkg.NewDependencyTimeoutError(cause)
	}
	return errorpkg.NewDependencyError(cause)
}
