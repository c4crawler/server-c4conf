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
	errorpkg "github.com/c4forge/server-c4conf/internal/platform/error"
	transporthttp "github.com/c4forge/server-c4conf/internal/transport/http"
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

func setupRouter(svc ConfService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := transporthttp.NewEngine(slog.New(slog.NewTextHandler(io.Discard, nil)))
	h := NewHandler(svc)
	h.RegisterRoutes(r)
	return r
}

func doPost(r *gin.Engine, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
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
	r := setupRouter(svc)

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
	r := setupRouter(svc)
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
			return nil, context.Canceled // 非 platform/error 错误
		},
	}
	r := setupRouter(svc)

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
