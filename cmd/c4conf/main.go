package main

import (
	"context"
	"errors"
	"log/slog"
	nethttp "net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib" // 注册 pgx stdlib 驱动，sqlx driver 名为 pgx
	"github.com/jmoiron/sqlx"

	"github.com/c4forge/server-c4conf/internal/conf/handler"
	postgresrepo "github.com/c4forge/server-c4conf/internal/conf/repo/impl/postgres"
	"github.com/c4forge/server-c4conf/internal/conf/service"
	"github.com/c4forge/server-c4conf/internal/platform/config"
	transporthttp "github.com/c4forge/server-c4conf/internal/transport/http"
)

const (
	dbPingTimeout      = 5 * time.Second
	shutdownTimeout    = 10 * time.Second
	maxOpenConnections = 25
	maxIdleConnections = 5
)

func main() {
	os.Exit(run())
}

func run() int {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("配置加载失败", "err", err)
		return 1
	}

	logger, err := config.NewLogger(cfg.Logging, os.Stdout)
	if err != nil {
		slog.Error("日志初始化失败", "err", err)
		return 1
	}
	slog.SetDefault(logger)

	db, err := sqlx.Open("pgx", cfg.PostgreSQL.DSN())
	if err != nil {
		logger.Error("初始化数据库连接池失败", "err", err)
		return 1
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			logger.Error("关闭数据库连接失败", "err", closeErr)
		}
	}()
	db.SetMaxOpenConns(maxOpenConnections)
	db.SetMaxIdleConns(maxIdleConnections)

	pingCtx, cancelPing := context.WithTimeout(context.Background(), dbPingTimeout)
	err = db.PingContext(pingCtx)
	cancelPing()
	if err != nil {
		logger.Error("数据库连通性检查失败",
			"host", cfg.PostgreSQL.Host, "port", cfg.PostgreSQL.Port, "db", cfg.PostgreSQL.DB, "err", err)
		return 1
	}

	gin.SetMode(gin.ReleaseMode)
	repoImpl := postgresrepo.NewConfRepo(db)
	svc := service.NewConfService(repoImpl)
	h := handler.NewHandler(svc)

	engine := transporthttp.NewEngine(logger)
	h.RegisterRoutes(engine)
	srv := transporthttp.NewServer(cfg.HTTP.Port, engine)

	logger.Info("服务启动正常，开始监听 HTTP 请求", "port", cfg.HTTP.Port)
	serverErrCh := make(chan error, 1)
	go func() {
		serverErrCh <- srv.ListenAndServe()
	}()

	sigCtx, stopSignal := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignal()

	select {
	case serveErr := <-serverErrCh:
		if !errors.Is(serveErr, nethttp.ErrServerClosed) {
			logger.Error("HTTP 服务异常退出", "err", serveErr)
			return 1
		}
		return 0
	case <-sigCtx.Done():
		logger.Info("收到退出信号，开始优雅停机")
		shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
		shutdownErr := srv.Shutdown(shutdownCtx)
		cancelShutdown()
		if shutdownErr != nil {
			logger.Error("HTTP 服务优雅停机失败", "err", shutdownErr)
			return 1
		}
		logger.Info("HTTP 服务已停止接收新请求并完成存量处理")
		return 0
	}
}
