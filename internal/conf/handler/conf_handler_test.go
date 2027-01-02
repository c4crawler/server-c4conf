package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/c4forge/server-c4conf/internal/conf/entity"
	transporthttp "github.com/c4forge/server-c4conf/internal/transport/http"
	errorpkg "github.com/c4forge/server-c4conf/pkg/error"
	"github.com/c4forge/server-c4conf/pkg/ginutil"
)

type fakeConfService struct {
	updateFn   func(string, map[string]any) (map[string]any, error)
	getFn      func(string) (map[string]any, error)
	patchFn    func(string, map[string]any) (map[string]any, error)
	getByKeyFn func(string, string) (entity.KeyValue, error)
	calls      int
}

func (f *fakeConfService) UpdateConf(_ context.Context, mainKey string, conf map[string]any) (map[string]any, error) {
	f.calls++
	return f.updateFn(mainKey, conf)
}

func (f *fakeConfService) GetConf(_ context.Context, mainKey string) (map[string]any, error) {
	f.calls++
	return f.getFn(mainKey)
}

func (f *fakeConfService) PatchUpdateConf(_ context.Context, mainKey string, patch map[string]any) (map[string]any, error) {
	f.calls++
	return f.patchFn(mainKey, patch)
}

func (f *fakeConfService) GetConfByKey(_ context.Context, mainKey, key string) (entity.KeyValue, error) {
	f.calls++
	return f.getByKeyFn(mainKey, key)
}

type fakePermChecker struct {
	fn    func(secretKey string, perms []string) error
	calls int
}

func (f *fakePermChecker) CheckPerms(_ context.Context, secretKey string, perms ...string) error {
	f.calls++
	if f.fn != nil {
		return f.fn(secretKey, perms)
	}
	return nil
}

func setupRouter(svc ConfService, checker ginutil.PermChecker) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := transporthttp.NewEngine(slog.New(slog.NewTextHandler(io.Discard, nil)))
	h := NewHandler(svc)
	h.RegisterRoutes(r, func(perms ...string) gin.HandlerFunc {
		return ginutil.AuthMiddleware(checker, perms...)
	})
	return r
}

func doPost(r *gin.Engine, path, body string) *httptest.ResponseRecorder {
	return doPostWithHeader(r, path, body, "Bearer valid-test-key")
}

func doPostWithHeader(r *gin.Engine, path, body, authHeader string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	r.ServeHTTP(w, req)
	return w
}

func TestFourEndpointsHappyPath(t *testing.T) {
	svc := &fakeConfService{
		updateFn: func(mainKey string, conf map[string]any) (map[string]any, error) {
			if mainKey != "app1" {
				t.Fatalf("update 入参不符: %s %v", mainKey, conf)
			}
			return conf, nil
		},
		getFn: func(mainKey string) (map[string]any, error) {
			return map[string]any{"from": mainKey}, nil
		},
		patchFn: func(_ string, patch map[string]any) (map[string]any, error) {
			merged := map[string]any{"old": true}
			for k, v := range patch {
				merged[k] = v
			}
			return merged, nil
		},
		getByKeyFn: func(_, key string) (entity.KeyValue, error) {
			if key == "nilv" {
				return entity.KeyValue{Value: nil}, nil
			}
			return entity.KeyValue{Value: 42}, nil
		},
	}
	r := setupRouter(svc, &fakePermChecker{})

	cases := []struct {
		path string
		body string
		want string
	}{
		{"/api/conf/update_conf", `{"main_key":"app1","conf":{"a":1}}`, `{"a":1}`},
		{"/api/conf/update_conf", `{"main_key":"app1","conf":{}}`, `{}`},
		{"/api/conf/get_conf", `{"main_key":"app1"}`, `{"from":"app1"}`},
		{"/api/conf/patch_update_conf", `{"main_key":"app1","conf":{"b":2}}`, `{"old":true,"b":2}`},
		{"/api/conf/get_conf_by_key", `{"main_key":"app1","key":"timeout"}`, `{"value":42}`},
		{"/api/conf/get_conf_by_key", `{"main_key":"app1","key":"nilv"}`, `{"value":null}`},
	}
	for _, tc := range cases {
		w := doPost(r, tc.path, tc.body)
		if w.Code != http.StatusOK || !jsonSemanticEqual(t, w.Body.Bytes(), []byte(tc.want)) {
			t.Fatalf("%s 响应不符: code=%d body=%s want=%s", tc.path, w.Code, w.Body.String(), tc.want)
		}
	}
	if w := doPost(r, "/api/conf/get_conf_by_key", `{"main_key":"app1","key":"nilv"}`); strings.TrimSpace(w.Body.String()) != `{"value":null}` {
		t.Fatalf("值为 null 的响应应输出 {\"value\":null}，实际: %s", w.Body.String())
	}
}

func TestInvalidRequestsReturn422AndSkipService(t *testing.T) {
	svc := &fakeConfService{}
	r := setupRouter(svc, &fakePermChecker{})
	longKey := strings.Repeat("中", 65)

	bodies := []string{
		``,
		`{not-json`,
		`{}`,
		`{"main_key":""}`,
		`{"main_key":"   "}`,
		`{"main_key":"` + longKey + `"}`,
	}
	for _, body := range bodies {
		w := doPost(r, "/api/conf/get_conf", body)
		assert422(t, w)
	}

	confBadBodies := []string{
		`{"main_key":"ok"}`,
		`{"main_key":"ok","conf":null}`,
		`{"main_key":"ok","conf":[1,2]}`,
		`{"main_key":"ok","conf":"str"}`,
		`{"main_key":"ok","conf":123}`,
		`{"main_key":"ok","conf":true}`,
		`{"main_key":123,"conf":{"a":1}}`,
	}
	for _, path := range []string{"/api/conf/update_conf", "/api/conf/patch_update_conf"} {
		for _, body := range confBadBodies {
			w := doPost(r, path, body)
			assert422(t, w)
		}
	}

	for _, body := range []string{
		`{"main_key":"ok"}`,
		`{"main_key":"ok","key":""}`,
		`{"main_key":"ok","key":"   "}`,
		`{"main_key":"ok","key":123}`,
		`{"main_key":"ok","key":"` + strings.Repeat("k", 129) + `"}`,
	} {
		w := doPost(r, "/api/conf/get_conf_by_key", body)
		assert422(t, w)
	}

	if svc.calls != 0 {
		t.Fatalf("参数非法时不应调用 service，实际调用 %d 次", svc.calls)
	}
}

func TestServiceErrorsMappedCorrectly(t *testing.T) {
	svc := &fakeConfService{
		getFn: func(string) (map[string]any, error) {
			return nil, errorpkg.NewNotFoundError("配置不存在", "sql: no rows in result set")
		},
		getByKeyFn: func(string, string) (entity.KeyValue, error) {
			return entity.KeyValue{}, errorpkg.NewDependencyError("dial tcp 10.1.2.3:5432 refused; password=secret")
		},
		updateFn: func(string, map[string]any) (map[string]any, error) {
			return nil, errorpkg.NewDependencyTimeoutError("context deadline exceeded")
		},
		patchFn: func(string, map[string]any) (map[string]any, error) {
			return nil, context.Canceled // 非 pkg/error 错误
		},
	}
	r := setupRouter(svc, &fakePermChecker{})

	w := doPost(r, "/api/conf/get_conf", `{"main_key":"nope"}`)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"status":"NotFoundError"`) || strings.Contains(w.Body.String(), "no rows") {
		t.Fatalf("404 响应不符: %d %s", w.Code, w.Body.String())
	}

	w = doPost(r, "/api/conf/get_conf_by_key", `{"main_key":"k","key":"a"}`)
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "依赖服务暂不可用") || strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "10.1.2.3") {
		t.Fatalf("502 不应泄露 Cause: %d %s", w.Code, w.Body.String())
	}

	w = doPost(r, "/api/conf/update_conf", `{"main_key":"k","conf":{"a":1}}`)
	if w.Code != http.StatusGatewayTimeout || !strings.Contains(w.Body.String(), "DependencyTimeoutError") {
		t.Fatalf("504 响应不符: %d %s", w.Code, w.Body.String())
	}

	w = doPost(r, "/api/conf/patch_update_conf", `{"main_key":"k","conf":{"a":1}}`)
	if w.Code != http.StatusInternalServerError || strings.TrimSpace(w.Body.String()) != `{"status":"InternalError","message":"系统异常"}` {
		t.Fatalf("未知错误兜底 500 不符: %d %s", w.Code, w.Body.String())
	}
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil || len(m) != 2 {
		t.Fatalf("响应只应包含 status 和 message 两个字段: %s", w.Body.String())
	}
}

func jsonSemanticEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var va, vb any
	if err := json.Unmarshal(a, &va); err != nil {
		t.Fatalf("左侧非合法 JSON: %s (%v)", string(a), err)
	}
	if err := json.Unmarshal(b, &vb); err != nil {
		t.Fatalf("右侧非合法 JSON: %s (%v)", string(b), err)
	}
	ba, _ := json.Marshal(va)
	bb, _ := json.Marshal(vb)
	return bytes.Equal(ba, bb)
}

func assert422(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `"status":"ValidationError"`) {
		t.Fatalf("期望 422 ValidationError，实际 code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestRoutePermissionDeclarations(t *testing.T) {
	// 模拟持有部分权限的用户，检查中间件是否传入了正确的权限声明
	cases := []struct {
		name      string
		held      map[string]bool // 用户拥有的权限
		path      string
		body      string
		wantCode  int
		wantPerms []string
	}{
		{"update拥有两项权限", map[string]bool{"c4conf.add_conf": true, "c4conf.change_conf": true}, "/api/conf/update_conf", `{"main_key":"k","conf":{"a":1}}`, http.StatusOK, []string{"c4conf.add_conf", "c4conf.change_conf"}},
		{"update仅有add不足", map[string]bool{"c4conf.add_conf": true}, "/api/conf/update_conf", `{"main_key":"k","conf":{"a":1}}`, http.StatusForbidden, []string{"c4conf.add_conf", "c4conf.change_conf"}},
		{"update仅有change不足", map[string]bool{"c4conf.change_conf": true}, "/api/conf/update_conf", `{"main_key":"k","conf":{"a":1}}`, http.StatusForbidden, []string{"c4conf.add_conf", "c4conf.change_conf"}},
		{"patch仅有change即可", map[string]bool{"c4conf.change_conf": true}, "/api/conf/patch_update_conf", `{"main_key":"k","conf":{"b":2}}`, http.StatusOK, []string{"c4conf.change_conf"}},
		{"patch仅有add不足", map[string]bool{"c4conf.add_conf": true}, "/api/conf/patch_update_conf", `{"main_key":"k","conf":{"b":2}}`, http.StatusForbidden, []string{"c4conf.change_conf"}},
		{"get需要view", map[string]bool{"c4conf.view_conf": true}, "/api/conf/get_conf", `{"main_key":"k"}`, http.StatusOK, []string{"c4conf.view_conf"}},
		{"get缺少view拒绝", map[string]bool{"c4conf.change_conf": true}, "/api/conf/get_conf", `{"main_key":"k"}`, http.StatusForbidden, []string{"c4conf.view_conf"}},
		{"getByKey需要view", map[string]bool{"c4conf.view_conf": true}, "/api/conf/get_conf_by_key", `{"main_key":"k","key":"a"}`, http.StatusOK, []string{"c4conf.view_conf"}},
		{"getByKey缺少view拒绝", map[string]bool{}, "/api/conf/get_conf_by_key", `{"main_key":"k","key":"a"}`, http.StatusForbidden, []string{"c4conf.view_conf"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeConfService{
				updateFn:   func(string, map[string]any) (map[string]any, error) { return map[string]any{"a": 1}, nil },
				getFn:      func(string) (map[string]any, error) { return map[string]any{"a": 1}, nil },
				patchFn:    func(_ string, p map[string]any) (map[string]any, error) { return p, nil },
				getByKeyFn: func(string, string) (entity.KeyValue, error) { return entity.KeyValue{Value: 1}, nil },
			}
			var lastPerms []string
			checker := &fakePermChecker{fn: func(key string, perms []string) error {
				if key != "valid-test-key" {
					return errorpkg.NewUnauthorizedError("认证失败", "bad key")
				}
				lastPerms = perms
				for _, p := range perms {
					if !tc.held[p] {
						return errorpkg.NewForbiddenError("用户无此接口权限", "missing "+p)
					}
				}
				return nil
			}}
			r := setupRouter(svc, checker)

			w := doPost(r, tc.path, tc.body)
			if w.Code != tc.wantCode {
				t.Fatalf("状态码期望 %d，实际 %d body=%s", tc.wantCode, w.Code, w.Body.String())
			}
			if strings.Join(lastPerms, ",") != strings.Join(tc.wantPerms, ",") {
				t.Fatalf("路由声明权限不符: got %v want %v", lastPerms, tc.wantPerms)
			}
			if tc.wantCode != http.StatusOK {
				if w.Body.String() == "" || strings.Contains(w.Body.String(), "missing ") {
					t.Fatalf("403 响应不应包含 Cause 或为空: %s", w.Body.String())
				}
				if svc.calls != 0 {
					t.Fatalf("鉴权失败不应调用业务 service，实际调用 %d 次", svc.calls)
				}
			}
		})
	}
}

func TestUnauthenticatedBeatsValidationAndNilMiddlewareFailsClosed(t *testing.T) {
	svc := &fakeConfService{}
	checker := &fakePermChecker{fn: func(string, []string) error {
		return errorpkg.NewUnauthorizedError("认证失败", "unknown secret")
	}}
	r := setupRouter(svc, checker)

	// 无 token 且请求体非法：返回 401 而非 422
	w := doPostWithHeader(r, "/api/conf/update_conf", "{broken-json", "")
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"status":"UnauthorizedError"`) {
		t.Fatalf("未认证非法请求应返回 401，实际 %d %s", w.Code, w.Body.String())
	}
	// 错误 secret_key：返回 401 且不调用业务 service
	w = doPostWithHeader(r, "/api/conf/get_conf", `{"main_key":"k"}`, "Bearer bad-secret")
	if w.Code != http.StatusUnauthorized || svc.calls != 0 {
		t.Fatalf("错误凭证应返回 401 且不调业务 service: code=%d calls=%d", w.Code, svc.calls)
	}

	// nil authMW 时 fail-closed，不暴露业务接口
	r2 := transporthttp.NewEngine(slog.New(slog.NewTextHandler(io.Discard, nil)))
	NewHandler(svc).RegisterRoutes(r2, nil)
	w2 := doPost(r2, "/api/conf/get_conf", `{"main_key":"k"}`)
	if w2.Code == http.StatusOK || svc.calls != 0 {
		t.Fatalf("nil 鉴权中间件时接口必须拒绝访问: code=%d calls=%d", w2.Code, svc.calls)
	}
}

func TestHealthEndpointWithoutAuth(t *testing.T) {
	r := setupRouter(&fakeConfService{}, &fakePermChecker{fn: func(string, []string) error {
		t.Fatal("健康检查不应触发权限检测器")
		return nil
	}})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health", nil))
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"status":"OK"}` {
		t.Fatalf("无凭证访问 /health 应返回 200 OK: code=%d body=%s", w.Code, w.Body.String())
	}
}
