// Package config 提供集中式配置结构体、加载、覆盖与启动校验。
package config

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/redis/go-redis/v9"
	"github.com/spf13/viper"
)

// DefaultDir 默认配置文件目录。
const DefaultDir = "configs"

// Config 服务总配置。
type Config struct {
	Logging    LoggingConfig    `mapstructure:"logging"`
	HTTP       HTTPConfig       `mapstructure:"http"`
	PostgreSQL PostgreSQLConfig `mapstructure:"postgresql"`
	Redis      RedisConfig      `mapstructure:"redis"`
	C4Auth     C4AuthConfig     `mapstructure:"c4auth"`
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

// RedisConfig Redis 连接配置（支持单机与哨兵模式）。
type RedisConfig struct {
	Addrs            []string `mapstructure:"addrs"`
	DB               int      `mapstructure:"db"`
	Password         string   `mapstructure:"password"`
	MasterName       string   `mapstructure:"master_name"`
	SentinelPassword string   `mapstructure:"sentinel_password"`
}

// C4AuthConfig 认证服务 c4auth gRPC 连接配置。
type C4AuthConfig struct {
	Host string `mapstructure:"host"`
	Port int    `mapstructure:"port"`
	CA   string `mapstructure:"ca"`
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

// UniversalOptions 转换为 go-redis UniversalClient 配置，禁止写入日志。
func (c RedisConfig) UniversalOptions() *redis.UniversalOptions {
	return &redis.UniversalOptions{
		Addrs:            c.Addrs,
		DB:               c.DB,
		Password:         c.Password,
		MasterName:       c.MasterName,
		SentinelPassword: c.SentinelPassword,
	}
}

// Address 返回 c4auth gRPC 目标地址 host:port（不含证书等敏感内容）。
func (c C4AuthConfig) Address() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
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
	v.SetDefault("redis.db", 0)

	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	for _, key := range []string{
		"logging.level", "logging.format", "http.port",
		"postgresql.host", "postgresql.port", "postgresql.db",
		"postgresql.username", "postgresql.password",
		"redis.addrs", "redis.db", "redis.password", "redis.master_name", "redis.sentinel_password",
		"c4auth.host", "c4auth.port", "c4auth.ca",
	} {
		if err := v.BindEnv(key); err != nil {
			return nil, fmt.Errorf("绑定环境变量失败 key=%s: %w", key, err)
		}
	}

	// 列表型环境变量支持逗号分隔字符串，显式转为 []string 避免 mapstructure 解析失败
	if raw := strings.TrimSpace(os.Getenv("REDIS_ADDRS")); raw != "" {
		v.Set("redis.addrs", splitNonEmpty(raw))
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

// Validate 校验关键配置合法性（错误信息不包含任何密码）。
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
	if len(c.Redis.Addrs) == 0 || strings.TrimSpace(c.Redis.Addrs[0]) == "" {
		return fmt.Errorf("缺少 Redis 地址配置 redis.addrs")
	}
	if c.Redis.DB < 0 {
		return fmt.Errorf("非法 Redis 库编号 redis.db=%d", c.Redis.DB)
	}
	if strings.TrimSpace(c.C4Auth.Host) == "" {
		return fmt.Errorf("缺少认证服务主机配置 c4auth.host")
	}
	if c.C4Auth.Port < 1 || c.C4Auth.Port > 65535 {
		return fmt.Errorf("非法认证服务端口 c4auth.port=%d", c.C4Auth.Port)
	}
	if strings.TrimSpace(c.C4Auth.CA) == "" {
		return fmt.Errorf("缺少 CA 证书路径配置 c4auth.ca")
	}
	if _, err := os.ReadFile(c.C4Auth.CA); err != nil {
		return fmt.Errorf("CA 证书文件不可读 c4auth.ca=%s: %w", c.C4Auth.CA, err)
	}
	return nil
}

func splitNonEmpty(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
