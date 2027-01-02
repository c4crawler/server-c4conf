// Package config 提供集中式配置结构体、加载、覆盖与启动校验。
package config

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/spf13/viper"
)

// DefaultDir 默认配置文件目录。
const DefaultDir = "configs"

// Config 服务总配置。
type Config struct {
	Logging    LoggingConfig    `mapstructure:"logging"`
	HTTP       HTTPConfig       `mapstructure:"http"`
	PostgreSQL PostgreSQLConfig `mapstructure:"postgresql"`
}

// LoggingConfig 日志配置。
type LoggingConfig struct {
	Level  string `mapstructure:"level"`
	Format string `mapstructure:"format"`
}

// HTTPConfig HTTP 服务配置。
type HTTPConfig struct {
	Port int `mapstructure:"port"`
}

// PostgreSQLConfig PostgreSQL 连接配置。
type PostgreSQLConfig struct {
	Host     string `mapstructure:"host"`
	Port     int    `mapstructure:"port"`
	DB       string `mapstructure:"db"`
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`
}

// NewLogger 按日志配置构建输出到 w（为 nil 时输出到 stdout）的 slog.Logger。
func NewLogger(cfg LoggingConfig, w io.Writer) (*slog.Logger, error) {
	if w == nil {
		w = os.Stdout
	}
	var level slog.Level
	switch strings.ToLower(cfg.Level) {
	case "debug":
		level = slog.LevelDebug
	case "info", "":
		level = slog.LevelInfo
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		return nil, fmt.Errorf("非法日志级别: %s", cfg.Level)
	}

	opts := &slog.HandlerOptions{Level: level}
	switch cfg.Format {
	case "json":
		return slog.New(slog.NewJSONHandler(w, opts)), nil
	case "text", "":
		return slog.New(slog.NewTextHandler(w, opts)), nil
	default:
		return nil, fmt.Errorf("非法日志格式: %s", cfg.Format)
	}
}

// DSN 返回 pgx 可识别的连接串，禁止将返回值写入日志。
func (c PostgreSQLConfig) DSN() string {
	return fmt.Sprintf(
		"host=%s port=%d dbname=%s user=%s password=%s sslmode=disable",
		c.Host, c.Port, c.DB, c.Username, c.Password,
	)
}

// Load 按环境变量 ENV 从默认目录加载配置。
func Load() (*Config, error) {
	return LoadFrom(os.Getenv("ENV"), DefaultDir)
}

// LoadFrom 从指定目录加载 <env>.yaml，优先级：环境变量 > 配置文件 > 默认值。
func LoadFrom(env, dir string) (*Config, error) {
	if strings.TrimSpace(env) == "" {
		return nil, fmt.Errorf("环境变量 ENV 不能为空")
	}

	v := viper.New()
	v.SetConfigName(env)
	v.SetConfigType("yaml")
	v.AddConfigPath(dir)

	v.SetDefault("logging.level", "info")
	v.SetDefault("logging.format", "text")
	v.SetDefault("postgresql.port", 5432)

	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	for _, key := range []string{
		"logging.level", "logging.format", "http.port",
		"postgresql.host", "postgresql.port", "postgresql.db",
		"postgresql.username", "postgresql.password",
	} {
		if err := v.BindEnv(key); err != nil {
			return nil, fmt.Errorf("绑定环境变量失败 key=%s: %w", key, err)
		}
	}

	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("读取配置文件失败 env=%s: %w", env, err)
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("解析配置失败: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Validate 校验关键配置合法性。
func (c *Config) Validate() error {
	switch c.Logging.Format {
	case "text", "json":
	default:
		return fmt.Errorf("非法日志格式 logging.format=%q，仅支持 text 或 json", c.Logging.Format)
	}
	switch strings.ToLower(c.Logging.Level) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("非法日志级别 logging.level=%q", c.Logging.Level)
	}
	if c.HTTP.Port < 1 || c.HTTP.Port > 65535 {
		return fmt.Errorf("非法 HTTP 端口 http.port=%d，须在 1~65535 之间", c.HTTP.Port)
	}
	if strings.TrimSpace(c.PostgreSQL.Host) == "" {
		return fmt.Errorf("缺少数据库主机配置 postgresql.host")
	}
	if c.PostgreSQL.Port < 1 || c.PostgreSQL.Port > 65535 {
		return fmt.Errorf("非法数据库端口 postgresql.port=%d", c.PostgreSQL.Port)
	}
	if strings.TrimSpace(c.PostgreSQL.DB) == "" {
		return fmt.Errorf("缺少数据库名配置 postgresql.db")
	}
	if strings.TrimSpace(c.PostgreSQL.Username) == "" {
		return fmt.Errorf("缺少数据库用户名配置 postgresql.username")
	}
	return nil
}
