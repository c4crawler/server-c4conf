package http

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"

	errorpkg "github.com/c4forge/server-c4conf/internal/platform/error"
)

const TraceHeader = "X-Trace-Id"

var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

type traceIDKey struct{}

// TraceIDFromContext 从上下文提取 trace_id，不存在时返回空字符串。
func TraceIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(traceIDKey{}).(string); ok {
		return v
	}
	return ""
}

// TraceMiddleware 复用合法的 X-Trace-Id 或生成 16 字节随机 32 位小写 hex，并写回响应头。
func TraceMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		traceID := c.GetHeader(TraceHeader)
		if !traceIDPattern.MatchString(traceID) {
			traceID = newTraceID()
		}
		ctx := context.WithValue(c.Request.Context(), traceIDKey{}, traceID)
		c.Request = c.Request.WithContext(ctx)
		c.Header(TraceHeader, traceID)
		c.Next()
	}
}

// AccessLogMiddleware 记录 trace_id、耗时、协议版本、method、path、status。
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

// RecoveryMiddleware 捕获 panic，记录详情并返回统一 500 InternalError。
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

func newTraceID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand 在支持的平台上几乎不会失败；兜底仍保持 32 位 hex 格式
		for i := range b {
			b[i] = byte(time.Now().UnixNano() >> (i % 8))
		}
	}
	return hex.EncodeToString(b[:])
}
