package ginutil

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
)

func TestAccessLogFieldsAndFormat(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	r := gin.New()
	r.Use(TraceMiddleware(), AccessLogMiddleware(logger))
	r.POST("/api/conf/get_conf", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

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
		t.Fatalf("不应输出 latency_ms 字段: %v", logLine)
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

func TestRecoveryMiddlewareCapturesPanic(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	r := gin.New()
	r.Use(TraceMiddleware(), AccessLogMiddleware(logger), RecoveryMiddleware(logger))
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
	// 同时断言 panic 请求也记录了 status=500 的访问日志（Recovery 在 AccessLog 内部执行）
	if !strings.Contains(buf.String(), "msg=http") || !strings.Contains(buf.String(), "status=500") {
		t.Fatalf("AccessLog 未记录 500 状态日志: %s", buf.String())
	}
}

func TestGinutilServerGracefulShutdown(t *testing.T) {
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
		if _, werr := w.Write([]byte("done")); werr != nil {
			t.Logf("写响应失败: %v", werr)
		}
	})

	srv := NewServer(port, mux)
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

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
