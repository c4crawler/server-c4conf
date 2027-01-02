package ginutil

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"

	errorpkg "github.com/c4forge/server-c4conf/pkg/error"
	"github.com/c4forge/server-c4conf/pkg/perm"
)

const authorizationHeader = "Authorization"

// PermChecker 鉴权中间件依赖的权限检测接口，由 *perm.Checker 满足。
type PermChecker interface {
	CheckPerms(ctx context.Context, secretKey string, perms ...string) error
}

// AuthMiddleware 从 Authorization: Bearer <secret_key> 提取凭证并执行权限检测。
// 凭证缺失或格式非法直接返回 401，不调用权限检测器；返回错误统一交给 WriteError。
func AuthMiddleware(checker PermChecker, perms ...string) gin.HandlerFunc {
	// 复制所需权限切片，避免调用方后续修改切片底层数组影响权限声明
	requiredPerms := append([]string(nil), perms...)

	return func(c *gin.Context) {
		secretKey, ok := parseBearerToken(c.GetHeader(authorizationHeader))
		if !ok {
			// Cause 不记录原始请求头或 token，防止凭证落日志
			WriteError(c, errorpkg.NewUnauthorizedError("缺少有效的认证凭据", "missing or malformed Authorization Bearer header"))
			return
		}
		if checker == nil {
			WriteError(c, errorpkg.NewInternalError("permission checker is not configured"))
			return
		}

		ctx := c.Request.Context()
		if traceID := TraceIDFromContext(ctx); traceID != "" {
			ctx = perm.WithTraceID(ctx, traceID)
		}
		if err := checker.CheckPerms(ctx, secretKey, requiredPerms...); err != nil {
			WriteError(c, err)
			return
		}
		c.Next()
	}
}

func parseBearerToken(header string) (string, bool) {
	fields := strings.Fields(header)
	if len(fields) != 2 {
		return "", false
	}
	if !strings.EqualFold(fields[0], "Bearer") {
		return "", false
	}
	if fields[1] == "" {
		return "", false
	}
	return fields[1], true
}
