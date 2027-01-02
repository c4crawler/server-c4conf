package http

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/c4forge/server-c4conf/pkg/ginutil"
)

func TestNewEngineHealthAndChainOrder(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	r := NewEngine(logger)

	// 挂载项目鉴权中间件验证 Trace -> AccessLog -> Recovery -> Auth 执行顺序
	r.POST("/protected", ginutil.AuthMiddleware(nil, "perm"), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	// panic 测试路由验证 Recovery 中间件已挂载
	r.GET("/boom", func(c *gin.Context) { panic("secret panic detail") })

	// 1. /health 免鉴权
	wHealth := httptest.NewRecorder()
	r.ServeHTTP(wHealth, httptest.NewRequest(http.MethodGet, "/health", nil))
	if wHealth.Code != http.StatusOK || strings.TrimSpace(wHealth.Body.String()) != `{"status":"OK"}` {
		t.Fatalf("/health 异常: %d %s", wHealth.Code, wHealth.Body.String())
	}

	// 2. Auth 中间件返回 401，AccessLog 记录最终 401 状态码且带 trace_id，响应头带 X-Trace-Id
	buf.Reset()
	wAuth := httptest.NewRecorder()
	r.ServeHTTP(wAuth, httptest.NewRequest(http.MethodPost, "/protected", nil))
	if wAuth.Code != http.StatusUnauthorized {
		t.Fatalf("期望 401，实际 %d", wAuth.Code)
	}
	traceID := wAuth.Header().Get(ginutil.TraceHeader)
	if traceID == "" {
		t.Fatal("响应缺少 X-Trace-Id")
	}
	var logLine map[string]any
	if err := json.Unmarshal(buf.Bytes(), &logLine); err != nil {
		t.Fatalf("访问日志解析失败: %s", buf.String())
	}
	if logLine["status"] != float64(http.StatusUnauthorized) || logLine["trace_id"] != traceID {
		t.Fatalf("访问日志应记录最终 401 及对应 trace_id: %v", logLine)
	}

	// 3. panic 由 Recovery 恢复为 500 且不崩溃
	wPanic := httptest.NewRecorder()
	r.ServeHTTP(wPanic, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if wPanic.Code != http.StatusInternalServerError || strings.Contains(wPanic.Body.String(), "secret panic detail") {
		t.Fatalf("Recovery 未正常工作: %d %s", wPanic.Code, wPanic.Body.String())
	}
}
