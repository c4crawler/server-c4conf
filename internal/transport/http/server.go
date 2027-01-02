package http

import (
	"context"
	"fmt"
	"log/slog"
	nethttp "net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// Server 包装 HTTP 服务，提供启动与优雅退出能力。
type Server struct {
	srv *nethttp.Server
}

// NewEngine 创建装配好中间件与 /health 的 gin 引擎。
func NewEngine(logger *slog.Logger) *gin.Engine {
	engine := gin.New()
	engine.Use(TraceMiddleware(), AccessLogMiddleware(logger), RecoveryMiddleware(logger))
	engine.GET("/health", func(c *gin.Context) {
		c.JSON(nethttp.StatusOK, gin.H{"status": "OK"})
	})
	return engine
}

// NewServer 创建 HTTP 服务实例，监听端口 port。
func NewServer(port int, handler nethttp.Handler) *Server {
	return &Server{
		srv: &nethttp.Server{
			Addr:              fmt.Sprintf(":%d", port),
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
		},
	}
}

// ListenAndServe 启动监听，关闭时返回 http.ErrServerClosed。
func (s *Server) ListenAndServe() error {
	return s.srv.ListenAndServe()
}

// Shutdown 在给定 context 超时范围内优雅关闭服务。
func (s *Server) Shutdown(ctx context.Context) error {
	return s.srv.Shutdown(ctx)
}
