package data

import (
	"context"
	"os"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsqlsql "entgo.io/ent/dialect/sql"
	entmigrate "github.com/welcomemonth/uwum-elite/internal/data/ent/migrate"
)

func TestCheckMySQLVersion(t *testing.T) {
	cases := []struct {
		version string
		ok      bool
	}{
		{"8.0.12", false},
		{"8.0.13", true},
		{"8.0.46", true},
		{"8.4.3", true},
		{"9.1.0", true},
		{"5.7.44", false},
		{"10.6.1-MariaDB", false},
		{"unknown", false},
	}
	for _, tc := range cases {
		err := checkMySQLVersion(tc.version)
		if tc.ok && err != nil {
			t.Fatalf("版本 %s 应通过校验: %v", tc.version, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("版本 %s 应校验失败", tc.version)
		}
	}
}

func TestMySQLPartialUniqueIndexMetadataMatchesSchema(t *testing.T) {
	// 确认适配清单里的表名、索引名与 ent 生成的 schema 完全一致，避免 schema 改名后漏适配。
	existing := map[string]map[string]bool{}
	for _, tbl := range entmigrate.Tables {
		existing[tbl.Name] = map[string]bool{}
		for _, idx := range tbl.Indexes {
			existing[tbl.Name][idx.Name] = true
		}
	}
	for _, idx := range mysqlPartialUniqueIndexes {
		if !existing[idx.Table][idx.Name] {
			t.Fatalf("适配清单中的索引不存在于 ent schema: %s.%s", idx.Table, idx.Name)
		}
	}
}

func TestFilterMySQLTablesRemovesOnlyPartialUniqueIndexes(t *testing.T) {
	originalCount := len(entmigrate.Tables)
	origIdxCount := 0
	for _, tbl := range entmigrate.Tables {
		origIdxCount += len(tbl.Indexes)
	}

	filtered := filterMySQLTables(entmigrate.Tables)
	if len(filtered) != originalCount {
		t.Fatalf("表数量不一致: got=%d want=%d", len(filtered), originalCount)
	}

	skip := mysqlPartialUniqueIndexSkipSet()
	filteredIdx := map[string]map[string]bool{}
	filteredCount := 0
	for _, tbl := range filtered {
		filteredIdx[tbl.Name] = map[string]bool{}
		for _, idx := range tbl.Indexes {
			filteredIdx[tbl.Name][idx.Name] = true
			filteredCount++
		}
	}
	for _, idx := range mysqlPartialUniqueIndexes {
		if filteredIdx[idx.Table][idx.Name] {
			t.Fatalf("部分唯一索引未被移除: %s.%s", idx.Table, idx.Name)
		}
	}
	if want := origIdxCount - len(mysqlPartialUniqueIndexes); filteredCount != want {
		t.Fatalf("过滤后索引数量不一致: got=%d want=%d", filteredCount, want)
	}
	for _, tbl := range entmigrate.Tables {
		for _, idx := range tbl.Indexes {
			if _, skipped := skip[tbl.Name][idx.Name]; skipped {
				continue
			}
			if !filteredIdx[tbl.Name][idx.Name] {
				t.Fatalf("普通索引被误删: %s.%s", tbl.Name, idx.Name)
			}
		}
	}

	// 原始 entmigrate.Tables 不能被修改，否则会影响 SQLite 自动迁移
	origStillHas := false
	for _, tbl := range entmigrate.Tables {
		if tbl.Name != "seasons" {
			continue
		}
		for _, idx := range tbl.Indexes {
			if idx.Name == "uq_seasons_single_active" {
				origStillHas = true
			}
		}
	}
	if !origStillHas {
		t.Fatal("filterMySQLTables 不应修改原始 ent schema")
	}
}

func TestMySQLPartialUniqueIndexCreateSQL(t *testing.T) {
	for _, idx := range mysqlPartialUniqueIndexes {
		sqlStr := idx.createSQL()
		if !strings.Contains(sqlStr, "CREATE UNIQUE INDEX `"+idx.Name+"`") ||
			!strings.Contains(sqlStr, "ON `"+idx.Table+"`") ||
			!strings.Contains(sqlStr, "CASE WHEN "+idx.Predicate+" THEN 1 ELSE NULL END") {
			t.Fatalf("索引 %s 的 DDL 不符合预期: %s", idx.Name, sqlStr)
		}
	}
}

// TestMySQLSchemaMigration 需要真实 MySQL 8.0.13+ 空数据库：
//
//	UWUM_TEST_MYSQL_DSN='root:pass@tcp(127.0.0.1:3306)/uwum_test?parseTime=True' go test ./internal/data -run TestMySQLSchemaMigration -v
func TestMySQLSchemaMigration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("UWUM_TEST_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("设置 UWUM_TEST_MYSQL_DSN 后运行 MySQL 迁移测试")
	}
	drv, err := entsqlsql.Open(dialect.MySQL, dsn)
	if err != nil {
		t.Fatalf("连接测试 MySQL 失败: %v", err)
	}
	defer drv.Close()
	db := drv.DB()
	ctx := context.Background()

	// 首次迁移与重复迁移都应成功（幂等）
	if err := migrateMySQL(ctx, drv); err != nil {
		t.Fatalf("首次 MySQL 迁移失败: %v", err)
	}
	if err := migrateMySQL(ctx, drv); err != nil {
		t.Fatalf("重复 MySQL 迁移失败: %v", err)
	}

	// 验证所有适配索引都已是唯一且包含函数表达式
	for _, idx := range mysqlPartialUniqueIndexes {
		var nonUnique, functional int
		err := db.QueryRowContext(ctx, `
			SELECT COALESCE(MAX(NON_UNIQUE), 0), COALESCE(SUM(CASE WHEN EXPRESSION IS NOT NULL THEN 1 ELSE 0 END), 0)
			FROM information_schema.statistics
			WHERE table_schema = DATABASE() AND table_name = ? AND index_name = ?`,
			idx.Table, idx.Name,
		).Scan(&nonUnique, &functional)
		if err != nil {
			t.Fatalf("查询索引 %s 失败: %v", idx.Name, err)
		}
		if nonUnique != 0 || functional == 0 {
			t.Fatalf("索引 %s 应为函数唯一索引: non_unique=%d functional=%d", idx.Name, nonUnique, functional)
		}
	}

	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("执行失败: %s: %v", query, err)
		}
	}

	// 验证旧普通唯一索引会被替换为函数唯一索引（在空表上模拟旧版 auto_migrate 生成的索引）
	_, err = db.ExecContext(ctx, "DELETE FROM seasons")
	if err != nil {
		t.Fatalf("清理 seasons 失败: %v", err)
	}
	mustExec("ALTER TABLE seasons DROP INDEX uq_seasons_single_active")
	mustExec("CREATE UNIQUE INDEX uq_seasons_single_active ON seasons (status)")
	if err := ensureMySQLPartialUniqueIndexes(ctx, db); err != nil {
		t.Fatalf("替换旧普通唯一索引失败: %v", err)
	}
	var functional int
	if err := db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(CASE WHEN EXPRESSION IS NOT NULL THEN 1 ELSE 0 END), 0)
		FROM information_schema.statistics
		WHERE table_schema = DATABASE() AND table_name = 'seasons' AND index_name = 'uq_seasons_single_active'`,
	).Scan(&functional); err != nil {
		t.Fatalf("查询替换后的索引失败: %v", err)
	}
	if functional == 0 {
		t.Fatal("旧普通唯一索引未被替换为函数唯一索引")
	}

	// 行为验证：多个 archived 赛季允许，多个 active 赛季拒绝
	seedID := func(suffix string) string {
		return "00000000-0000-7000-8000-0000000000" + suffix
	}
	mustExec("INSERT INTO seasons (id, created_at, updated_at, name, status) VALUES (?, NOW(), NOW(), ?, ?)", seedID("01"), "s1", "archived")
	mustExec("INSERT INTO seasons (id, created_at, updated_at, name, status) VALUES (?, NOW(), NOW(), ?, ?)", seedID("02"), "s2", "archived")
	mustExec("INSERT INTO seasons (id, created_at, updated_at, name, status) VALUES (?, NOW(), NOW(), ?, ?)", seedID("03"), "s3", "active")
	_, err = db.ExecContext(ctx, "INSERT INTO seasons (id, created_at, updated_at, name, status) VALUES (?, NOW(), NOW(), ?, ?)", seedID("04"), "s4", "active")
	if err == nil || !strings.Contains(err.Error(), "uq_seasons_single_active") {
		t.Fatalf("第二个 active 赛季应触发 uq_seasons_single_active，实际 err=%v", err)
	}
}
