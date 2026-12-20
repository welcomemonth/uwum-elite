#!/usr/bin/env bash
# 增值服务目录（add_on_services）业务流程测试脚本
# 覆盖：创建（enabled 缺省 true / 显式 false）-> 参数校验 -> 列表筛选/详情 ->
#       更新（enabled 缺省保持原值）-> 删除 -> 鉴权与数据库约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18084}"
GRPC_PORT="${GRPC_PORT:-19084}"
BASE="http://127.0.0.1:${HTTP_PORT}"

TMP_DIR="$(mktemp -d)"
SERVER_PID=""
cleanup() {
  if [[ -n "$SERVER_PID" ]] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

DB_FILE="$TMP_DIR/test.db"
CONF_DIR="$TMP_DIR/conf"
mkdir -p "$CONF_DIR"
cat > "$CONF_DIR/config.yaml" <<EOF
server:
  http:
    addr: 127.0.0.1:${HTTP_PORT}
    timeout: 5s
  grpc:
    addr: 127.0.0.1:${GRPC_PORT}
    timeout: 5s
data:
  database:
    driver: sqlite3
    source: "file:${DB_FILE}?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
    debug: false
    auto_migrate: true
EOF

JAR="$TMP_DIR/cookies.txt"
touch "$JAR"
BODY_FILE="$TMP_DIR/body.json"

pass_count=0
fail() {
  echo "FAIL: $*" >&2
  if [[ -f "$BODY_FILE" ]]; then
    echo "响应体: $(cat "$BODY_FILE")" >&2
  fi
  if [[ -f "$TMP_DIR/server.log" ]]; then
    echo "--- server.log 末尾 ---" >&2
    tail -30 "$TMP_DIR/server.log" >&2
  fi
  exit 1
}
pass() {
  pass_count=$((pass_count + 1))
  echo "PASS: $*"
}

HTTP_STATUS=""
http_call() {
  local method="$1" path="$2" data="${3:-}" use_cookie="${4:-1}"
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson')
  if [[ "$use_cookie" == "1" ]]; then
    args+=(-b "$JAR" -c "$JAR")
  fi
  if [[ -n "$data" ]]; then
    args+=(--data "$data")
  fi
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "请求失败 ${method} ${path}"
}

json_field() {
  python3 - "$BODY_FILE" "$1" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    data = json.load(f)
value = data.get(sys.argv[2])
if value is None:
    sys.exit(1)
if isinstance(value, bool):
    print("true" if value else "false")
else:
    print(value)
PY
}

assert_status() {
  local expected="$1" desc="$2"
  if [[ "$HTTP_STATUS" != "$expected" ]]; then
    fail "${desc}: 期望 HTTP ${expected}，实际 ${HTTP_STATUS}"
  fi
}

assert_reason() {
  local expected="$1" desc="$2"
  local got
  got="$(json_field reason || true)"
  if [[ "$got" != "$expected" ]]; then
    fail "${desc}: 期望 reason=${expected}，实际=${got}"
  fi
}

assert_field() {
  local field="$1" expected="$2" desc="$3"
  local got
  got="$(json_field "$field" || true)"
  if [[ "$got" != "$expected" ]]; then
    fail "${desc}: 字段 ${field} 期望 ${expected}，实际 ${got}"
  fi
}

# 1. 启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do
  if curl -s -o /dev/null "${BASE}/v1/add-ons"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/add-ons" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 登录与鉴权
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/add-ons "" 0
assert_status 401 "未登录访问"
pass "管理员登录与未登录拦截正常"

# 3. 创建：enabled 缺省 true；显式 false 生效
http_call POST /v1/add-ons '{"name":" 赛事摄影 ","price":29900,"summary":"专业摄影师全程跟拍","detail":"包含舞台高清照片不少于 15 张。"}'
assert_status 200 "创建增值服务"
ADDON1="$(json_field id)"
assert_field name 赛事摄影 "名称去空白"
assert_field price 29900 "单价"
assert_field enabled true "enabled 缺省为 true"
[[ "$(json_field createdAt)" != "" ]] || fail "应有 created_at"

http_call POST /v1/add-ons '{"name":"选手化妆","price":15000,"enabled":false}'
assert_status 200 "创建停用增值服务"
ADDON2="$(json_field id)"
assert_field enabled false "显式 enabled=false"
pass "增值服务创建与 enabled 默认值正常"

# 4. 参数校验
http_call POST /v1/add-ons '{"name":"","price":100}'
assert_status 400 "空名称"
assert_reason INVALID_ADD_ON_SERVICE_PARAMETER "空名称"
http_call POST /v1/add-ons '{"name":"摄影","price":-1}'
assert_status 400 "负单价"
assert_reason INVALID_ADD_ON_SERVICE_PARAMETER "负单价"
LONG_NAME="$(python3 -c 'print("a"*41)')"
http_call POST /v1/add-ons "{\"name\":\"${LONG_NAME}\",\"price\":0}"
assert_status 400 "名称超长"
assert_reason INVALID_ADD_ON_SERVICE_PARAMETER "名称超长"
LONG_SUMMARY="$(python3 -c 'print("摘"*101)')"
http_call POST /v1/add-ons "{\"name\":\"x\",\"price\":0,\"summary\":\"${LONG_SUMMARY}\"}"
assert_status 400 "摘要超长"
assert_reason INVALID_ADD_ON_SERVICE_PARAMETER "摘要超长"
pass "增值服务参数校验正常"

# 5. 列表、筛选与详情
http_call GET '/v1/add-ons?page_size=10'
assert_status 200 "增值服务列表"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("addOnServices", [])))
PY
)"
[[ "$COUNT" == "2" ]] || fail "列表应返回 2 条，实际 ${COUNT}"
http_call GET '/v1/add-ons?filter=enabled'
assert_status 200 "按启用状态筛选"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("addOnServices", [])))
PY
)"
[[ "$COUNT" == "1" ]] || fail "enabled=true 应返回 1 条，实际 ${COUNT}"
http_call GET "/v1/add-ons/${ADDON1}"
assert_status 200 "增值服务详情"
assert_field name 赛事摄影 "详情名称"
http_call GET "/v1/add-ons/not-a-uuid"
assert_status 400 "非法 ID"
assert_reason INVALID_ADD_ON_SERVICE_ID "非法 ID"
http_call GET "/v1/add-ons/01920000-0000-7000-8000-000000000099"
assert_status 404 "不存在"
assert_reason ADD_ON_SERVICE_NOT_FOUND "不存在"
pass "增值服务列表/筛选/详情/错误码正常"

# 6. 更新：enabled 缺省保持原值；显式修改生效
http_call PUT "/v1/add-ons/${ADDON1}" '{"name":"赛事摄影（升级版）","price":39900,"summary":"","detail":"新增精修 10 张。"}'
assert_status 200 "更新增值服务"
assert_field name 赛事摄影（升级版） "更新后名称"
assert_field price 39900 "更新后单价"
assert_field enabled true "更新缺省保持原 enabled"
assert_field detail "新增精修 10 张。" "更新后详情"
http_call PUT "/v1/add-ons/${ADDON1}" '{"name":"赛事摄影（升级版）","price":39900,"summary":"","detail":"新增精修 10 张。","enabled":false}'
assert_status 200 "停用增值服务"
assert_field enabled false "更新后 enabled"
http_call PUT "/v1/add-ons/${ADDON1}" '{"name":"","price":100}'
assert_status 400 "更新空名称"
assert_reason INVALID_ADD_ON_SERVICE_PARAMETER "更新空名称"
pass "增值服务更新与 enabled 保持逻辑正常"

# 7. 删除
http_call DELETE "/v1/add-ons/${ADDON2}"
assert_status 200 "删除增值服务"
http_call GET "/v1/add-ons/${ADDON2}"
assert_status 404 "删除后查询"
assert_reason ADD_ON_SERVICE_NOT_FOUND "删除后查询"
http_call DELETE "/v1/add-ons/${ADDON2}"
assert_status 404 "重复删除"
assert_reason ADD_ON_SERVICE_NOT_FOUND "重复删除"
pass "增值服务删除正常"

# 8. 数据库结构、索引、CHECK 与落库校验
python3 - "$DB_FILE" "$ADDON1" <<'PY' || fail "数据库结构与数据校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
addon_id = sys.argv[2]
row_sql = con.execute("select sql from sqlite_master where type='table' and name='add_on_services'").fetchone()
assert row_sql, "add_on_services 表不存在"
assert "price >= 0" in row_sql[0], row_sql[0]
indexes = {r[0] for r in con.execute("select name from sqlite_master where type='index'")}
assert "idx_add_on_services_enabled" in indexes, indexes
rows = con.execute("select id, name, price, summary, detail, enabled, created_at, updated_at from add_on_services").fetchall()
assert len(rows) == 1, len(rows)
r = rows[0]
assert r[0] == addon_id
assert r[1] == "赛事摄影（升级版）" and r[2] == 39900
assert r[3] == "" and r[4] == "新增精修 10 张。"
assert r[5] == 0
assert r[6] is not None and r[7] is not None
PY
pass "数据库表结构、索引、CHECK 与落库数据校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
