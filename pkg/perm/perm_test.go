package perm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc/metadata"

	errorpkg "github.com/c4forge/server-c4conf/pkg/error"
)

// 验证包外的最小实现：这里仅实现 HasPerms 一个方法即可满足 c4authclient.HasPermsClient 接口
type mockHasPermsClient struct {
	fn          func(ctx context.Context, secretKey string, perms []string) (bool, string, error)
	calls       int
	lastSecret  string
	lastPerms   []string
	lastMeta    metadata.MD
	hasDeadline bool
}

func (m *mockHasPermsClient) HasPerms(ctx context.Context, secretKey string, perms []string) (bool, string, error) {
	m.calls++
	m.lastSecret = secretKey
	m.lastPerms = perms
	m.lastMeta, _ = metadata.FromOutgoingContext(ctx)
	_, m.hasDeadline = ctx.Deadline()
	return m.fn(ctx, secretKey, perms)
}

type mockStore struct {
	isMembersFn func(ctx context.Context, key string, members []string) ([]bool, error)
	getHashFn   func(ctx context.Context, key, field string) (string, error)
	smisCalls   int
	hgetCalls   int
}

func (m *mockStore) isMembers(ctx context.Context, key string, members []string) ([]bool, error) {
	m.smisCalls++
	return m.isMembersFn(ctx, key, members)
}

func (m *mockStore) getHashField(ctx context.Context, key, field string) (string, error) {
	m.hgetCalls++
	return m.getHashFn(ctx, key, field)
}

func newMockChecker(ms *mockStore, pc *mockHasPermsClient, opts ...Option) *Checker {
	baseOpts := []Option{WithRPCTimeout(500 * time.Millisecond)}
	c := NewChecker(nil, pc, append(baseOpts, opts...)...)
	c.store = ms
	return c
}

func TestPermSetFastPath(t *testing.T) {
	ms := &mockStore{
		isMembersFn: func(_ context.Context, key string, members []string) ([]bool, error) {
			if key != "c4auth:sk2perms:sk-abc" || len(members) != 2 || members[0] != "c4conf.add_conf" || members[1] != "c4conf.change_conf" {
				t.Fatalf("权限集合查询参数不符: key=%s members=%v", key, members)
			}
			return []bool{true, true}, nil
		},
	}
	pc := &mockHasPermsClient{}
	c := newMockChecker(ms, pc)

	err := c.CheckPerms(context.Background(), "sk-abc", "c4conf.add_conf", "c4conf.change_conf")
	if err != nil {
		t.Fatalf("权限全命中应返回 nil，实际: %v", err)
	}
	if ms.hgetCalls != 0 || pc.calls != 0 {
		t.Fatalf("快速通道命中不应查用户缓存或调权限接口: hget=%d rpc=%d", ms.hgetCalls, pc.calls)
	}
}

func TestSingleMethodInterfaceAccepted(t *testing.T) {
	// 直接验证仅含 HasPerms 方法的客户端可构造检测器（NewChecker 参数即单方法接口类型）
	onlyOne := &onlyHasPermsStub{}
	checker := NewChecker(nil, onlyOne)
	_ = checker
}

type onlyHasPermsStub struct{}

func (onlyHasPermsStub) HasPerms(context.Context, string, []string) (bool, string, error) {
	return true, "", nil
}

func TestOptionsAndDefensiveBranches(t *testing.T) {
	ms := &mockStore{
		isMembersFn: func(_ context.Context, key string, _ []string) ([]bool, error) {
			if key != "custom:prefix:sk-x" {
				t.Fatalf("自定义前缀未生效: %s", key)
			}
			return []bool{true}, nil
		},
	}
	c := newMockChecker(ms, &mockHasPermsClient{}, WithPermSetKeyPrefix("custom:prefix:"), WithUserInfoKey("custom-user-key"))
	if err := c.CheckPerms(context.Background(), "sk-x", "p"); err != nil {
		t.Fatal(err)
	}

	msEmpty := &mockStore{}
	cEmpty := newMockChecker(msEmpty, &mockHasPermsClient{})
	if err := cEmpty.CheckPerms(context.Background(), "sk-x"); err != nil || msEmpty.smisCalls != 0 {
		t.Fatalf("空权限列表应直接通过且不查存储: err=%v calls=%d", err, msEmpty.smisCalls)
	}

	for _, sk := range []string{"", "   "} {
		err := cEmpty.CheckPerms(context.Background(), sk, "p")
		assertPkgErr(t, err, errorpkg.ErrUnauthorized, "认证失败")
		if msEmpty.smisCalls != 0 {
			t.Fatal("空 secretKey 不应查询 Redis")
		}
	}

	cNilStore := &Checker{rpcTimeout: time.Second}
	assertPkgErr(t, cNilStore.CheckPerms(context.Background(), "sk", "p"), errorpkg.ErrDependency, "依赖服务暂不可用")
	if _, err := cNilStore.checkUserActive(context.Background(), "sk", ""); err == nil {
		t.Fatal("store 为 nil 时 checkUserActive 应返回错误")
	}

	cNilRedis := NewChecker(nil, &mockHasPermsClient{})
	assertPkgErr(t, cNilRedis.CheckPerms(context.Background(), "sk", "p"), errorpkg.ErrDependency, "依赖服务暂不可用")
}

func TestUserCacheValidation(t *testing.T) {
	cases := []struct {
		name     string
		hashVal  string
		hashErr  error
		wantType error
		wantMsg  string
		wantRPC  bool
	}{
		{"用户不存在redisNil", "", redis.Nil, errorpkg.ErrUnauthorized, "认证失败", false},
		{"用户停用0", "4|0", nil, errorpkg.ErrUnauthorized, "认证失败", false},
		{"isActive非1整数", "4|2", nil, errorpkg.ErrUnauthorized, "认证失败", false},
		{"缺少分隔符", "42", nil, errorpkg.ErrDependency, "依赖服务暂不可用", false},
		{"user_id非数字", "abc|1", nil, errorpkg.ErrDependency, "依赖服务暂不可用", false},
		{"isActive非数字", "3|yes", nil, errorpkg.ErrDependency, "依赖服务暂不可用", false},
		{"空值", "", nil, errorpkg.ErrDependency, "依赖服务暂不可用", false},
		{"激活用户查询通过", "3|1", nil, nil, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ms := &mockStore{
				isMembersFn: func(context.Context, string, []string) ([]bool, error) { return []bool{false}, nil },
				getHashFn: func(_ context.Context, key, field string) (string, error) {
					if key != DefaultUserInfoKey || field != "sk-u" {
						t.Fatalf("HGET 参数不符: %s %s", key, field)
					}
					return tc.hashVal, tc.hashErr
				},
			}
			pc := &mockHasPermsClient{fn: func(context.Context, string, []string) (bool, string, error) {
				return true, "", nil
			}}
			c := newMockChecker(ms, pc)
			err := c.CheckPerms(context.Background(), "sk-u", "c4conf.view_conf")
			if tc.wantType == nil {
				if err != nil || pc.calls != 1 {
					t.Fatalf("期望通过且调用一次权限接口，实际 err=%v rpc=%d", err, pc.calls)
				}
				return
			}
			assertPkgErr(t, err, tc.wantType, tc.wantMsg)
			if err.(*errorpkg.Error).Cause == "" {
				t.Fatal("失败原因应写入 Cause")
			}
			if pc.calls != 0 {
				t.Fatalf("失败分支不应调用权限接口，实际调用 %d 次", pc.calls)
			}
		})
	}
}

func TestRemoteFallbackAndTraceMetadata(t *testing.T) {
	const traceID = "0123456789abcdef0123456789abcdef"

	t.Run("权限查询返回true且透传trace-id与超时", func(t *testing.T) {
		ms := &mockStore{
			isMembersFn: func(context.Context, string, []string) ([]bool, error) { return []bool{true, false}, nil },
			getHashFn:   func(context.Context, string, string) (string, error) { return "3|1", nil },
		}
		pc := &mockHasPermsClient{fn: func(_ context.Context, secretKey string, perms []string) (bool, string, error) {
			if secretKey != "sk-live" || len(perms) != 2 {
				t.Fatalf("权限查询参数不符: %s %v", secretKey, perms)
			}
			return true, "", nil
		}}
		c := newMockChecker(ms, pc)
		ctx := WithTraceID(context.Background(), traceID)
		err := c.CheckPerms(ctx, "sk-live", "p1", "p2")
		if err != nil {
			t.Fatalf("权限查询返回 true 应放行: %v", err)
		}
		if vals := pc.lastMeta.Get("trace-id"); len(vals) != 1 || vals[0] != traceID {
			t.Fatalf("透传 trace-id metadata 不符: %v", pc.lastMeta)
		}
		if !pc.hasDeadline {
			t.Fatal("权限查询 ctx 必须设置单次超时 deadline")
		}
	})

	t.Run("权限查询返回false时reason只写Cause", func(t *testing.T) {
		ms := &mockStore{
			isMembersFn: func(context.Context, string, []string) ([]bool, error) { return []bool{false}, nil },
			getHashFn:   func(context.Context, string, string) (string, error) { return "3|1", nil },
		}
		pc := &mockHasPermsClient{fn: func(context.Context, string, []string) (bool, string, error) {
			return false, "用户缺少新增权限点", nil
		}}
		c := newMockChecker(ms, pc)
		err := c.CheckPerms(context.Background(), "sk-noperm", "c4conf.add_conf")
		assertPkgErr(t, err, errorpkg.ErrForbidden, "用户无此接口权限")
		appErr := err.(*errorpkg.Error)
		if !strings.Contains(appErr.Cause, "用户缺少新增权限点") {
			t.Fatalf("reason 未写入 Cause: %s", appErr.Cause)
		}
	})

	t.Run("c4authclient错误直通不二次包装", func(t *testing.T) {
		ms := &mockStore{
			isMembersFn: func(context.Context, string, []string) ([]bool, error) { return []bool{false}, nil },
			getHashFn:   func(context.Context, string, string) (string, error) { return "3|1", nil },
		}
		cases := []*errorpkg.Error{
			errorpkg.NewUnauthorizedError("认证失败", "c4authclient: USER_NOT_FOUND"),
			errorpkg.NewDependencyTimeoutError("c4authclient: context deadline exceeded"),
			errorpkg.NewDependencyError("c4authclient: unavailable"),
		}
		for _, wantErr := range cases {
			pc := &mockHasPermsClient{fn: func(context.Context, string, []string) (bool, string, error) {
				return false, "", wantErr
			}}
			c := newMockChecker(ms, pc)
			got := c.CheckPerms(context.Background(), "sk-bad", "p")
			if got != wantErr {
				t.Fatalf("pkg/error 应原样直通返回同一指针，got=%v want=%v", got, wantErr)
			}
		}
	})
}

type fakeTimeoutErr struct{}

func (fakeTimeoutErr) Error() string   { return "i/o timeout" }
func (fakeTimeoutErr) Timeout() bool   { return true }
func (fakeTimeoutErr) Temporary() bool { return true }

var _ net.Error = fakeTimeoutErr{}

func TestRedisErrorMappingAndMasking(t *testing.T) {
	const sk = "sk-super-secret-9999"

	cases := []struct {
		name    string
		err     error
		inHGet  bool
		wantErr error
		wantMsg string
	}{
		{"权限集合查询上下文截止", context.DeadlineExceeded, false, errorpkg.ErrDependencyTimeout, "依赖服务繁忙，请稍后重试"},
		{"权限集合查询网络超时", fakeTimeoutErr{}, false, errorpkg.ErrDependencyTimeout, "依赖服务繁忙，请稍后重试"},
		{"权限集合错误串含完整secretKey", fmt.Errorf("ERR key c4auth:sk2perms:%s wrongtype %s", sk, sk), false, errorpkg.ErrDependency, "依赖服务暂不可用"},
		{"HGET超时", context.DeadlineExceeded, true, errorpkg.ErrDependencyTimeout, "依赖服务繁忙，请稍后重试"},
		{"HGET故障", errors.New("connection reset by peer"), true, errorpkg.ErrDependency, "依赖服务暂不可用"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ms := &mockStore{
				isMembersFn: func(context.Context, string, []string) ([]bool, error) {
					if tc.inHGet {
						return []bool{false}, nil
					}
					return nil, tc.err
				},
				getHashFn: func(context.Context, string, string) (string, error) { return "", tc.err },
			}
			c := newMockChecker(ms, &mockHasPermsClient{})
			err := c.CheckPerms(context.Background(), sk, "p")
			assertPkgErr(t, err, tc.wantErr, tc.wantMsg)
			if strings.Contains(err.Error(), sk) || strings.Contains(err.(*errorpkg.Error).Cause, sk) {
				t.Fatalf("错误信息中泄露了完整 secret_key: %v", err)
			}
			if errors.Unwrap(err) != nil {
				t.Fatal("错误不应保留 Unwrap 底层链")
			}
		})
	}

	t.Run("权限查询返回非pkg/error普通错误兜底与nil客户端", func(t *testing.T) {
		ms := &mockStore{
			isMembersFn: func(context.Context, string, []string) ([]bool, error) { return []bool{false}, nil },
			getHashFn:   func(context.Context, string, string) (string, error) { return "3|1", nil },
		}
		pcPlainErr := &mockHasPermsClient{fn: func(context.Context, string, []string) (bool, string, error) {
			return false, "", fmt.Errorf("raw %s failure", sk)
		}}
		err := newMockChecker(ms, pcPlainErr).CheckPerms(context.Background(), sk, "p")
		assertPkgErr(t, err, errorpkg.ErrDependency, "依赖服务暂不可用")
		if strings.Contains(err.Error(), sk) {
			t.Fatalf("兜底错误未脱敏 secretKey: %v", err)
		}

		// 超时普通错误的兜底
		pcTimeoutErr := &mockHasPermsClient{fn: func(context.Context, string, []string) (bool, string, error) {
			return false, "", context.DeadlineExceeded
		}}
		assertPkgErr(t, newMockChecker(ms, pcTimeoutErr).CheckPerms(context.Background(), sk, "p"), errorpkg.ErrDependencyTimeout, "依赖服务繁忙，请稍后重试")

		// authClient 为 nil 的分支
		cNilClient := NewChecker(nil, nil)
		cNilClient.store = ms
		assertPkgErr(t, cNilClient.CheckPerms(context.Background(), sk, "p"), errorpkg.ErrDependency, "依赖服务暂不可用")
	})
}

func TestOptionsBoundaries(t *testing.T) {
	c := NewChecker(nil, nil, WithRPCTimeout(0), WithRPCTimeout(-time.Second), WithPermSetKeyPrefix(""), WithUserInfoKey("  "), nil)
	if c.rpcTimeout != DefaultRPCTimeout || c.permSetKeyPrefix != DefaultPermSetKeyPrefix || c.userInfoKey != DefaultUserInfoKey {
		t.Fatalf("非法 Option 不应覆盖默认值: %+v", c)
	}
	if traceIDFromContext(context.Background()) != "" {
		t.Fatal("未设置 trace-id 时应返回空串")
	}
	if got := maskSecret("key=abc123", "abc123"); got != "key="+maskReplacement {
		t.Fatalf("掩码替换失败: %s", got)
	}
	if got := maskSecret("raw", ""); got != "raw" {
		t.Fatalf("空 secret 掩码异常: %s", got)
	}
}

func assertPkgErr(t *testing.T, err, target error, wantMessage string) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("期望错误类型 %v，实际: %v", target, err)
	}
	appErr, ok := err.(*errorpkg.Error)
	if !ok {
		t.Fatalf("错误类型断言失败: %T", err)
	}
	if appErr.Message != wantMessage {
		t.Fatalf("Message 期望 %q，实际 %q", wantMessage, appErr.Message)
	}
	if errors.Unwrap(appErr) != nil {
		t.Fatal("pkg/error 不应有 Unwrap")
	}
}
