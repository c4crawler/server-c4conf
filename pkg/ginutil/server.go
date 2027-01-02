package ginutil

import (
	"context"
	"fmt"
	nethttp "net/http"
	"time"
)

// Server 包装 HTTP 服务，提供启动与优雅退出能力。
type Server struct {
	srv *nethttp.Server
}

// NewServer 创建 HTTP 服务实例，监听端口 port（ReadHeaderTimeout 固定 5 秒）。
func NewServer(port int, handler nethttp.Handler) *Server {
	return &Server{
		srv: &nethttp.Server{
			Addr:              fmt.Sprintf(":%d", port),
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
		},
	}
}

// ListenAndServe 启动监听，主动关闭时返回 net/http.ErrServerClosed。
func (s *Server) ListenAndServe() error {
	return s.srv.ListenAndServe()
}

// Shutdown 在给定 context 超时范围内优雅关闭服务。
func (s *Server) Shutdown(ctx context.Context) error {
	return s.srv.Shutdown(ctx)
}
