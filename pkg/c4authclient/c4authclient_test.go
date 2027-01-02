package c4authclient

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	auth "github.com/c4forge/server-c4auth/proto/auth"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	errorpkg "github.com/c4forge/server-c4conf/pkg/error"
)

type mockAuthRPC struct {
	hasPermsFn  func(ctx context.Context, in *auth.HasPermsReq) (*auth.HasPermsReply, error)
	getUserFn   func(ctx context.Context, in *auth.GetUserInfoReq) (*auth.UserInfo, error)
	gotHasReq   *auth.HasPermsReq
	gotUserReq  *auth.GetUserInfoReq
	sawDeadline bool
}

func (m *mockAuthRPC) HasPerms(ctx context.Context, in *auth.HasPermsReq, _ ...grpc.CallOption) (*auth.HasPermsReply, error) {
	m.gotHasReq = in
	_, m.sawDeadline = ctx.Deadline()
	return m.hasPermsFn(ctx, in)
}

func (m *mockAuthRPC) GetUserInfo(ctx context.Context, in *auth.GetUserInfoReq, _ ...grpc.CallOption) (*auth.UserInfo, error) {
	m.gotUserReq = in
	_, m.sawDeadline = ctx.Deadline()
	return m.getUserFn(ctx, in)
}

func TestHasPermsAndGetUserInfoSuccess(t *testing.T) {
	m := &mockAuthRPC{
		hasPermsFn: func(context.Context, *auth.HasPermsReq) (*auth.HasPermsReply, error) {
			return &auth.HasPermsReply{HasPerms: true, Reason: "", UserId: 7}, nil
		},
		getUserFn: func(_ context.Context, in *auth.GetUserInfoReq) (*auth.UserInfo, error) {
			return &auth.UserInfo{Id: in.UserId, Username: "bob", IsActive: true}, nil
		},
	}
	c := NewWithClient(m)
	if err := c.Close(); err != nil {
		t.Fatalf("NewWithClient 的 Close 应直接成功: %v", err)
	}

	ok, reason, err := c.HasPerms(context.Background(), "sk-1", []string{"p1", "p2"})
	if err != nil || !ok || reason != "" || len(m.gotHasReq.Perms) != 2 || m.gotHasReq.SecretKey != "sk-1" {
		t.Fatalf("HasPerms 正常调用结果不符: ok=%v reason=%s err=%v req=%+v", ok, reason, err, m.gotHasReq)
	}
	if !m.sawDeadline {
		t.Fatal("RPC 调用应带超时 deadline")
	}

	u, err := c.GetUserInfo(context.Background(), 42)
	if err != nil || u.GetId() != 42 || u.GetUsername() != "bob" || m.gotUserReq.UserId != 42 {
		t.Fatalf("GetUserInfo 正常调用不符: u=%+v err=%v", u, err)
	}
}

func TestRPCErrorMapping(t *testing.T) {
	const sk = "sk-secret-abcdef"

	cases := []struct {
		name    string
		err     error
		wantIs  error
		wantMsg string
	}{
		{"Unauthenticated", status.Error(codes.Unauthenticated, "bad creds"), errorpkg.ErrUnauthorized, "认证失败"},
		{"NotFound", status.Error(codes.NotFound, "no user"), errorpkg.ErrNotFound, "用户不存在"},
		{"gRPC DeadlineExceeded", status.Error(codes.DeadlineExceeded, "slow"), errorpkg.ErrDependencyTimeout, "依赖服务繁忙，请稍后重试"},
		{"context DeadlineExceeded", context.DeadlineExceeded, errorpkg.ErrDependencyTimeout, "依赖服务繁忙，请稍后重试"},
		{"Unavailable", status.Error(codes.Unavailable, "conn refused"), errorpkg.ErrDependency, "依赖服务暂不可用"},
		{"普通错误含secretKey", errors.New("rpc failed for " + sk), errorpkg.ErrDependency, "依赖服务暂不可用"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &mockAuthRPC{
				hasPermsFn: func(context.Context, *auth.HasPermsReq) (*auth.HasPermsReply, error) { return nil, tc.err },
				getUserFn:  func(context.Context, *auth.GetUserInfoReq) (*auth.UserInfo, error) { return nil, tc.err },
			}
			c := NewWithClient(m)
			_, _, err := c.HasPerms(context.Background(), sk, []string{"p"})
			assertError(t, err, tc.wantIs, tc.wantMsg)
			if strings.Contains(err.Error(), sk) || strings.Contains(err.(*errorpkg.Error).Cause, sk) {
				t.Fatalf("Cause 或错误串泄露了 secretKey: %v", err)
			}
			if errors.Unwrap(err) != nil {
				t.Fatal("错误不应有 Unwrap 链")
			}

			// 同一错误同样适用于 GetUserInfo（密码外无 secret 需掩码时 Cause 非空）
			_, gerr := c.GetUserInfo(context.Background(), 1)
			assertError(t, gerr, tc.wantIs, tc.wantMsg)
		})
	}
}

func TestTimeoutOptionAndNilClient(t *testing.T) {
	m := &mockAuthRPC{
		hasPermsFn: func(ctx context.Context, _ *auth.HasPermsReq) (*auth.HasPermsReply, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	c := NewWithClient(m, WithRPCTimeout(30*time.Millisecond))
	_, _, err := c.HasPerms(context.Background(), "sk", []string{"p"})
	assertError(t, err, errorpkg.ErrDependencyTimeout, "依赖服务繁忙，请稍后重试")

	// 非正 timeout 与 nil Option 不覆盖默认
	c2 := NewWithClient(m, WithRPCTimeout(0), WithRPCTimeout(-time.Second), nil)
	if c2.timeout != DefaultRPCTimeout {
		t.Fatalf("默认超时未保留: %v", c2.timeout)
	}

	// nil 客户端与 nil authClient 均返回依赖错误而不 panic
	var nilC *Client
	_, _, err = nilC.HasPerms(context.Background(), "sk", nil)
	assertError(t, err, errorpkg.ErrDependency, "依赖服务暂不可用")
	if _, gerr := nilC.GetUserInfo(context.Background(), 1); !errors.Is(gerr, errorpkg.ErrDependency) {
		t.Fatalf("nil Client GetUserInfo 应返回 DependencyError: %v", gerr)
	}
	if err := nilC.Close(); err != nil {
		t.Fatalf("nil Client Close 应无操作: %v", err)
	}
	cNilInner := NewWithClient(nil)
	if _, _, err := cNilInner.HasPerms(context.Background(), "sk", nil); !errors.Is(err, errorpkg.ErrDependency) {
		t.Fatal("nil 内部客户端应返回 DependencyError")
	}
	if _, err := cNilInner.GetUserInfo(context.Background(), 1); !errors.Is(err, errorpkg.ErrDependency) {
		t.Fatal("nil 内部客户端 GetUserInfo 应返回 DependencyError")
	}
}

func TestNewValidationAndClose(t *testing.T) {
	if _, err := New("", "/tmp/nonexistent-ca.pem"); err == nil {
		t.Fatal("空地址应报错")
	}
	if _, err := New("127.0.0.1:33002", ""); err == nil {
		t.Fatal("空 CA 路径应报错")
	}
	if _, err := New("127.0.0.1:33002", "/nonexistent/ca.pem"); err == nil {
		t.Fatal("不存在的 CA 文件应报错")
	}

	c, err := New("127.0.0.1:33002", "/data/ssl/ca.pem", WithRPCTimeout(2*time.Second))
	if err != nil {
		t.Fatalf("合法参数构造客户端失败: %v", err)
	}
	if c == nil || !c.ownsConn || c.timeout != 2*time.Second {
		t.Fatalf("构造结果字段不符: %+v", c)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("关闭连接失败: %v", err)
	}
}

func assertError(t *testing.T, err, target error, wantMsg string) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("期望错误 %v，实际 %v", target, err)
	}
	appErr, ok := err.(*errorpkg.Error)
	if !ok {
		t.Fatalf("应为 *pkg/error.Error，实际 %T", err)
	}
	if appErr.Message != wantMsg {
		t.Fatalf("Message 期望 %q 实际 %q", wantMsg, appErr.Message)
	}
}
