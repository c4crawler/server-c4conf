package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validYAML = `
logging:
  level: debug
  format: text
http:
  port: 30031
postgresql:
  host: 127.0.0.1
  port: 5432
  db: c4conf
  username: pg-user
  password: pg-pass
`

func writeTempConfig(t *testing.T, name, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(content), 0o600); err != nil {
		t.Fatalf("写入临时配置失败: %v", err)
	}
	return dir
}

func TestLoadFromEmptyEnv(t *testing.T) {
	for _, env := range []string{"", "   "} {
		if _, err := LoadFrom(env, t.TempDir()); err == nil {
			t.Fatalf("env=%q 期望报错，实际成功", env)
		}
	}
}

func TestLoadFromMissingFile(t *testing.T) {
	if _, err := LoadFrom("staging", t.TempDir()); err == nil {
		t.Fatal("配置文件不存在时期望报错，实际成功")
	}
}

func TestLoadRepoDevConfig(t *testing.T) {
	cfg, err := LoadFrom("dev", filepath.Join("..", "..", "..", "configs"))
	if err != nil {
		t.Fatalf("加载 configs/dev.yaml 失败: %v", err)
	}
	if cfg.HTTP.Port != 30031 || cfg.Logging.Format != "text" || cfg.PostgreSQL.DB != "c4conf" {
		t.Fatalf("dev.yaml 解析结果不符: %+v", cfg)
	}
}

func TestLoadFromSuccessAndDefaults(t *testing.T) {
	dir := writeTempConfig(t, "dev", "http:\n  port: 30031\npostgresql:\n  host: 127.0.0.1\n  db: c4conf\n  username: pg-user\n")
	cfg, err := LoadFrom("dev", dir)
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	if cfg.Logging.Level != "info" || cfg.Logging.Format != "text" || cfg.PostgreSQL.Port != 5432 {
		t.Fatalf("默认值未生效: %+v", cfg)
	}
	if !strings.Contains(cfg.PostgreSQL.DSN(), "dbname=c4conf") {
		t.Fatalf("DSN 格式不正确: %s", cfg.PostgreSQL.DSN())
	}
}

func TestLoadFromEnvOverride(t *testing.T) {
	dir := writeTempConfig(t, "dev", validYAML)
	t.Setenv("HTTP_PORT", "31099")
	t.Setenv("LOGGING_LEVEL", "warn")
	cfg, err := LoadFrom("dev", dir)
	if err != nil {
		t.Fatalf("环境变量覆盖后加载失败: %v", err)
	}
	if cfg.HTTP.Port != 31099 || cfg.Logging.Level != "warn" {
		t.Fatalf("环境变量覆盖未生效: %+v", cfg)
	}
}

func TestLoadFromInvalidConfigs(t *testing.T) {
	cases := map[string]string{
		"端口为0":        strings.Replace(validYAML, "port: 30031", "port: 0", 1),
		"端口超上限":       strings.Replace(validYAML, "port: 30031", "port: 70000", 1),
		"DB主机为空":      strings.Replace(validYAML, "host: 127.0.0.1", `host: "  "`, 1),
		"DB端口为0":      strings.Replace(validYAML, "  port: 5432", "  port: 0", 1),
		"DB名为空":       strings.Replace(validYAML, "db: c4conf", `db: ""`, 1),
		"DB用户名为空":     strings.Replace(validYAML, "username: pg-user", `username: ""`, 1),
		"非法日志格式":      strings.Replace(validYAML, "format: text", "format: xml", 1),
		"非法日志级别":      strings.Replace(validYAML, "level: debug", "level: trace", 1),
		"非法YAML":      "http: [\n",
		"HTTP端口非整数类型": strings.Replace(validYAML, "port: 30031", `port: "abc"`, 1),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			dir := writeTempConfig(t, "bad", content)
			if _, err := LoadFrom("bad", dir); err == nil {
				t.Fatalf("%s: 期望校验报错，实际通过", name)
			}
		})
	}
}

func TestNewLogger(t *testing.T) {
	var buf bytes.Buffer
	logger, err := NewLogger(LoggingConfig{Level: "info", Format: "json"}, &buf)
	if err != nil {
		t.Fatalf("构建 json logger 失败: %v", err)
	}
	logger.Debug("hidden")
	logger.Info("hello", "trace_id", "abc")
	out := buf.String()
	if strings.Contains(out, "hidden") || !strings.Contains(out, `"msg":"hello"`) {
		t.Fatalf("json 日志输出或级别过滤异常: %s", out)
	}

	buf.Reset()
	logger, err = NewLogger(LoggingConfig{Level: "error", Format: "text"}, &buf)
	if err != nil {
		t.Fatalf("构建 text logger 失败: %v", err)
	}
	logger.Warn("hidden")
	logger.Error("boom")
	if !strings.Contains(buf.String(), "level=ERROR") {
		t.Fatalf("text 日志级别过滤异常: %s", buf.String())
	}

	if _, err := NewLogger(LoggingConfig{Level: "bad", Format: "text"}, &buf); err == nil {
		t.Fatal("非法级别应报错")
	}
	if _, err := NewLogger(LoggingConfig{Level: "info", Format: "bad"}, &buf); err == nil {
		t.Fatal("非法格式应报错")
	}
	// nil writer 走默认 stdout，仅验证不 panic 不报错
	l, err := NewLogger(LoggingConfig{}, nil)
	if err != nil || l == nil {
		t.Fatalf("nil writer 应使用默认配置成功构建: %v", err)
	}
}
