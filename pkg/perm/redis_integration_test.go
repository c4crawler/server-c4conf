package perm_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	errorpkg "github.com/c4forge/server-c4conf/pkg/error"
	"github.com/c4forge/server-c4conf/pkg/perm"
)

type stubHasPermsClient struct{}

func (stubHasPermsClient) HasPerms(context.Context, string, []string) (bool, string, error) {
	return false, "stub", nil
}

// readDevRedisAuth 从 configs/dev.yaml 的 redis 段读取连接地址与密码，不依赖 internal 包。
func readDevRedisAuth(t *testing.T) (string, string) {
	t.Helper()
	path := filepath.Join("..", "..", "configs", "dev.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 configs/dev.yaml 失败: %v", err)
	}
	inRedis := false
	addr := ""
	password := ""
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "redis:") {
			inRedis = true
			continue
		}
		if inRedis && len(line) > 0 && line[0] != ' ' && line[0] != '-' && line[0] != '\t' {
			break
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "- ") && addr == "" {
			addr = strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
		}
		if strings.HasPrefix(trimmed, "password:") {
			password = strings.TrimSpace(strings.TrimPrefix(trimmed, "password:"))
		}
	}
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	return addr, password
}

func TestRedisUniversalClientDB10Integration(t *testing.T) {
	addr, password := readDevRedisAuth(t)
	// 按开发规范：单元测试使用 Redis db 10 专用库，绝不触碰 db 0 业务缓存
	rdb := redis.NewClient(&redis.Options{Addr: addr, Password: password, DB: 10})
	defer func() {
		if err := rdb.Close(); err != nil {
			t.Errorf("关闭 Redis 客户端失败: %v", err)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("连接 Redis db 10 失败: %v", err)
	}

	suffix := strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "_")
	setPrefix := "test_unit_perm:sk2perms:" + suffix + ":"
	userHashKey := "test_unit_perm:sk2user-info:" + suffix

	permKey := setPrefix + "sk-active-1"
	inactivePermKey := setPrefix + "sk-inactive-2"

	rdb.SAdd(ctx, permKey, "p1", "p2")
	rdb.Expire(ctx, permKey, 120*time.Second)
	rdb.SAdd(ctx, inactivePermKey, "other-perm")
	rdb.HSet(ctx, userHashKey, "sk-active-1", "11|1", "sk-inactive-2", "22|0")
	t.Cleanup(func() {
		cleanCtx, cancelClean := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancelClean()
		rdb.Del(cleanCtx, permKey, inactivePermKey, userHashKey)
	})

	checker := perm.NewChecker(rdb, stubHasPermsClient{},
		perm.WithPermSetKeyPrefix(setPrefix),
		perm.WithUserInfoKey(userHashKey),
	)

	if err := checker.CheckPerms(ctx, "sk-active-1", "p1", "p2"); err != nil {
		t.Fatalf("Redis set 权限全命中应通过: %v", err)
	}
	err := checker.CheckPerms(ctx, "sk-active-1", "p1", "p-missing")
	if !errors.Is(err, errorpkg.ErrForbidden) {
		t.Fatalf("部分命中且权限查询 false 应返回 ForbiddenError，实际: %v", err)
	}
	err = checker.CheckPerms(ctx, "sk-inactive-2", "p1")
	if !errors.Is(err, errorpkg.ErrUnauthorized) {
		t.Fatalf("停用用户应返回 UnauthorizedError，实际: %v", err)
	}

	ttl, err := rdb.TTL(ctx, permKey).Result()
	if err != nil || ttl <= 0 || ttl > 120*time.Second {
		t.Fatalf("TTL 被权限检测修改: ttl=%v err=%v", ttl, err)
	}
	members, err := rdb.SMembers(ctx, permKey).Result()
	if err != nil || len(members) != 2 {
		t.Fatalf("集合成员被修改: %v err=%v", members, err)
	}
	val, err := rdb.HGet(ctx, userHashKey, "sk-active-1").Result()
	if err != nil || val != "11|1" {
		t.Fatalf("用户缓存 hash 被修改: val=%s err=%v", val, err)
	}

	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("权限检测后注入的 Redis 客户端不可再用（疑似被关闭）: %v", err)
	}
}
