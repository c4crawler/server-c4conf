// Package handler 实现 conf 业务的 HTTP 接口，只做参数校验、调用 service、组装响应。
package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"

	"github.com/c4forge/server-c4conf/internal/conf/entity"
	errorpkg "github.com/c4forge/server-c4conf/pkg/error"
	"github.com/c4forge/server-c4conf/pkg/ginutil"
)

// ConfService handler 依赖的业务接口，由 service.ConfService 实现。
type ConfService interface {
	UpdateConf(ctx context.Context, mainKey string, conf map[string]any) (map[string]any, error)
	GetConf(ctx context.Context, mainKey string) (map[string]any, error)
	PatchUpdateConf(ctx context.Context, mainKey string, patch map[string]any) (map[string]any, error)
	GetConfByKey(ctx context.Context, mainKey, key string) (entity.KeyValue, error)
}

// Handler conf 模块 HTTP handler。
type Handler struct {
	svc      ConfService
	validate *validator.Validate
}

// NewHandler 创建 Handler。
func NewHandler(svc ConfService) *Handler {
	return &Handler{svc: svc, validate: validator.New()}
}

// RegisterRoutes 注册 4 个配置接口路由，并按接口声明的权限挂载鉴权中间件。
// authMW 由上层（main）注入具体鉴权实现；若为 nil 则默认拒绝访问（fail-closed），避免误暴露业务接口。
func (h *Handler) RegisterRoutes(r gin.IRoutes, authMW func(perms ...string) gin.HandlerFunc) {
	if authMW == nil {
		authMW = func(...string) gin.HandlerFunc {
			return func(c *gin.Context) {
				ginutil.WriteError(c, errorpkg.NewInternalError("auth middleware is not configured"))
			}
		}
	}

	r.POST("/api/conf/update_conf", authMW("c4conf.add_conf", "c4conf.change_conf"), h.UpdateConf)
	r.POST("/api/conf/get_conf", authMW("c4conf.view_conf"), h.GetConf)
	r.POST("/api/conf/patch_update_conf", authMW("c4conf.change_conf"), h.PatchUpdateConf)
	r.POST("/api/conf/get_conf_by_key", authMW("c4conf.view_conf"), h.GetConfByKey)
}

// UpdateConf POST /api/conf/update_conf。
func (h *Handler) UpdateConf(c *gin.Context) {
	var req confRequest
	if err := h.decodeAndValidate(c, &req); err != nil {
		ginutil.WriteError(c, err)
		return
	}
	if err := validateMainKeyText(req.MainKey); err != nil {
		ginutil.WriteError(c, err)
		return
	}
	conf, err := parseConfObject(req.Conf)
	if err != nil {
		ginutil.WriteError(c, err)
		return
	}
	res, err := h.svc.UpdateConf(c.Request.Context(), req.MainKey, conf)
	if err != nil {
		ginutil.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// GetConf POST /api/conf/get_conf。
func (h *Handler) GetConf(c *gin.Context) {
	var req mainKeyRequest
	if err := h.decodeAndValidate(c, &req); err != nil {
		ginutil.WriteError(c, err)
		return
	}
	if err := validateMainKeyText(req.MainKey); err != nil {
		ginutil.WriteError(c, err)
		return
	}
	res, err := h.svc.GetConf(c.Request.Context(), req.MainKey)
	if err != nil {
		ginutil.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// PatchUpdateConf POST /api/conf/patch_update_conf。
func (h *Handler) PatchUpdateConf(c *gin.Context) {
	var req confRequest
	if err := h.decodeAndValidate(c, &req); err != nil {
		ginutil.WriteError(c, err)
		return
	}
	if err := validateMainKeyText(req.MainKey); err != nil {
		ginutil.WriteError(c, err)
		return
	}
	conf, err := parseConfObject(req.Conf)
	if err != nil {
		ginutil.WriteError(c, err)
		return
	}
	res, err := h.svc.PatchUpdateConf(c.Request.Context(), req.MainKey, conf)
	if err != nil {
		ginutil.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// GetConfByKey POST /api/conf/get_conf_by_key。
func (h *Handler) GetConfByKey(c *gin.Context) {
	var req keyRequest
	if err := h.decodeAndValidate(c, &req); err != nil {
		ginutil.WriteError(c, err)
		return
	}
	if err := validateMainKeyText(req.MainKey); err != nil {
		ginutil.WriteError(c, err)
		return
	}
	if strings.TrimSpace(req.Key) == "" {
		ginutil.WriteError(c, errorpkg.NewValidationError("key 不能为空或全为空白字符", "blank key"))
		return
	}
	kv, err := h.svc.GetConfByKey(c.Request.Context(), req.MainKey, req.Key)
	if err != nil {
		ginutil.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, kv)
}

type confRequest struct {
	MainKey string          `json:"main_key" validate:"required,min=1,max=64"`
	Conf    json.RawMessage `json:"conf"`
}

type mainKeyRequest struct {
	MainKey string `json:"main_key" validate:"required,min=1,max=64"`
}

type keyRequest struct {
	MainKey string `json:"main_key" validate:"required,min=1,max=64"`
	Key     string `json:"key" validate:"required,min=1,max=128"`
}

func (h *Handler) decodeAndValidate(c *gin.Context, target any) error {
	if err := json.NewDecoder(c.Request.Body).Decode(target); err != nil {
		return errorpkg.NewValidationError("请求体必须为合法 JSON", err.Error())
	}
	if err := h.validate.Struct(target); err != nil {
		return errorpkg.NewValidationError("请求参数校验失败", err.Error())
	}
	return nil
}

func validateMainKeyText(mainKey string) error {
	if strings.TrimSpace(mainKey) == "" || utf8.RuneCountInString(mainKey) > 64 {
		return errorpkg.NewValidationError("main_key 长度须为 1~64 个非空白字符", "invalid main_key content")
	}
	return nil
}

func parseConfObject(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, errorpkg.NewValidationError("conf 为必填项且必须为 JSON 对象", "empty conf")
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		cause := "conf must be a non-null json object"
		if err != nil {
			cause = err.Error()
		}
		return nil, errorpkg.NewValidationError("conf 必须为 JSON 对象", cause)
	}
	return m, nil
}
