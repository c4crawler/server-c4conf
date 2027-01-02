package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	errorpkg "github.com/c4forge/server-c4conf/internal/platform/error"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestAllNineErrorStatusMappings(t *testing.T) {
	cases := []struct {
		err        error
		wantStatus int
		wantType   string
	}{
		{errorpkg.NewBusinessRuleError("业务规则冲突", "biz detail"), http.StatusBadRequest, "BusinessRuleError"},
		{errorpkg.NewUnauthorizedError("未认证", "token expired"), http.StatusUnauthorized, "UnauthorizedError"},
		{errorpkg.NewForbiddenError("无权限", "forbidden detail"), http.StatusForbidden, "ForbiddenError"},
		{errorpkg.NewNotFoundError("资源不存在", "notfound detail"), http.StatusNotFound, "NotFoundError"},
		{errorpkg.NewValidationError("参数错误", "validation detail"), http.StatusUnprocessableEntity, "ValidationError"},
		{errorpkg.NewRateLimitError("请求过频", "ratelimit detail"), http.StatusTooManyRequests, "RateLimitError"},
		{errorpkg.NewInternalError("internal-cause-secret"), http.StatusInternalServerError, "InternalError"},
		{errorpkg.NewDependencyError("dependency-cause-secret"), http.StatusBadGateway, "DependencyError"},
		{errorpkg.NewDependencyTimeoutError("timeout-cause-secret"), http.StatusGatewayTimeout, "DependencyTimeoutError"},
	}

	for _, tc := range cases {
		engine := NewEngine(discardLogger())
		engine.POST("/test", func(c *gin.Context) { WriteError(c, tc.err) })
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/test", nil))

		if w.Code != tc.wantStatus {
			t.Fatalf("%s 状态码期望 %d，实际 %d", tc.wantType, tc.wantStatus, w.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("响应非 JSON: %s", w.Body.String())
		}
		if body["status"] != tc.wantType || body["message"] == "" || body["message"] != tc.err.(*errorpkg.Error).Message {
			t.Fatalf("响应 status/message 不符: %v", body)
		}
		for k := range body {
			if k != "status" && k != "message" {
				t.Fatalf("响应包含额外字段（疑似泄露 Cause）: %v", body)
			}
		}
		bodyStr := w.Body.String()
		for _, secret := range []string{"-cause-secret", "biz detail", "notfound detail"} {
			if strings.Contains(bodyStr, secret) {
				t.Fatalf("Cause 泄露到响应体: %s", bodyStr)
			}
		}
	}
}

func TestUnknownErrorDefaultsTo500(t *testing.T) {
	r := NewEngine(discardLogger())
	r.GET("/unknown", func(c *gin.Context) { WriteError(c, errors.New("db password leaked")) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/unknown", nil))
	if w.Code != http.StatusInternalServerError || w.Body.String() != `{"status":"InternalError","message":"系统异常"}` {
		t.Fatalf("未知错误应统一返回系统异常，实际: %d %s", w.Code, w.Body.String())
	}
}

func TestTraceIDReuseAndGeneration(t *testing.T) {
	r := NewEngine(discardLogger())
	r.GET("/probe", func(c *gin.Context) {
		c.String(http.StatusOK, TraceIDFromContext(c.Request.Context()))
	})

	valid := "0123456789abcdef0123456789abcdef"
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	req.Header.Set(TraceHeader, valid)
	r.ServeHTTP(w, req)
	if w.Header().Get(TraceHeader) != valid || w.Body.String() != valid {
		t.Fatalf("合法 trace-id 未复用: header=%s body=%s", w.Header().Get(TraceHeader), w.Body.String())
	}

	invalids := []string{
		"",
		"0123456789ABCDEF0123456789ABCDEF",  // 大写不合法
		"0123456789abcdef0123456789abcde",   // 长度不足
		"g123456789abcdef0123456789abcdef",  // 非 hex 字符
		"0123456789abcdef0123456789abcdef0", // 长度超
	}
	for _, inv := range invalids {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/probe", nil)
		if inv != "" {
			req.Header.Set(TraceHeader, inv)
		}
		r.ServeHTTP(w, req)
		got := w.Header().Get(TraceHeader)
		if !traceIDPattern.MatchString(got) || got == inv || w.Body.String() != got {
			t.Fatalf("非法 trace-id %q 未正确生成新值: got=%s body=%s", inv, got, w.Body.String())
		}
	}
}

func TestAccessLogFields(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	r := NewEngine(logger)
	r.POST("/api/conf/get_conf", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/conf/get_conf", strings.NewReader(`{"main_key":"a"}`))
	req.Header.Set(TraceHeader, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	r.ServeHTTP(w, req)

	var logLine map[string]any
	if err := json.Unmarshal(buf.Bytes(), &logLine); err != nil {
		t.Fatalf("访问日志非 JSON: %s err=%v", buf.String(), err)
	}
	if logLine["msg"] != "http" {
		t.Fatalf("访问日志 msg 应为 http，实际: %v", logLine["msg"])
	}
	if _, exists := logLine["latency_ms"]; exists {
		t.Fatalf("不应再输出 latency_ms 字段: %v", logLine)
	}
	for _, key := range []string{"trace_id", "duration", "proto", "method", "path", "status"} {
		if _, ok := logLine[key]; !ok {
			t.Fatalf("访问日志缺少字段 %s: %v", key, logLine)
		}
	}
	if logLine["trace_id"] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || logLine["method"] != "POST" || logLine["path"] != "/api/conf/get_conf" || logLine["status"] != float64(200) {
		t.Fatalf("访问日志字段值不符: %v", logLine)
	}
}

func TestPanicRecovery(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	r := NewEngine(logger)
	r.GET("/panic", func(c *gin.Context) { panic("panic-detail-secret-db-crash") })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if w.Code != http.StatusInternalServerError || w.Body.String() != `{"status":"InternalError","message":"系统异常"}` {
		t.Fatalf("panic 响应不符: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "secret") || !strings.Contains(buf.String(), "panic-detail-secret-db-crash") {
		t.Fatalf("panic 日志应记录原因且响应不泄露: log=%s body=%s", buf.String(), w.Body.String())
	}
	if w.Header().Get(TraceHeader) == "" {
		t.Fatal("panic 响应也应带 X-Trace-Id")
	}

	// 进程继续正常服务
	health := httptest.NewRecorder()
	r.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/health", nil))
	if health.Code != http.StatusOK || strings.TrimSpace(health.Body.String()) != `{"status":"OK"}` {
		t.Fatalf("panic 后健康检查异常: %d %s", health.Code, health.Body.String())
	}
}

func TestServerGracefulShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("done"))
	})

	srv := NewServer(port, mux)
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	// 等待监听就绪
	ready := false
	for i := 0; i < 50; i++ {
		conn, dialErr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 50*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			ready = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ready {
		t.Fatal("服务未能在预期时间内就绪")
	}

	respCh := make(chan string, 1)
	go func() {
		resp, reqErr := http.Get(fmt.Sprintf("http://127.0.0.1:%d/slow", port))
		if reqErr != nil {
			respCh <- "error: " + reqErr.Error()
			return
		}
		defer func() {
			if cerr := resp.Body.Close(); cerr != nil {
				t.Logf("关闭响应体失败: %v", cerr)
			}
		}()
		b, _ := io.ReadAll(resp.Body)
		respCh <- string(b)
	}()

	// 给在途请求一点建立时间后发起优雅停机
	time.Sleep(50 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("优雅停机失败: %v", err)
	}
	if got := <-respCh; got != "done" {
		t.Fatalf("在途请求未完成即被中断: %s", got)
	}
	if err := <-errCh; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("ListenAndServe 应返回 ErrServerClosed，实际: %v", err)
	}
}
