package data

import (
	"context"
	"database/sql"
	"fmt"
	"hash/fnv"
	"regexp"
	"strconv"
	"strings"

	"entgo.io/ent/dialect/entsql"
	entsqlsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"entgo.io/ent/schema/field"
	entmigrate "github.com/welcomemonth/uwum-elite/internal/data/ent/migrate"
)

// mysqlPartialUniqueIndex 描述一个在 MySQL 上需要用「函数唯一索引」实现的部分唯一约束。
// ent 的 entsql.IndexWhere 只在 SQLite/PostgreSQL 生成 WHERE 条件，MySQL 会退化成普通唯一索引，
// 导致非目标状态的历史记录也被唯一约束误拦；因此 MySQL 上改由
//
//	CREATE UNIQUE INDEX ... ON table (columns..., (CASE WHEN predicate THEN 1 ELSE NULL END))
//
// 实现：命中条件时表达式为 1，不命中时为 NULL；MySQL 唯一索引允许多个 NULL，从而达到部分唯一索引语义。
type mysqlPartialUniqueIndex struct {
	// Table 表名
	Table string
	// Name 索引名（与原 ent StorageKey 保持一致，业务层依赖索引名映射错误）
	Name string
	// Columns 普通索引列（不包含表达式列）
	Columns []string
	// Predicate 表达式列的条件（命中时为 1，否则为 NULL）
	Predicate string
}

// 说明：
//   - 仅有「状态类条件」的唯一索引需要适配；条件为 `列 IS NOT NULL` 且列本身可空的唯一索引
//     （如 uq_orders_request、uq_payments_refund_id 等）在 MySQL 上普通唯一索引即可等价：
//     MySQL 唯一索引对包含 NULL 的组合不判重，无需额外适配。
//   - 索引名与 ent schema 中 StorageKey 完全一致，data 层按索引名判断重复错误的逻辑无需改动。
var mysqlPartialUniqueIndexes = []mysqlPartialUniqueIndex{
	{
		Table:     "event_student_institutions",
		Name:      "uq_event_student_institution_active",
		Columns:   []string{"event_id", "player_id"},
		Predicate: "status = 'active'",
	},
	{
		Table:     "registrations",
		Name:      "uq_registrations_level_in_flight",
		Columns:   []string{"event_id", "player_id", "level"},
		Predicate: "status IN ('pending_payment', 'active')",
	},
	{
		Table:     "registrations",
		Name:      "uq_registrations_group_in_flight",
		Columns:   []string{"event_id", "player_id", "group_id"},
		Predicate: "status IN ('pending_payment', 'active')",
	},
	{
		Table:     "seasons",
		Name:      "uq_seasons_single_active",
		Columns:   nil,
		Predicate: "status = 'active'",
	},
	{
		Table:     "institution_student_claims",
		Name:      "uq_claims_pending",
		Columns:   []string{"institution_id", "event_id", "player_id"},
		Predicate: "status = 'pending'",
	},
	{
		Table:     "final_qualifications",
		Name:      "uq_final_qualifications_valid",
		Columns:   []string{"season_id", "board_id", "player_id"},
		Predicate: "status = 'valid'",
	},
	{
		Table:     "institution_payout_accounts",
		Name:      "uq_payout_account_default",
		Columns:   []string{"institution_id"},
		Predicate: "is_default = 1 AND status = 'active'",
	},
	{
		Table:     "results",
		Name:      "uq_results_published",
		Columns:   []string{"event_id", "board_id", "player_id"},
		Predicate: "status = 'published'",
	},
	{
		Table:     "registration_materials",
		Name:      "uq_registration_materials_active",
		Columns:   []string{"registration_id", "kind"},
		Predicate: "status = 'active'",
	},
	{
		Table:     "waitlists",
		Name:      "uq_waitlists_waiting",
		Columns:   []string{"event_id", "group_id", "player_id"},
		Predicate: "status = 'waiting' AND player_id IS NOT NULL",
	},
}

// createSQL 生成 MySQL 8.0.13+ 的函数唯一索引 DDL。
func (i mysqlPartialUniqueIndex) createSQL() string {
	parts := make([]string, 0, len(i.Columns)+1)
	for _, col := range i.Columns {
		parts = append(parts, "`"+col+"`")
	}
	// 函数索引的表达式必须再包一层括号
	parts = append(parts, "("+"CASE WHEN "+i.Predicate+" THEN 1 ELSE NULL END)")
	return fmt.Sprintf("CREATE UNIQUE INDEX `%s` ON `%s` (%s)", i.Name, i.Table, strings.Join(parts, ", "))
}

var mysqlVersionPattern = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)`)

// checkMySQLVersion 校验 MySQL 版本，函数唯一索引需要 MySQL >= 8.0.13。
func checkMySQLVersion(raw string) error {
	version := strings.TrimSpace(raw)
	if strings.Contains(strings.ToLower(version), "mariadb") {
		return fmt.Errorf("当前数据库为 MariaDB（%s），不支持 MySQL 8 函数唯一索引，请使用 MySQL >= 8.0.13", version)
	}
	m := mysqlVersionPattern.FindStringSubmatch(version)
	if m == nil {
		return fmt.Errorf("无法识别 MySQL 版本 %q，部分唯一索引适配需要 MySQL >= 8.0.13", version)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	patch, _ := strconv.Atoi(m[3])
	if major < 8 || (major == 8 && minor == 0 && patch < 13) {
		return fmt.Errorf("当前 MySQL 版本为 %s，函数唯一索引需要 MySQL >= 8.0.13", version)
	}
	return nil
}

func mysqlPartialUniqueIndexSkipSet() map[string]map[string]struct{} {
	skip := make(map[string]map[string]struct{}, len(mysqlPartialUniqueIndexes))
	for _, idx := range mysqlPartialUniqueIndexes {
		if skip[idx.Table] == nil {
			skip[idx.Table] = make(map[string]struct{})
		}
		skip[idx.Table][idx.Name] = struct{}{}
	}
	return skip
}

// filterMySQLTables 复制一份 ent 生成的表定义并移除需要用函数唯一索引替代的部分唯一索引，
// 避免 MySQL 迁移时把它们创建成普通唯一索引；不修改传入的 entmigrate.Tables。
func filterMySQLTables(tables []*schema.Table) []*schema.Table {
	skip := mysqlPartialUniqueIndexSkipSet()
	out := make([]*schema.Table, 0, len(tables))
	for _, t := range tables {
		nt := &schema.Table{
			Name:       t.Name,
			Schema:     t.Schema,
			Annotation: cloneMySQLAnnotation(t),
			Comment:    t.Comment,
			View:       t.View,
			Pos:        t.Pos,
		}
		colMap := make(map[string]*schema.Column, len(t.Columns))
		for _, c := range t.Columns {
			nc := &schema.Column{
				Name:       c.Name,
				Type:       c.Type,
				SchemaType: c.SchemaType,
				Attr:       c.Attr,
				Size:       c.Size,
				Key:        c.Key,
				Unique:     c.Unique,
				Increment:  c.Increment,
				Nullable:   c.Nullable,
				Default:    c.Default,
				Enums:      c.Enums,
				Collation:  c.Collation,
				Comment:    c.Comment,
			}
			nt.Columns = append(nt.Columns, nc)
			colMap[c.Name] = nc
		}
		for _, pk := range t.PrimaryKey {
			if nc, ok := colMap[pk.Name]; ok {
				nt.PrimaryKey = append(nt.PrimaryKey, nc)
			}
		}
		for _, idx := range t.Indexes {
			if tableSkip := skip[t.Name]; tableSkip != nil {
				if _, ok := tableSkip[idx.Name]; ok {
					continue
				}
			}
			ni := &schema.Index{
				Name:       idx.Name,
				Unique:     idx.Unique,
				Annotation: cloneIndexAnnotation(idx.Annotation),
			}
			for _, col := range idx.Columns {
				if nc, ok := colMap[col.Name]; ok {
					ni.Columns = append(ni.Columns, nc)
				}
			}
			applyMySQLIndexPrefixLimit(ni)
			nt.Indexes = append(nt.Indexes, ni)
		}
		// 当前 schema 未使用外键（均为 UUID 字段关联），保持为空即可；如后续引入边缘外键需同步复制。
		out = append(out, nt)
	}
	return out
}

const mysqlMaxIndexKeyBytes = 3072

// mysqlColumnKeyBytes 估算列在 MySQL 索引中的最大字节数（按 utf8mb4 保守估算）。
// 第二个返回值表示是否为变长字符串列（超长索引时可加前缀长度）。
func mysqlColumnKeyBytes(c *schema.Column) (int, bool) {
	switch c.Type {
	case field.TypeString:
		size := int64(schema.DefaultStringLen)
		if c.Size > 0 && c.Size < size {
			size = c.Size
		}
		// 4 字节 utf8mb4 + 2 字节长度前缀
		return int(size)*4 + 2, true
	case field.TypeUUID:
		// CHAR(36) BINARY 保守按 utf8mb4 计算
		return 36*4 + 2, false
	case field.TypeTime:
		return 16, false
	case field.TypeBool:
		return 1, false
	default:
		return 16, false
	}
}

// applyMySQLIndexPrefixLimit 处理联合索引总长度超过 InnoDB 3072 字节上限的问题：
// 为索引中的字符串列自动添加前缀长度（entsql.PrefixColumn），与 MySQL 原生行为一致。
func applyMySQLIndexPrefixLimit(idx *schema.Index) {
	if len(idx.Columns) == 0 {
		return
	}
	var (
		total      int
		nonString  int
		stringCols []*schema.Column
	)
	for _, c := range idx.Columns {
		size, isString := mysqlColumnKeyBytes(c)
		total += size
		if isString {
			stringCols = append(stringCols, c)
		} else {
			nonString += size
		}
	}
	if total <= mysqlMaxIndexKeyBytes || len(stringCols) == 0 {
		return
	}
	existing := map[string]uint{}
	if idx.Annotation != nil && idx.Annotation.PrefixColumns != nil {
		for k, v := range idx.Annotation.PrefixColumns {
			existing[k] = v
		}
	}
	prefixes := map[string]uint{}
	fixed := nonString + len(stringCols)*2
	budget := mysqlMaxIndexKeyBytes - fixed
	perColumn := budget / (len(stringCols) * 4)
	if perColumn < 1 {
		perColumn = 1
	}
	if perColumn > int(schema.DefaultStringLen) {
		perColumn = int(schema.DefaultStringLen)
	}
	for _, c := range stringCols {
		if p, ok := existing[c.Name]; ok && int(p) > 0 && int(p) <= perColumn {
			prefixes[c.Name] = p
			continue
		}
		prefixes[c.Name] = uint(perColumn)
	}
	// 把已有前缀映射一并保留（可能针对未参与本轮计算的列）
	for k, v := range existing {
		if _, ok := prefixes[k]; !ok {
			prefixes[k] = v
		}
	}
	ann := cloneIndexAnnotation(idx.Annotation)
	if ann == nil {
		ann = &entsql.IndexAnnotation{}
	}
	ann.PrefixColumns = prefixes
	idx.Annotation = ann
}

func cloneIndexAnnotation(ann *entsql.IndexAnnotation) *entsql.IndexAnnotation {
	if ann == nil {
		return nil
	}
	cp := *ann
	if ann.PrefixColumns != nil {
		cp.PrefixColumns = make(map[string]uint, len(ann.PrefixColumns))
		for k, v := range ann.PrefixColumns {
			cp.PrefixColumns[k] = v
		}
	}
	return &cp
}

// mysqlCheckName 生成 MySQL 下全局唯一的 CHECK 约束名。
// MySQL 要求同一 schema 内约束名唯一，而 ent schema 的 Checks map key 只在表内唯一，
// 不同表可能出现同名 CHECK（例如 commission_rate_range），因此统一加表名前缀；
// 超过 MySQL 标识符 64 字节上限时截断并追加哈希，保证仍然唯一。
func mysqlCheckName(table, name string) string {
	full := "chk_" + table + "_" + name
	if len(full) <= 64 {
		return full
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(full))
	suffix := fmt.Sprintf("_%08x", h.Sum32())
	return full[:64-len(suffix)] + suffix
}

// cloneMySQLAnnotation 复制表注解并重写 CHECK 约束名，避免 MySQL 全局重名冲突。
func cloneMySQLAnnotation(t *schema.Table) *entsql.Annotation {
	if t.Annotation == nil {
		return nil
	}
	ann := *t.Annotation
	if len(ann.Checks) > 0 {
		checks := make(map[string]string, len(ann.Checks))
		for name, expr := range ann.Checks {
			checks[mysqlCheckName(t.Name, name)] = expr
		}
		ann.Checks = checks
	}
	return &ann
}

// ensureMySQLPartialUniqueIndexes 确保 MySQL 上存在函数唯一索引；
// 若检测到旧版自动迁移生成的普通唯一索引（同名的非函数索引），先删除再重建。
func ensureMySQLPartialUniqueIndexes(ctx context.Context, db *sql.DB) error {
	for _, idx := range mysqlPartialUniqueIndexes {
		var total, functional int
		err := db.QueryRowContext(ctx, `
			SELECT COUNT(*), COALESCE(SUM(CASE WHEN EXPRESSION IS NOT NULL THEN 1 ELSE 0 END), 0)
			FROM information_schema.statistics
			WHERE table_schema = DATABASE() AND table_name = ? AND index_name = ?`,
			idx.Table, idx.Name,
		).Scan(&total, &functional)
		if err != nil {
			return fmt.Errorf("检查 MySQL 部分唯一索引 %s 失败: %w", idx.Name, err)
		}
		if total > 0 && functional > 0 {
			continue
		}
		if total > 0 {
			if _, err := db.ExecContext(ctx, fmt.Sprintf("ALTER TABLE `%s` DROP INDEX `%s`", idx.Table, idx.Name)); err != nil {
				return fmt.Errorf("删除旧的 MySQL 唯一索引 %s 失败: %w", idx.Name, err)
			}
		}
		if _, err := db.ExecContext(ctx, idx.createSQL()); err != nil {
			return fmt.Errorf("创建 MySQL 部分唯一索引 %s 失败: %w", idx.Name, err)
		}
	}
	return nil
}

// migrateMySQL 执行 MySQL 的自动建表：
//  1. 使用移除部分唯一索引后的表定义执行 ent 迁移（避免生成错误语义的普通唯一索引）；
//  2. 再创建等价语义的函数唯一索引（幂等）。
func migrateMySQL(ctx context.Context, drv *entsqlsql.Driver) error {
	var version string
	if err := drv.DB().QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
		return fmt.Errorf("查询 MySQL 版本失败: %w", err)
	}
	if err := checkMySQLVersion(version); err != nil {
		return err
	}
	migrator, err := schema.NewMigrate(drv)
	if err != nil {
		return fmt.Errorf("初始化 MySQL schema 迁移失败: %w", err)
	}
	if err := migrator.Create(ctx, filterMySQLTables(entmigrate.Tables)...); err != nil {
		return err
	}
	return ensureMySQLPartialUniqueIndexes(ctx, drv.DB())
}
