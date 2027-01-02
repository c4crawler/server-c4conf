package ginutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"
)

// TraceHeader 是 HTTP 链路追踪请求/响应头名称。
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

// TraceMiddleware 复用合法的 X-Trace-Id（32 位小写 hex）或生成 16 字节随机值，
// 写入请求上下文并通过响应头 X-Trace-Id 返回最终值。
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

func newTraceID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand 极少失败；兜底仍保证输出 32 位小写 hex 格式
		for i := range b {
			b[i] = byte(time.Now().UnixNano() >> (i % 8))
		}
	}
	return hex.EncodeToString(b[:])
}
