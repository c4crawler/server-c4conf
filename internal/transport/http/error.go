package http

import (
	"errors"
	"log/slog"
	nethttp "net/http"

	"github.com/gin-gonic/gin"

	errorpkg "github.com/c4forge/server-c4conf/internal/platform/error"
)

type errorBody struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

// WriteError 将错误转换为统一 HTTP 错误响应；Cause 只写日志，绝不返回给客户端。
func WriteError(c *gin.Context, err error) {
	var appErr *errorpkg.Error
	if !errors.As(err, &appErr) {
		appErr = errorpkg.NewInternalError(err.Error())
	}

	status := statusCodeForType(appErr.Type)
	ctx := c.Request.Context()
	traceID := TraceIDFromContext(ctx)
	if status >= nethttp.StatusInternalServerError {
		slog.ErrorContext(ctx, "http request failed",
			"trace_id", traceID,
			"error_type", appErr.Type.String(),
			"cause", appErr.Cause,
		)
	}

	c.Abort()
	c.JSON(status, errorBody{Status: appErr.Type.String(), Message: appErr.Message})
}

func statusCodeForType(t errorpkg.Type) int {
	switch t {
	case errorpkg.TypeBusinessRule:
		return nethttp.StatusBadRequest
	case errorpkg.TypeUnauthorized:
		return nethttp.StatusUnauthorized
	case errorpkg.TypeForbidden:
		return nethttp.StatusForbidden
	case errorpkg.TypeNotFound:
		return nethttp.StatusNotFound
	case errorpkg.TypeValidation:
		return nethttp.StatusUnprocessableEntity
	case errorpkg.TypeRateLimit:
		return nethttp.StatusTooManyRequests
	case errorpkg.TypeInternal:
		return nethttp.StatusInternalServerError
	case errorpkg.TypeDependency:
		return nethttp.StatusBadGateway
	case errorpkg.TypeDependencyTimeout:
		return nethttp.StatusGatewayTimeout
	default:
		return nethttp.StatusInternalServerError
	}
}
