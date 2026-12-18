//go:build ignore

// 将默认管理员账号（用户名 / 密码均为 admin）写入 SQLite 数据库。
//
// 此处不依赖 SQLite 命令行工具，而是使用与服务端相同的纯 Go 驱动。
// 请先启动一次服务，让自动迁移创建 `admins` 表，然后在仓库根目录运行：
//
//	go run migrations/seed_sqlite.go kratos-admin.db
//
// 功能与 MySQL 初始化脚本 migrations/0001_seed_admin.sql 对应，并且可以重复执行。
package main

import (
	"database/sql"
	"fmt"
	"os"

	_ "modernc.org/sqlite"
)

const seed = `
INSERT INTO admins (id, created_at, updated_at, name, email, avatar, access, password, status)
SELECT
  '01920000-0000-7000-8000-000000000001',
  CURRENT_TIMESTAMP,
  CURRENT_TIMESTAMP,
  'admin',
  'admin@go-kratos.dev',
  '',
  'admin',
  '$2a$10$HVdqJaqApfGNMIn0SzInd.2l7AH4lg7.OrU1vRFlWqmOazgtTwZKW',
  1
WHERE NOT EXISTS (
  SELECT 1 FROM admins WHERE name = 'admin' AND status <> 3
);
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: go run migrations/seed_sqlite.go <path-to-sqlite-db>")
		os.Exit(1)
	}
	db, err := sql.Open("sqlite", os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer db.Close()
	if _, err := db.Exec(seed); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("seeded admin / admin")
}
