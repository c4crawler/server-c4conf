package error

import (
	"errors"
	"fmt"
	"testing"
)

func TestConstructors(t *testing.T) {
	tests := []struct {
		name     string
		err      *Error
		wantType Type
	}{
		{"BusinessRule", NewBusinessRuleError("库存不足", "库存只有2件"), TypeBusinessRule},
		{"Unauthorized", NewUnauthorizedError("token无效", "token已过期"), TypeUnauthorized},
		{"Forbidden", NewForbiddenError("用户无此接口权限", ""), TypeForbidden},
		{"NotFound", NewNotFoundError("用户不存在", "user_id=123"), TypeNotFound},
		{"Validation", NewValidationError("参数name不能为空", ""), TypeValidation},
		{"RateLimit", NewRateLimitError("请求过于频繁", ""), TypeRateLimit},
		{"Internal", NewInternalError("redis连接失败: connection refused"), TypeInternal},
		{"Dependency", NewDependencyError("sql: connection refused"), TypeDependency},
		{"DependencyTimeout", NewDependencyTimeoutError("context deadline exceeded"), TypeDependencyTimeout},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err.Type != tt.wantType {
				t.Errorf("Type = %v, want %v", tt.err.Type, tt.wantType)
			}
		})
	}
}

func TestFixedMessage(t *testing.T) {
	tests := []struct {
		name string
		err  *Error
		want string
	}{
		{"Internal", NewInternalError("redis连接失败"), "系统异常"},
		{"Dependency", NewDependencyError("sql: connection refused"), "依赖服务暂不可用"},
		{"DependencyTimeout", NewDependencyTimeoutError("context deadline exceeded"), "依赖服务繁忙，请稍后重试"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err.Message != tt.want {
				t.Errorf("Message = %q, want %q", tt.err.Message, tt.want)
			}
		})
	}
}

func TestCauseSameAsMessage(t *testing.T) {
	err := NewBusinessRuleError("库存不足", "库存不足")
	if err.Cause != "" {
		t.Errorf("Cause = %q, want empty", err.Cause)
	}
}

func TestErrorsIsByType(t *testing.T) {
	err := NewForbiddenError("用户无此接口权限", "")

	if !errors.Is(err, ErrForbidden) {
		t.Error("errors.Is(err, ErrForbidden) = false, want true")
	}
	if errors.Is(err, ErrBusinessRule) {
		t.Error("errors.Is(err, ErrBusinessRule) = true, want false")
	}
}

func TestErrorsAs(t *testing.T) {
	var e *Error
	if !errors.As(ErrNotFound, &e) {
		t.Fatal("errors.As() = false, want true")
	}
	if e.Type != TypeNotFound {
		t.Errorf("Type = %v, want %v", e.Type, TypeNotFound)
	}
}

func TestErrorString(t *testing.T) {
	err := NewDependencyTimeoutError("context deadline exceeded")
	want := "DependencyTimeoutError: 依赖服务繁忙，请稍后重试; cause: context deadline exceeded"
	if got := err.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}

	noCause := NewValidationError("参数name不能为空", "")
	if got := noCause.Error(); got != "ValidationError: 参数name不能为空" {
		t.Errorf("Error() = %q", got)
	}
}

// 依赖库错误压扁成字符串后包装为常用错误的典型用法。
func ExampleNewDependencyError() {
	dbErr := fmt.Errorf("sql: connection refused")
	err := NewDependencyError(dbErr.Error())

	fmt.Println(err.Message)
	// Output: 依赖服务暂不可用
}
