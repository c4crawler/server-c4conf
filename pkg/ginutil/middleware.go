package ginutil

import (
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"

	errorpkg "github.com/c4forge/server-c4conf/pkg/error"
)

// AccessLogMiddleware 记录结构化访问日志（msg=http），字段包括
// trace_id、duration、proto、method、path、status。
func AccessLogMiddleware(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		logger.InfoContext(c.Request.Context(), "http",
			"trace_id", TraceIDFromContext(c.Request.Context()),
			"duration", time.Since(start).String(),
			"proto", c.Request.Proto,
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", c.Writer.Status(),
		)
	}
}

// RecoveryMiddleware 捕获处理过程中的 panic，记录日志并通过 WriteError 返回统一 500。
func RecoveryMiddleware(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				logger.ErrorContext(c.Request.Context(), "http panic recovered",
					"trace_id", TraceIDFromContext(c.Request.Context()),
					"path", c.Request.URL.Path,
					"panic", r,
				)
				WriteError(c, errorpkg.NewInternalError("panic recovered"))
			}
		}()
		c.Next()
	}
}
