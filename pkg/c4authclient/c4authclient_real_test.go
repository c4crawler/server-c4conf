package c4authclient_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/c4forge/server-c4conf/pkg/c4authclient"
	errorpkg "github.com/c4forge/server-c4conf/pkg/error"
)

func TestRealC4AuthClientBothMethods(t *testing.T) {
	target := os.Getenv("C4AUTH_TEST_ADDR")
	if target == "" {
		target = "127.0.0.1:33002"
	}
	caPath := os.Getenv("C4AUTH_TEST_CA")
	if caPath == "" {
		caPath = "/data/ssl/ca.pem"
	}

	client, err := c4authclient.New(target, caPath, c4authclient.WithRPCTimeout(3*time.Second))
	if err != nil {
		t.Fatalf("创建真实 c4auth 客户端失败: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. 调用真实 has_perms（对随机不存在的 secret_key 返回 false 或 401 业务/认证错误，均证明 TLS+gRPC 往返成功）
	hasPerms, reason, err := client.HasPerms(ctx, "sk-c4authclient-test-unknown-999999", []string{"c4conf.view_conf"})
	if err != nil {
		if !errors.Is(err, errorpkg.ErrUnauthorized) {
			t.Fatalf("真实 has_perms 期望通过或返回 UnauthorizedError，实际: %v", err)
		}
		t.Logf("真实 has_perms 返回认证错误: %v", err)
	} else {
		if hasPerms {
			t.Fatal("未知 secret_key 不应返回 hasPerms=true")
		}
		t.Logf("真实 has_perms 返回: hasPerms=%v reason=%q", hasPerms, reason)
	}

	// 2. 调用真实 get_user_info（验证第二个接口封装可用；用户 3 存在与否都应有明确响应或 NotFound 常用错误，且服务健康不应报依赖错误）
	u, err := client.GetUserInfo(ctx, 3)
	if err != nil {
		var appErr *errorpkg.Error
		if !errors.As(err, &appErr) {
			t.Fatalf("GetUserInfo 错误应为 pkg/error 类型，实际: %v", err)
		}
		if errors.Is(err, errorpkg.ErrDependency) || errors.Is(err, errorpkg.ErrDependencyTimeout) {
			t.Fatalf("健康 c4auth 上 GetUserInfo 不应返回依赖错误: %v", err)
		}
		t.Logf("GetUserInfo 返回业务错误: type=%s message=%s", appErr.Type.String(), appErr.Message)
	} else {
		if u == nil || u.GetId() != 3 {
			t.Fatalf("GetUserInfo 返回结果异常: %+v", u)
		}
		t.Logf("GetUserInfo 返回用户: id=%d username=%s isActive=%v", u.GetId(), u.GetUsername(), u.GetIsActive())
	}

	if err := client.Close(); err != nil {
		t.Fatalf("关闭真实客户端失败: %v", err)
	}
}
