package error

// Type 常用错误的种类。
type Type int

const (
	TypeBusinessRule Type = iota
	TypeUnauthorized
	TypeForbidden
	TypeNotFound
	TypeValidation
	TypeRateLimit
	TypeInternal
	TypeDependency
	TypeDependencyTimeout
)

// String 返回错误名称，如 "ForbiddenError"，用于失败响应的 status 字段。
func (t Type) String() string {
	switch t {
	case TypeBusinessRule:
		return "BusinessRuleError"
	case TypeUnauthorized:
		return "UnauthorizedError"
	case TypeForbidden:
		return "ForbiddenError"
	case TypeNotFound:
		return "NotFoundError"
	case TypeValidation:
		return "ValidationError"
	case TypeRateLimit:
		return "RateLimitError"
	case TypeInternal:
		return "InternalError"
	case TypeDependency:
		return "DependencyError"
	case TypeDependencyTimeout:
		return "DependencyTimeoutError"
	default:
		return "InternalError"
	}
}
