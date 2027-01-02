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
redis:
  addrs:
    - 127.0.0.1:6379
  db: 0
  password: redis-secret-pass
  master_name: ""
  sentinel_password: ""
c4auth:
  host: 127.0.0.1
  port: 33002
  ca: __CA_PATH__
`

func writeTempConfig(t *testing.T, name, content string) string {
	t.Helper()
	dir := t.TempDir()
	caPath := filepath.Join(dir, "test-ca.pem")
	if err := os.WriteFile(caPath, []byte("dummy-ca-cert"), 0o600); err != nil {
		t.Fatalf("写入测试 CA 文件失败: %v", err)
	}
	content = strings.ReplaceAll(content, "__CA_PATH__", caPath)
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
	if cfg.HTTP.Port != 30031 || cfg.PostgreSQL.DB != "c4conf" || cfg.C4Auth.Port != 33002 || len(cfg.Redis.Addrs) != 1 {
		t.Fatalf("dev.yaml 解析结果不符: host/port=%s redisAddrs=%v", cfg.C4Auth.Address(), cfg.Redis.Addrs)
	}
	opts := cfg.Redis.UniversalOptions()
	if len(opts.Addrs) != 1 || opts.Password != cfg.Redis.Password || opts.DB != cfg.Redis.DB {
		t.Fatalf("UniversalOptions 转换不符: addrs=%v db=%d", opts.Addrs, opts.DB)
	}
}

func TestLoadFromSuccessAndDefaults(t *testing.T) {
	dir := writeTempConfig(t, "dev", validYAML)
	cfg, err := LoadFrom("dev", dir)
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	if cfg.PostgreSQL.Port != 5432 || cfg.Logging.Level != "debug" {
		t.Fatalf("配置加载不符: %+v", cfg)
	}
	// 验证默认值生效：去掉 logging.level 与 redis.db
	dir2 := writeTempConfig(t, "dev2", strings.Replace(strings.Replace(validYAML, "  level: debug\n", "", 1), "  db: 0\n", "", 1))
	cfg2, err := LoadFrom("dev2", dir2)
	if err != nil || cfg2.Logging.Level != "info" || cfg2.Redis.DB != 0 {
		t.Fatalf("默认值未生效: %+v err=%v", cfg2, err)
	}
}

func TestLoadFromEnvOverride(t *testing.T) {
	dir := writeTempConfig(t, "dev", validYAML)
	t.Setenv("HTTP_PORT", "31099")
	t.Setenv("LOGGING_LEVEL", "warn")
	t.Setenv("REDIS_ADDRS", " 127.0.0.1:16379 , 127.0.0.1:16380 , ")
	t.Setenv("C4AUTH_HOST", "c4auth.internal")
	cfg, err := LoadFrom("dev", dir)
	if err != nil {
		t.Fatalf("环境变量覆盖后加载失败: %v", err)
	}
	if cfg.HTTP.Port != 31099 || cfg.Logging.Level != "warn" || cfg.C4Auth.Host != "c4auth.internal" {
		t.Fatalf("环境变量覆盖未生效: http=%d log=%s c4auth=%s", cfg.HTTP.Port, cfg.Logging.Level, cfg.C4Auth.Host)
	}
	if len(cfg.Redis.Addrs) != 2 || cfg.Redis.Addrs[0] != "127.0.0.1:16379" || cfg.Redis.Addrs[1] != "127.0.0.1:16380" {
		t.Fatalf("REDIS_ADDRS 逗号分隔解析失败: %v", cfg.Redis.Addrs)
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
		"Redis地址为空列表": strings.Replace(validYAML, "  addrs:\n    - 127.0.0.1:6379\n", "  addrs: []\n", 1),
		"Redis地址首项空白": strings.Replace(validYAML, "- 127.0.0.1:6379", `- "  "`, 1),
		"Redis库编号为负":  strings.Replace(validYAML, "  db: 0", "  db: -1", 1),
		"c4auth主机为空":  strings.Replace(validYAML, "  host: 127.0.0.1\n  port: 33002", `  host: ""`+"\n  port: 33002", 1),
		"c4auth端口为0":  strings.Replace(validYAML, "  port: 33002", "  port: 0", 1),
		"c4auth端口超界":  strings.Replace(validYAML, "  port: 33002", "  port: 65536", 1),
		"CA路径为空":      strings.Replace(validYAML, "  ca: __CA_PATH__", `  ca: ""`, 1),
		"CA文件不存在":     strings.Replace(validYAML, "__CA_PATH__", "/nonexistent/ca.pem", 1),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			dir := writeTempConfig(t, "bad", content)
			_, err := LoadFrom("bad", dir)
			if err == nil {
				t.Fatalf("%s: 期望校验报错，实际通过", name)
			}
			if strings.Contains(err.Error(), "redis-secret-pass") || strings.Contains(err.Error(), "pg-pass") {
				t.Fatalf("配置错误信息泄露了密码: %v", err)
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
	l, err := NewLogger(LoggingConfig{}, nil)
	if err != nil || l == nil {
		t.Fatalf("nil writer 应使用默认配置成功构建: %v", err)
	}
}
