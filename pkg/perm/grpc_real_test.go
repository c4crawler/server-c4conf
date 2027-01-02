package perm_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/c4forge/server-c4conf/pkg/c4authclient"
	errorpkg "github.com/c4forge/server-c4conf/pkg/error"
	"github.com/c4forge/server-c4conf/pkg/perm"
)

// TestRealC4AuthGRPCHasPerms 组合真实 c4authclient 与 perm，验证跨包真实权限查询与错误直通。
func TestRealC4AuthGRPCHasPerms(t *testing.T) {
	target := os.Getenv("C4AUTH_TEST_ADDR")
	if target == "" {
		target = "127.0.0.1:33002"
	}
	caPath := os.Getenv("C4AUTH_TEST_CA")
	if caPath == "" {
		caPath = "/data/ssl/ca.pem"
	}

	authClient, err := c4authclient.New(target, caPath, c4authclient.WithRPCTimeout(3*time.Second))
	if err != nil {
		t.Fatalf("创建 c4authclient 失败: %v", err)
	}
	defer func() {
		if cerr := authClient.Close(); cerr != nil {
			t.Errorf("关闭 c4auth 客户端失败: %v", cerr)
		}
	}()

	addr, password := readDevRedisAuth(t)
	rdb := redis.NewClient(&redis.Options{Addr: addr, Password: password, DB: 10})
	defer func() {
		if cerr := rdb.Close(); cerr != nil {
			t.Errorf("关闭测试 Redis 客户端失败: %v", cerr)
		}
	}()

	suffix := strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "_")
	userHashKey := "test_grpc_real:user-hash:" + suffix
	permSetPrefix := "test_grpc_real:sk2perms:" + suffix + ":"
	testSecretKey := "sk-grpc-real-test-nonexistent-" + suffix

	setupCtx, cancelSetup := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelSetup()
	rdb.HSet(setupCtx, userHashKey, testSecretKey, "999999|1")
	t.Cleanup(func() {
		cleanCtx, cancelClean := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancelClean()
		rdb.Del(cleanCtx, userHashKey)
	})

	checker := perm.NewChecker(rdb, authClient,
		perm.WithPermSetKeyPrefix(permSetPrefix),
		perm.WithUserInfoKey(userHashKey),
		perm.WithRPCTimeout(3*time.Second),
	)

	ctx := perm.WithTraceID(context.Background(), "0123456789abcdef0123456789abcdef")
	err = checker.CheckPerms(ctx, testSecretKey, "c4conf.view_conf")
	// 真实 c4auth 对未知 secret_key 返回 hasPerms=false 与 reason（如 USER_NOT_FOUND），perm 转为 ForbiddenError 且 reason 在 Cause
	if !errors.Is(err, errorpkg.ErrForbidden) && !errors.Is(err, errorpkg.ErrUnauthorized) {
		t.Fatalf("真实权限查询组合应返回 Forbidden/Unauthorized 类型，实际: %v", err)
	}
	var appErr *errorpkg.Error
	if errors.As(err, &appErr) && strings.Contains(appErr.Cause, "testSecretKey") {
		t.Fatalf("Cause 包含未脱敏内容: %s", appErr.Cause)
	}

	// 不可达 gRPC 端口验证底层错误分类与 perm 透传
	unreachableTarget := "127.0.0.1:1"
	if os.Getenv("C4AUTH_UNREACHABLE_TARGET") != "" {
		unreachableTarget = os.Getenv("C4AUTH_UNREACHABLE_TARGET")
	}
	badAuthClient, err := c4authclient.New(unreachableTarget, caPath, c4authclient.WithRPCTimeout(800*time.Millisecond))
	if err != nil {
		t.Fatalf("创建不可达 c4authclient 失败: %v", err)
	}
	defer func() {
		if cerr := badAuthClient.Close(); cerr != nil {
			t.Errorf("关闭不可达测试客户端失败: %v", cerr)
		}
	}()

	badChecker := perm.NewChecker(rdb, badAuthClient,
		perm.WithPermSetKeyPrefix(permSetPrefix),
		perm.WithUserInfoKey(userHashKey),
		perm.WithRPCTimeout(1*time.Second),
	)
	badErr := badChecker.CheckPerms(context.Background(), testSecretKey, "c4conf.view_conf")
	if !errors.Is(badErr, errorpkg.ErrDependency) && !errors.Is(badErr, errorpkg.ErrDependencyTimeout) {
		t.Fatalf("权限查询不可达时应透传依赖错误，实际: %v", badErr)
	}
}
