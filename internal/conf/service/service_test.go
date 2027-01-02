package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/c4forge/server-c4conf/internal/conf/entity"
	errorpkg "github.com/c4forge/server-c4conf/internal/platform/error"
)

type mockConfRepo struct {
	updateFn    func(ctx context.Context, mainKey string, conf map[string]any) (map[string]any, error)
	getFn       func(ctx context.Context, mainKey string) (map[string]any, error)
	patchFn     func(ctx context.Context, mainKey string, patch map[string]any) (map[string]any, error)
	getByKeyFn  func(ctx context.Context, mainKey, key string) (entity.KeyValue, error)
	calledTimes int
}

func (m *mockConfRepo) UpdateConf(ctx context.Context, mainKey string, conf map[string]any) (map[string]any, error) {
	m.calledTimes++
	return m.updateFn(ctx, mainKey, conf)
}

func (m *mockConfRepo) GetConf(ctx context.Context, mainKey string) (map[string]any, error) {
	m.calledTimes++
	return m.getFn(ctx, mainKey)
}

func (m *mockConfRepo) PatchUpdateConf(ctx context.Context, mainKey string, patch map[string]any) (map[string]any, error) {
	m.calledTimes++
	return m.patchFn(ctx, mainKey, patch)
}

func (m *mockConfRepo) GetConfByKey(ctx context.Context, mainKey, key string) (entity.KeyValue, error) {
	m.calledTimes++
	return m.getByKeyFn(ctx, mainKey, key)
}

func TestUpdateConf(t *testing.T) {
	want := map[string]any{"a": float64(1)}
	m := &mockConfRepo{
		updateFn: func(_ context.Context, mainKey string, conf map[string]any) (map[string]any, error) {
			if mainKey != "sys" || len(conf) != 1 {
				t.Fatalf("入参透传不符: %s %v", mainKey, conf)
			}
			return want, nil
		},
	}
	s := NewConfService(m)
	got, err := s.UpdateConf(context.Background(), "sys", map[string]any{"a": 1})
	if err != nil || len(got) != 1 {
		t.Fatalf("UpdateConf 失败: %v %v", got, err)
	}
}

func TestGetConf(t *testing.T) {
	t.Run("成功", func(t *testing.T) {
		m := &mockConfRepo{getFn: func(context.Context, string) (map[string]any, error) {
			return map[string]any{"k": "v"}, nil
		}}
		got, err := NewConfService(m).GetConf(context.Background(), "sys")
		if err != nil || got["k"] != "v" {
			t.Fatalf("GetConf 失败: %v %v", got, err)
		}
	})
	t.Run("repo未找到", func(t *testing.T) {
		m := &mockConfRepo{getFn: func(context.Context, string) (map[string]any, error) {
			return nil, errorpkg.NewNotFoundError("配置不存在", "sql.ErrNoRows")
		}}
		_, err := NewConfService(m).GetConf(context.Background(), "missing")
		if !errors.Is(err, errorpkg.ErrNotFound) || errors.Unwrap(err) != nil {
			t.Fatalf("期望透传 NotFoundError 且无 Unwrap 链，实际: %v", err)
		}
	})
}

func TestPatchUpdateConf(t *testing.T) {
	m := &mockConfRepo{patchFn: func(_ context.Context, _ string, patch map[string]any) (map[string]any, error) {
		return map[string]any{"merged": true, "fromPatch": patch["b"]}, nil
	}}
	got, err := NewConfService(m).PatchUpdateConf(context.Background(), "sys", map[string]any{"b": 2})
	if err != nil || got["merged"] != true {
		t.Fatalf("PatchUpdateConf 失败: %v %v", got, err)
	}
}

func TestGetConfByKey(t *testing.T) {
	t.Run("成功含null值", func(t *testing.T) {
		m := &mockConfRepo{getByKeyFn: func(_ context.Context, mainKey, key string) (entity.KeyValue, error) {
			if mainKey != "sys" || key != "timeout" {
				t.Fatalf("入参不符: %s %s", mainKey, key)
			}
			return entity.KeyValue{Value: nil}, nil
		}}
		got, err := NewConfService(m).GetConfByKey(context.Background(), "sys", "timeout")
		if err != nil || got.Value != nil {
			t.Fatalf("GetConfByKey 失败: %+v %v", got, err)
		}
	})
	t.Run("key为空或超长", func(t *testing.T) {
		m := &mockConfRepo{}
		s := NewConfService(m)
		for _, badKey := range []string{"  ", strings.Repeat("k", 129)} {
			_, err := s.GetConfByKey(context.Background(), "sys", badKey)
			if !errors.Is(err, errorpkg.ErrValidation) || m.calledTimes != 0 {
				t.Fatalf("非法 key（长度 %d）应返回 ValidationError 且不调 repo: %v called=%d", len(badKey), err, m.calledTimes)
			}
		}
		// 128 字符边界允许通过
		okKey := strings.Repeat("k", 128)
		m.getByKeyFn = func(context.Context, string, string) (entity.KeyValue, error) {
			return entity.KeyValue{Value: 1}, nil
		}
		if _, err := s.GetConfByKey(context.Background(), "sys", okKey); err != nil {
			t.Fatalf("128 字符 key 应允许通过: %v", err)
		}
	})
	t.Run("repo返回字段不存在", func(t *testing.T) {
		m := &mockConfRepo{getByKeyFn: func(context.Context, string, string) (entity.KeyValue, error) {
			return entity.KeyValue{}, errorpkg.NewNotFoundError("字段不存在", "key missing")
		}}
		_, err := NewConfService(m).GetConfByKey(context.Background(), "sys", "nope")
		if !errors.Is(err, errorpkg.ErrNotFound) {
			t.Fatalf("期望 NotFoundError，实际: %v", err)
		}
	})
}

func TestValidationRejections(t *testing.T) {
	m := &mockConfRepo{}
	s := NewConfService(m)
	ctx := context.Background()

	if _, err := s.UpdateConf(ctx, "sys", nil); !errors.Is(err, errorpkg.ErrValidation) {
		t.Fatalf("nil conf 应返回 ValidationError: %v", err)
	}
	if _, err := s.PatchUpdateConf(ctx, "sys", nil); !errors.Is(err, errorpkg.ErrValidation) {
		t.Fatalf("nil patch 应返回 ValidationError: %v", err)
	}
	for _, badKey := range []string{"", "   ", string(make([]rune, 65))} {
		if _, err := s.UpdateConf(ctx, badKey, map[string]any{}); !errors.Is(err, errorpkg.ErrValidation) {
			t.Fatalf("非法 mainKey %q 应返回 ValidationError: %v", badKey, err)
		}
		if _, err := s.GetConf(ctx, badKey); !errors.Is(err, errorpkg.ErrValidation) {
			t.Fatalf("GetConf 非法 mainKey %q 应返回 ValidationError: %v", badKey, err)
		}
		if _, err := s.PatchUpdateConf(ctx, badKey, map[string]any{}); !errors.Is(err, errorpkg.ErrValidation) {
			t.Fatalf("Patch 非法 mainKey %q 应返回 ValidationError: %v", badKey, err)
		}
		if _, err := s.GetConfByKey(ctx, badKey, "k"); !errors.Is(err, errorpkg.ErrValidation) {
			t.Fatalf("GetConfByKey 非法 mainKey %q 应返回 ValidationError: %v", badKey, err)
		}
	}
	if m.calledTimes != 0 {
		t.Fatalf("参数校验失败不应调用 repo，实际调用 %d 次", m.calledTimes)
	}
}

func TestErrorConversion(t *testing.T) {
	t.Run("依赖错误透传", func(t *testing.T) {
		depErr := errorpkg.NewDependencyTimeoutError("context deadline exceeded")
		m := &mockConfRepo{
			updateFn: func(context.Context, string, map[string]any) (map[string]any, error) { return nil, depErr },
			patchFn:  func(context.Context, string, map[string]any) (map[string]any, error) { return nil, depErr },
			getFn:    func(context.Context, string) (map[string]any, error) { return nil, depErr },
			getByKeyFn: func(context.Context, string, string) (entity.KeyValue, error) {
				return entity.KeyValue{}, depErr
			},
		}
		s := NewConfService(m)
		ctx := context.Background()
		if _, err := s.UpdateConf(ctx, "sys", map[string]any{}); !errors.Is(err, errorpkg.ErrDependencyTimeout) {
			t.Fatalf("UpdateConf 依赖超时透传失败: %v", err)
		}
		if _, err := s.PatchUpdateConf(ctx, "sys", map[string]any{}); !errors.Is(err, errorpkg.ErrDependencyTimeout) {
			t.Fatalf("Patch 依赖超时透传失败: %v", err)
		}
		if _, err := s.GetConf(ctx, "sys"); !errors.Is(err, errorpkg.ErrDependencyTimeout) {
			t.Fatalf("GetConf 依赖超时透传失败: %v", err)
		}
		if _, err := s.GetConfByKey(ctx, "sys", "k"); !errors.Is(err, errorpkg.ErrDependencyTimeout) {
			t.Fatalf("GetConfByKey 依赖超时透传失败: %v", err)
		}
	})
	t.Run("未知错误压扁为InternalError", func(t *testing.T) {
		rawErr := errors.New("dial tcp 10.0.0.1:5432: connection refused")
		m := &mockConfRepo{
			updateFn: func(context.Context, string, map[string]any) (map[string]any, error) { return nil, rawErr },
			patchFn:  func(context.Context, string, map[string]any) (map[string]any, error) { return nil, rawErr },
			getFn:    func(context.Context, string) (map[string]any, error) { return nil, rawErr },
			getByKeyFn: func(context.Context, string, string) (entity.KeyValue, error) {
				return entity.KeyValue{}, rawErr
			},
		}
		s := NewConfService(m)
		ctx := context.Background()

		check := func(err error) {
			var appErr *errorpkg.Error
			if !errors.As(err, &appErr) || !errors.Is(err, errorpkg.ErrInternal) {
				t.Fatalf("未知错误应转为 InternalError: %v", err)
			}
			if appErr.Message != "系统异常" || appErr.Cause == "" || errors.Unwrap(err) != nil {
				t.Fatalf("Cause/Message/Unwrap 不符合压扁要求: %+v", appErr)
			}
		}
		_, err := s.UpdateConf(ctx, "sys", map[string]any{})
		check(err)
		_, err = s.PatchUpdateConf(ctx, "sys", map[string]any{})
		check(err)
		_, err = s.GetConf(ctx, "sys")
		check(err)
		_, err = s.GetConfByKey(ctx, "sys", "k")
		check(err)
	})
}
