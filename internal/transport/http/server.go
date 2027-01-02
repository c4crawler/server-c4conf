package http

import (
	"log/slog"
	nethttp "net/http"

	"github.com/gin-gonic/gin"

	"github.com/c4forge/server-c4conf/pkg/ginutil"
)

// NewEngine 创建本项目默认的 gin 引擎：挂载通用中间件链与 /health 接口。
func NewEngine(logger *slog.Logger) *gin.Engine {
	engine := gin.New()
	engine.Use(ginutil.TraceMiddleware(), ginutil.AccessLogMiddleware(logger), ginutil.RecoveryMiddleware(logger))
	engine.GET("/health", func(c *gin.Context) {
		c.JSON(nethttp.StatusOK, gin.H{"status": "OK"})
	})
	return engine
}
