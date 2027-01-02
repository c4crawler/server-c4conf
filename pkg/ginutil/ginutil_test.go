package ginutil

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	errorpkg "github.com/c4forge/server-c4conf/pkg/error"
)

func newStandaloneEngine() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(TraceMiddleware())
	return r
}

func TestTraceMiddlewareAndContext(t *testing.T) {
	r := newStandaloneEngine()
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

	for _, inv := range []string{"", "0123456789ABCDEF0123456789ABCDEF", "short", "g123456789abcdef0123456789abcdef"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/probe", nil)
		if inv != "" {
			req.Header.Set(TraceHeader, inv)
		}
		r.ServeHTTP(w, req)
		got := w.Header().Get(TraceHeader)
		if !traceIDPattern.MatchString(got) || got == inv || w.Body.String() != got {
			t.Fatalf("非法 trace-id %q 未正确生成: got=%s", inv, got)
		}
	}

	if TraceIDFromContext(context.Background()) != "" {
		t.Fatal("空 ctx 应返回空 trace_id")
	}
	// newTraceID 直接生成检查格式
	id := newTraceID()
	if len(id) != 32 || !traceIDPattern.MatchString(id) {
		t.Fatalf("newTraceID 生成格式异常: %s", id)
	}
}

func TestWriteErrorStatusMapping(t *testing.T) {
	cases := []struct {
		err      error
		wantCode int
		wantType string
	}{
		{errorpkg.NewBusinessRuleError("业务错误", "cause"), 400, "BusinessRuleError"},
		{errorpkg.NewUnauthorizedError("未认证", "cause"), 401, "UnauthorizedError"},
		{errorpkg.NewForbiddenError("无权限", "cause"), 403, "ForbiddenError"},
		{errorpkg.NewNotFoundError("不存在", "cause"), 404, "NotFoundError"},
		{errorpkg.NewValidationError("参数错", "cause"), 422, "ValidationError"},
		{errorpkg.NewRateLimitError("限速", "cause"), 429, "RateLimitError"},
		{errorpkg.NewInternalError("secret internal cause"), 500, "InternalError"},
		{errorpkg.NewDependencyError("secret dep cause"), 502, "DependencyError"},
		{errorpkg.NewDependencyTimeoutError("secret timeout cause"), 504, "DependencyTimeoutError"},
		{errors.New("raw unknown error secret"), 500, "InternalError"},
	}
	for _, tc := range cases {
		r := newStandaloneEngine()
		r.POST("/err", func(c *gin.Context) { WriteError(c, tc.err) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/err", nil))
		if w.Code != tc.wantCode {
			t.Fatalf("期望 %d 实际 %d", tc.wantCode, w.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("响应非 JSON: %s", w.Body.String())
		}
		if body["status"] != tc.wantType || body["message"] == "" || len(body) != 2 {
			t.Fatalf("响应字段不符: %v", body)
		}
		if strings.Contains(w.Body.String(), "cause") || strings.Contains(w.Body.String(), "secret") {
			t.Fatalf("响应泄露了 Cause: %s", w.Body.String())
		}
	}

	// 未知 Type 兜底 500
	if got := statusCodeForType(errorpkg.Type(999)); got != http.StatusInternalServerError {
		t.Fatalf("未知错误类型应映射 500，实际 %d", got)
	}
}

type mockPermChecker struct {
	fn    func(ctx context.Context, secretKey string, perms ...string) error
	calls int
}

func (m *mockPermChecker) CheckPerms(ctx context.Context, secretKey string, perms ...string) error {
	m.calls++
	return m.fn(ctx, secretKey, perms...)
}

func TestAuthMiddlewareBehavior(t *testing.T) {
	for _, badHeader := range []string{"", "Basic abc", "Bearer", "Bearer a b", "bearer "} {
		mc := &mockPermChecker{}
		r := newStandaloneEngine()
		handlerRan := false
		r.POST("/p", AuthMiddleware(mc, "p1"), func(c *gin.Context) { handlerRan = true; c.Status(200) })
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/p", nil)
		if badHeader != "" {
			req.Header.Set("Authorization", badHeader)
		}
		r.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized || mc.calls != 0 || handlerRan {
			t.Fatalf("非法头 %q 应 401 且不调用 checker/handler", badHeader)
		}
		if w.Header().Get(TraceHeader) == "" {
			t.Fatal("TraceMiddleware 应先于 Auth 运行并在响应头带 trace-id")
		}
	}

	// 合法头 + nil checker
	rNil := newStandaloneEngine()
	rNil.POST("/p", AuthMiddleware(nil), func(c *gin.Context) { c.Status(200) })
	wNil := httptest.NewRecorder()
	reqNil := httptest.NewRequest(http.MethodPost, "/p", nil)
	reqNil.Header.Set("Authorization", "bearer sk-ok")
	rNil.ServeHTTP(wNil, reqNil)
	if wNil.Code != http.StatusInternalServerError {
		t.Fatalf("nil checker 应返回 500，实际 %d", wNil.Code)
	}

	// 合法请求放行到后续 handler，且 checker 收到错误时透传 WriteError
	mc := &mockPermChecker{fn: func(ctx context.Context, secretKey string, perms ...string) error {
		if secretKey != "sk-ok" || len(perms) != 1 || perms[0] != "p1" {
			t.Fatalf("透传参数不符: %s %v", secretKey, perms)
		}
		return errorpkg.NewForbiddenError("用户无此接口权限", "hidden reason")
	}}
	rOK := newStandaloneEngine()
	rOK.POST("/p", AuthMiddleware(mc, "p1"), func(c *gin.Context) { c.Status(200) })
	wOK := httptest.NewRecorder()
	reqOK := httptest.NewRequest(http.MethodPost, "/p", nil)
	reqOK.Header.Set("Authorization", "  bearer   sk-ok  ")
	rOK.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusForbidden || wOK.Body.String() != `{"status":"ForbiddenError","message":"用户无此接口权限"}` {
		t.Fatalf("403 透传响应不符: %d %s", wOK.Code, wOK.Body.String())
	}

	// 放行分支（AuthMiddleware 在 TraceMiddleware 之前单独挂载时 ctx 无 trace-id 的分支）
	mcPass := &mockPermChecker{fn: func(context.Context, string, ...string) error { return nil }}
	rPass := gin.New()
	rPass.POST("/p", AuthMiddleware(mcPass, "p"), func(c *gin.Context) { c.JSON(200, gin.H{"ok": true}) })
	wPass := httptest.NewRecorder()
	reqPass := httptest.NewRequest(http.MethodPost, "/p", nil)
	reqPass.Header.Set("Authorization", "Bearer sk")
	rPass.ServeHTTP(wPass, reqPass)
	if wPass.Code != http.StatusOK || mcPass.calls != 1 {
		t.Fatalf("无 trace-id 上下文中放行失败: %d calls=%d", wPass.Code, mcPass.calls)
	}

}

func TestParseBearerTokenHelper(t *testing.T) {
	if tok, ok := parseBearerToken("bEaReR abc"); !ok || tok != "abc" {
		t.Fatalf("混合大小写 Bearer 解析失败: %q %v", tok, ok)
	}
	if _, ok := parseBearerToken("   "); ok {
		t.Fatal("纯空白头不应通过")
	}
}
