// Package error 提供常用错误，用于业务使用及向调用方传递，
// 可很容易转换为 http、grpc 异常。
package error

// Error 常用错误。
// Message 会传递给调用方，Cause 是压扁后的真实原因、仅用于日志。
type Error struct {
	Type    Type
	Message string
	Cause   string
}

// 哨兵错误，用于 errors.Is / errors.As 判断错误种类。
var (
	ErrBusinessRule      = newError(TypeBusinessRule, "", "")
	ErrUnauthorized      = newError(TypeUnauthorized, "", "")
	ErrForbidden         = newError(TypeForbidden, "", "")
	ErrNotFound          = newError(TypeNotFound, "", "")
	ErrValidation        = newError(TypeValidation, "", "")
	ErrRateLimit         = newError(TypeRateLimit, "", "")
	ErrInternal          = newError(TypeInternal, "", "")
	ErrDependency        = newError(TypeDependency, "", "")
	ErrDependencyTimeout = newError(TypeDependencyTimeout, "", "")
)

// NewBusinessRuleError 业务相关错误。
func NewBusinessRuleError(message, cause string) *Error {
	return newError(TypeBusinessRule, message, cause)
}

// NewUnauthorizedError 认证失败。
func NewUnauthorizedError(message, cause string) *Error {
	return newError(TypeUnauthorized, message, cause)
}

// NewForbiddenError 没有权限。
func NewForbiddenError(message, cause string) *Error {
	return newError(TypeForbidden, message, cause)
}

// NewNotFoundError 找不到 xx。
func NewNotFoundError(message, cause string) *Error {
	return newError(TypeNotFound, message, cause)
}

// NewValidationError 请求参数校验失败。
func NewValidationError(message, cause string) *Error {
	return newError(TypeValidation, message, cause)
}

// NewRateLimitError 限速。
func NewRateLimitError(message, cause string) *Error {
	return newError(TypeRateLimit, message, cause)
}

// NewInternalError 服务端相关错误，Message 固定为"系统异常"。
func NewInternalError(cause string) *Error {
	return newError(TypeInternal, "系统异常", cause)
}

// NewDependencyError 依赖出现了错误，Message 固定为"依赖服务暂不可用"。
func NewDependencyError(cause string) *Error {
	return newError(TypeDependency, "依赖服务暂不可用", cause)
}

// NewDependencyTimeoutError 依赖出现了超时，Message 固定为"依赖服务繁忙，请稍后重试"。
func NewDependencyTimeoutError(cause string) *Error {
	return newError(TypeDependencyTimeout, "依赖服务繁忙，请稍后重试", cause)
}

// Error 返回包含错误名称、Message 与 Cause 的完整描述，用于日志。
func (e *Error) Error() string {
	s := e.Type.String() + ": " + e.Message
	if e.Cause != "" {
		s += "; cause: " + e.Cause
	}
	return s
}

// Is 按 Type 匹配，支持 errors.Is(err, ErrForbidden) 形式的判断。
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && e.Type == t.Type
}

// newError 创建常用错误。
// cause 与 message 相同时置空。
func newError(typ Type, message, cause string) *Error {
	if cause == message {
		cause = ""
	}
	return &Error{Type: typ, Message: message, Cause: cause}
}
