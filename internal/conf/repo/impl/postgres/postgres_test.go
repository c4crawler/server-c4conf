package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/c4forge/server-c4conf/internal/platform/config"
	errorpkg "github.com/c4forge/server-c4conf/internal/platform/error"
)

const testDBName = "test_c4conf"

var testDB *sqlx.DB

// TestMain 会话开始创建 test_c4conf 库与表，会话结束删除库。
func TestMain(m *testing.M) {
	code := runTestSession(m)
	os.Exit(code)
}

func runTestSession(m *testing.M) int {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		fmt.Fprintln(os.Stderr, "无法定位测试文件路径")
		return 1
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", "..", ".."))

	cfg, err := config.LoadFrom("dev", filepath.Join(root, "configs"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取 dev.yaml 失败: %v\n", err)
		return 1
	}

	adminCfg := cfg.PostgreSQL
	adminCfg.DB = "postgres"
	adminDB, err := sqlx.Connect("pgx", adminCfg.DSN())
	if err != nil {
		fmt.Fprintf(os.Stderr, "连接管理数据库失败: %v\n", err)
		return 1
	}
	defer func() {
		if closeErr := adminDB.Close(); closeErr != nil {
			fmt.Fprintf(os.Stderr, "关闭管理数据库连接失败: %v\n", closeErr)
		}
	}()
	adminDB.SetMaxOpenConns(1)

	dropTestDB(adminDB)
	if _, err := adminDB.Exec(`CREATE DATABASE ` + testDBName); err != nil {
		fmt.Fprintf(os.Stderr, "创建测试数据库失败: %v\n", err)
		return 1
	}
	defer dropTestDB(adminDB)

	testCfg := cfg.PostgreSQL
	testCfg.DB = testDBName
	testDB, err = sqlx.Connect("pgx", testCfg.DSN())
	if err != nil {
		fmt.Fprintf(os.Stderr, "连接测试数据库失败: %v\n", err)
		return 1
	}
	defer func() {
		if closeErr := testDB.Close(); closeErr != nil {
			fmt.Fprintf(os.Stderr, "关闭测试数据库连接失败: %v\n", closeErr)
		}
	}()
	testDB.SetMaxOpenConns(30)

	ddl, err := loadConfTableDDL(filepath.Join(root, "docs", "sql", "c4conf-ddl.sql"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取 DDL 失败: %v\n", err)
		return 1
	}
	if _, err := testDB.Exec(ddl); err != nil {
		fmt.Fprintf(os.Stderr, "建表失败: %v\n", err)
		return 1
	}

	return m.Run()
}

func dropTestDB(adminDB *sqlx.DB) {
	if _, err := adminDB.Exec(`DROP DATABASE IF EXISTS ` + testDBName + ` WITH (FORCE)`); err != nil {
		fmt.Fprintf(os.Stderr, "删除测试数据库失败: %v\n", err)
	}
}

func loadConfTableDDL(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	start := strings.Index(string(content), "CREATE TABLE c4conf_conf (")
	if start < 0 {
		return "", fmt.Errorf("DDL 文件中未找到 c4conf_conf 建表语句")
	}
	rest := string(content)[start:]
	end := strings.Index(rest, ");")
	if end < 0 {
		return "", fmt.Errorf("c4conf_conf 建表语句未正常结束")
	}
	return rest[:end+2], nil
}

// withTxRepo 每个用例在独立事务中执行，用例结束回滚互不污染，禁止 t.Parallel()。
func withTxRepo(t *testing.T) (*ConfRepo, *sqlx.Tx) {
	t.Helper()
	tx, err := testDB.Beginx()
	if err != nil {
		t.Fatalf("开启事务失败: %v", err)
	}
	t.Cleanup(func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, context.Canceled) {
			// Rollback 已结束时 sql 返回 ErrTxDone
			if !strings.Contains(err.Error(), "transaction has already been committed or rolled back") {
				t.Errorf("回滚事务失败: %v", err)
			}
		}
	})
	return NewConfRepo(tx), tx
}

func TestUpdateAndGetConf(t *testing.T) {
	r, tx := withTxRepo(t)
	ctx := context.Background()

	got, err := r.UpdateConf(ctx, "app_cfg", map[string]any{"a": 1, "b": "two"})
	if err != nil {
		t.Fatalf("UpdateConf 新建失败: %v", err)
	}
	if got["b"] != "two" {
		t.Fatalf("新建返回不符: %v", got)
	}

	var meta struct {
		CreatedTime time.Time `db:"created_time"`
		UpdatedTime time.Time `db:"updated_time"`
	}
	if err := tx.Get(&meta, `SELECT created_time, updated_time FROM c4conf_conf WHERE main_key = $1`, "app_cfg"); err != nil {
		t.Fatalf("读取时间戳失败: %v", err)
	}

	// 替换式更新：旧字段 b 被移除
	updated, err := r.UpdateConf(ctx, "app_cfg", map[string]any{"a": 9})
	if err != nil {
		t.Fatalf("UpdateConf 覆盖失败: %v", err)
	}
	if len(updated) != 1 || updated["a"] != float64(9) {
		t.Fatalf("替换后不应保留旧字段 b: %v", updated)
	}

	var count int
	if err := tx.Get(&count, `SELECT COUNT(*) FROM c4conf_conf WHERE main_key = $1`, "app_cfg"); err != nil || count != 1 {
		t.Fatalf("main_key 唯一性破坏: count=%d err=%v", count, err)
	}

	var metaAfter struct {
		CreatedTime time.Time `db:"created_time"`
		UpdatedTime time.Time `db:"updated_time"`
	}
	if err := tx.Get(&metaAfter, `SELECT created_time, updated_time FROM c4conf_conf WHERE main_key = $1`, "app_cfg"); err != nil {
		t.Fatalf("再次读取时间戳失败: %v", err)
	}
	if !metaAfter.CreatedTime.Equal(meta.CreatedTime) {
		t.Fatalf("created_time 不应在覆盖时变化: %v vs %v", metaAfter.CreatedTime, meta.CreatedTime)
	}
	if metaAfter.UpdatedTime.Before(meta.UpdatedTime) {
		t.Fatalf("updated_time 应刷新且不早于原时间: %v vs %v", metaAfter.UpdatedTime, meta.UpdatedTime)
	}

	loaded, err := r.GetConf(ctx, "app_cfg")
	if err != nil || loaded["a"] != float64(9) || len(loaded) != 1 {
		t.Fatalf("GetConf 读取不符: %v %v", loaded, err)
	}
}

func TestGetConfNotFound(t *testing.T) {
	r, _ := withTxRepo(t)
	_, err := r.GetConf(context.Background(), "no_such_main_key")
	assertErrIs(t, err, errorpkg.ErrNotFound, "NotFoundError")
}

func TestPatchUpdateConf(t *testing.T) {
	t.Run("嵌套整体替换与null保留", func(t *testing.T) {
		r, tx := withTxRepo(t)
		ctx := context.Background()
		if _, err := r.UpdateConf(ctx, "p1", map[string]any{"obj": map[string]any{"x": 1}, "keep": 1, "untouched": true}); err != nil {
			t.Fatalf("预置数据失败: %v", err)
		}
		beforeUpdated := time.Now()
		got, err := r.PatchUpdateConf(ctx, "p1", map[string]any{"obj": map[string]any{"y": 2}, "keep": nil, "added": "yes"})
		if err != nil {
			t.Fatalf("PatchUpdateConf 失败: %v", err)
		}
		obj, ok := got["obj"].(map[string]any)
		if !ok || obj["y"] != float64(2) {
			t.Fatalf("嵌套对象应被整体替换: %v", got["obj"])
		}
		if _, exists := obj["x"]; exists {
			t.Fatalf("旧嵌套子键 x 不应保留: %v", obj)
		}
		keepVal, keepExists := got["keep"]
		if !keepExists || keepVal != nil {
			t.Fatalf("值为 null 的 key 应保留存在: exists=%v val=%v", keepExists, keepVal)
		}
		if got["untouched"] != true || got["added"] != "yes" {
			t.Fatalf("未涉及字段或新增字段不符: %v", got)
		}

		var meta struct {
			CreatedTime time.Time `db:"created_time"`
			UpdatedTime time.Time `db:"updated_time"`
		}
		if err := tx.Get(&meta, `SELECT created_time, updated_time FROM c4conf_conf WHERE main_key = $1`, "p1"); err != nil {
			t.Fatal(err)
		}
		if meta.UpdatedTime.Before(beforeUpdated.Add(-2*time.Second)) || meta.UpdatedTime.Before(meta.CreatedTime) {
			t.Fatalf("updated_time 未刷新: %+v", meta)
		}
	})

	t.Run("不存在不自动创建", func(t *testing.T) {
		r, tx := withTxRepo(t)
		_, err := r.PatchUpdateConf(context.Background(), "ghost_key", map[string]any{"a": 1})
		assertErrIs(t, err, errorpkg.ErrNotFound, "NotFoundError")

		var count int
		if err := tx.Get(&count, `SELECT COUNT(*) FROM c4conf_conf WHERE main_key = $1`, "ghost_key"); err != nil || count != 0 {
			t.Fatalf("patch 不应自动创建新行: count=%d err=%v", count, err)
		}
	})
}

func TestGetConfByKey(t *testing.T) {
	r, _ := withTxRepo(t)
	ctx := context.Background()
	_, err := r.UpdateConf(ctx, "kv", map[string]any{
		"timeout":  float64(30),
		"nullable": nil,
		"nested":   map[string]any{"a": []any{1, 2}},
	})
	if err != nil {
		t.Fatal(err)
	}

	kv, err := r.GetConfByKey(ctx, "kv", "timeout")
	if err != nil || kv.Value != float64(30) {
		t.Fatalf("读取标量失败: %+v %v", kv, err)
	}

	kv, err = r.GetConfByKey(ctx, "kv", "nullable")
	if err != nil || kv.Value != nil {
		t.Fatalf("值为 JSON null 的 key 不应报 NotFoundError: %+v %v", kv, err)
	}

	kv, err = r.GetConfByKey(ctx, "kv", "nested")
	if err != nil {
		t.Fatalf("读取嵌套对象失败: %v", err)
	}
	if _, ok := kv.Value.(map[string]any); !ok {
		t.Fatalf("嵌套对象结构未保留: %T", kv.Value)
	}

	_, err = r.GetConfByKey(ctx, "kv", "missing_key")
	assertErrIs(t, err, errorpkg.ErrNotFound, "字段不存在 NotFoundError")

	_, err = r.GetConfByKey(ctx, "missing_main", "timeout")
	assertErrIs(t, err, errorpkg.ErrNotFound, "main_key 不存在 NotFoundError")
}

func TestSQLInjectionParameterized(t *testing.T) {
	r, _ := withTxRepo(t)
	ctx := context.Background()
	evilKey := `x'; DROP TABLE c4conf_conf; --`
	if _, err := r.UpdateConf(ctx, evilKey, map[string]any{"safe": true}); err != nil {
		t.Fatalf("特殊字符 main_key 写入失败: %v", err)
	}
	got, err := r.GetConf(ctx, evilKey)
	if err != nil || got["safe"] != true {
		t.Fatalf("参数化查询读取失败: %v %v", got, err)
	}
	_, err = r.GetConf(ctx, `' OR '1'='1`)
	assertErrIs(t, err, errorpkg.ErrNotFound, "注入串不应匹配其他行")

	// 表仍存在且其他查询正常
	if _, err := r.GetConf(ctx, "any_other"); !errors.Is(err, errorpkg.ErrNotFound) {
		t.Fatalf("c4conf_conf 表结构可能被破坏: %v", err)
	}
}

// TestConcurrentPatchAtomic 并发场景需要多个真实连接并行执行 SQL（单事务单连接会串行化），
// 因此使用 testDB 直连并在用例后清理对应行。
func TestConcurrentPatchAtomic(t *testing.T) {
	mainKey := "concurrent_patch_e2e"
	r := NewConfRepo(testDB)
	ctx := context.Background()
	t.Cleanup(func() {
		if _, err := testDB.Exec(`DELETE FROM c4conf_conf WHERE main_key = $1`, mainKey); err != nil {
			t.Errorf("清理并发测试数据失败: %v", err)
		}
	})

	if _, err := r.UpdateConf(ctx, mainKey, map[string]any{"base": true}); err != nil {
		t.Fatal(err)
	}

	const workers = 20
	errCh := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := r.PatchUpdateConf(ctx, mainKey, map[string]any{fmt.Sprintf("k%d", idx): idx})
			errCh <- err
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("并发 patch 出现错误: %v", err)
		}
	}

	got, err := r.GetConf(ctx, mainKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != workers+1 || got["base"] != true {
		t.Fatalf("并发浅合并发生字段覆盖丢失，期望 %d 个 key，实际 %d: %v", workers+1, len(got), got)
	}
}

func TestErrorMapping(t *testing.T) {
	t.Run("超时上下文映射DependencyTimeoutError", func(t *testing.T) {
		r, _ := withTxRepo(t)
		ctx, cancel := context.WithTimeout(context.Background(), -time.Second)
		defer cancel()
		_, err := r.GetConf(ctx, "any")
		assertErrIs(t, err, errorpkg.ErrDependencyTimeout, "DependencyTimeoutError")
		var appErr *errorpkg.Error
		if !errors.As(err, &appErr) || appErr.Message != "依赖服务繁忙，请稍后重试" || appErr.Cause == "" {
			t.Fatalf("超时错误字段不符: %+v", appErr)
		}
	})

	t.Run("数据库连接关闭映射DependencyError", func(t *testing.T) {
		closedDB, err := sqlx.Open("pgx", "host=127.0.0.1 port=5432 dbname=test_c4conf user=pg-user password=pg-pass sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		if closeErr := closedDB.Close(); closeErr != nil {
			t.Fatalf("关闭连接池失败: %v", closeErr)
		}
		r := NewConfRepo(closedDB)

		_, err = r.GetConf(context.Background(), "k")
		assertDependencyErr(t, err)

		_, err = r.UpdateConf(context.Background(), "k", map[string]any{"a": 1})
		assertDependencyErr(t, err)

		_, err = r.PatchUpdateConf(context.Background(), "k", map[string]any{"a": 1})
		assertDependencyErr(t, err)

		_, err = r.GetConfByKey(context.Background(), "k", "a")
		assertDependencyErr(t, err)
	})

	t.Run("参数化错误无法序列化返回ValidationError", func(t *testing.T) {
		r, _ := withTxRepo(t)
		bad := map[string]any{"nan": math.NaN()}
		_, err := r.UpdateConf(context.Background(), "nan_key", bad)
		assertErrIs(t, err, errorpkg.ErrValidation, "ValidationError")
		_, err = r.PatchUpdateConf(context.Background(), "nan_key", bad)
		assertErrIs(t, err, errorpkg.ErrValidation, "Patch ValidationError")
	})

	t.Run("unmarshal损坏JSON兜底", func(t *testing.T) {
		_, err := unmarshalConf([]byte("{invalid"), "broken")
		assertErrIs(t, err, errorpkg.ErrInternal, "InternalError")
	})
}

func assertErrIs(t *testing.T, err, target error, label string) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("%s: 期望错误 %v，实际 %v", label, target, err)
	}
}

func assertDependencyErr(t *testing.T, err error) {
	t.Helper()
	assertErrIs(t, err, errorpkg.ErrDependency, "DependencyError")
	var appErr *errorpkg.Error
	if !errors.As(err, &appErr) || appErr.Message != "依赖服务暂不可用" || appErr.Cause == "" {
		t.Fatalf("DependencyError 字段不符: %+v", appErr)
	}
}
