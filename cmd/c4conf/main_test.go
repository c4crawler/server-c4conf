package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	nethttp "net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/c4forge/server-c4conf/internal/platform/config"
)

func freeTestPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("获取空闲端口失败: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatalf("关闭临时监听失败: %v", err)
	}
	return port
}

func writeEnvYAML(t *testing.T, dir, env string, port int, redisAddrs []string) {
	t.Helper()
	cfgDir := filepath.Join(dir, "configs")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	devCfg, err := config.LoadFrom("dev", filepath.Join("..", "..", "configs"))
	if err != nil {
		t.Fatalf("读取 dev.yaml 失败: %v", err)
	}
	redisAddrLines := ""
	for _, a := range redisAddrs {
		redisAddrLines += fmt.Sprintf("    - %s\n", a)
	}
	if redisAddrLines == "" {
		redisAddrLines = "    - \"\"\n"
	}

	content := fmt.Sprintf(`logging:
  level: info
  format: text
http:
  port: %d
postgresql:
  host: %s
  port: %d
  db: %s
  username: %s
  password: %s
redis:
  addrs:
%s  db: %d
  password: %s
c4auth:
  host: %s
  port: %d
  ca: %s
`,
		port, devCfg.PostgreSQL.Host, devCfg.PostgreSQL.Port, devCfg.PostgreSQL.DB,
		devCfg.PostgreSQL.Username, devCfg.PostgreSQL.Password,
		redisAddrLines, devCfg.Redis.DB, devCfg.Redis.Password,
		devCfg.C4Auth.Host, devCfg.C4Auth.Port, devCfg.C4Auth.CA,
	)
	if err := os.WriteFile(filepath.Join(cfgDir, env+".yaml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func buildBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "c4conf-bin")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("编译二进制失败: %v\n%s", err, string(out))
	}
	return bin
}

func TestStartupFailsWhenRedisUnreachable(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	httpPort := freeTestPort(t)
	closedRedisPort := freeTestPort(t) // 已释放未监听的端口，连接必被拒绝

	writeEnvYAML(t, dir, "badredis", httpPort, []string{fmt.Sprintf("127.0.0.1:%d", closedRedisPort)})

	cmd := exec.Command(bin)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "ENV=badredis")
	out, err := cmd.CombinedOutput()

	if err == nil {
		t.Fatalf("Redis 不可达时进程应非零退出，实际正常退出: %s", string(out))
	}
	if _, ok := err.(*exec.ExitError); !ok {
		t.Fatalf("进程应以非零退出码退出，实际错误: %v (可能超时需排查)", err)
	}
	if conn, dialErr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", httpPort), 300*time.Millisecond); dialErr == nil {
		if closeErr := conn.Close(); closeErr != nil {
			t.Errorf("关闭探测连接失败: %v", closeErr)
		}
		t.Fatal("启动失败后 HTTP 端口仍在监听")
	}
	devCfg, _ := config.LoadFrom("dev", filepath.Join("..", "..", "configs"))
	if devCfg.Redis.Password != "" && strings.Contains(string(out), devCfg.Redis.Password) {
		t.Fatalf("启动失败日志泄露了 Redis 密码: %s", string(out))
	}
}

func TestStartupSucceedsAndGracefulShutdown(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	httpPort := freeTestPort(t)

	devCfg, err := config.LoadFrom("dev", filepath.Join("..", "..", "configs"))
	if err != nil {
		t.Fatal(err)
	}
	writeEnvYAML(t, dir, "okenv", httpPort, devCfg.Redis.Addrs)

	cmd := exec.Command(bin)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "ENV=okenv")
	logFile, err := os.Create(filepath.Join(dir, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cerr := logFile.Close(); cerr != nil {
			t.Errorf("关闭日志文件失败: %v", cerr)
		}
	}()
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			if killErr := cmd.Process.Kill(); killErr != nil {
				t.Logf("清理子进程 Kill 结果: %v", killErr)
			}
			if waitErr := cmd.Wait(); waitErr != nil {
				t.Logf("回收子进程 Wait 结果: %v", waitErr)
			}
		}
	})

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", httpPort)
	ready := false
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, getErr := nethttp.Get(baseURL + "/health")
		if getErr == nil {
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == nethttp.StatusOK && strings.TrimSpace(string(b)) == `{"status":"OK"}` {
				ready = true
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		if data, readErr := os.ReadFile(logFile.Name()); readErr == nil {
			t.Fatalf("服务未在预期时间内就绪，服务日志:\n%s", string(data))
		}
		t.Fatalf("服务未在预期时间内通过 /health 就绪")
	}

	resp, err := nethttp.Post(baseURL+"/api/conf/get_conf", "application/json", strings.NewReader(`{"main_key":"x"}`))
	if err != nil {
		t.Fatalf("请求业务接口失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != nethttp.StatusUnauthorized {
		t.Fatalf("未带凭证访问业务接口应返回 401，实际 %d body=%s", resp.StatusCode, string(body))
	}
	var errBody map[string]string
	if err := json.Unmarshal(body, &errBody); err != nil || errBody["status"] != "UnauthorizedError" {
		t.Fatalf("401 响应结构不符: %s", string(body))
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("发送 SIGTERM 失败: %v", err)
	}
	doneCh := make(chan error, 1)
	go func() { doneCh <- cmd.Wait() }()
	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("SIGTERM 优雅停机应以退出码 0 结束，实际: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("发送 SIGTERM 后进程未在 10s 内完成优雅退出")
	}
}
