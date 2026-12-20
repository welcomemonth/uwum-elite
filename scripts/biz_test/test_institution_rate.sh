#!/usr/bin/env bash
# 赛事专属返点比例（institution_event_rates）流程测试脚本
# 覆盖：设置/upsert/查询单个/按赛事列表/按机构列表/删除 ->
#       参数校验（UUID、比例 0-10000、赛事/机构存在性）-> 边界值 0/10000 ->
#       鉴权（未登录 401、cs 403）-> admin_logs 审计（set/delete 前后变化）->
#       数据库表结构/唯一索引/CHECK 约束/落库数据校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18106}"
GRPC_PORT="${GRPC_PORT:-19106}"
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
CS_JAR="$TMP_DIR/cs_cookies.txt"
touch "$JAR" "$CS_JAR"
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
jar_call() {
  local jar="$1" method="$2" path="$3" data="${4:-}"
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    -b "$jar" -c "$jar")
  if [[ -n "$data" ]]; then
    args+=(--data "$data")
  fi
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "请求失败 ${method} ${path}"
}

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

login_jar() {
  local jar="$1" username="$2" password="$3"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    -b "$jar" -c "$jar" --data "{\"username\":\"${username}\",\"password\":\"${password}\"}" \
    "${BASE}/v1/admins/login")" || fail "登录请求失败 ${username}"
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
  if curl -s -o /dev/null "${BASE}/v1/admins/login"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/admins/login" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 管理员登录与鉴权
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "超级管理员登录"
ADMIN_ID="$(json_field id)"

http_call POST /v1/admins/create '{"admin":{"username":"cs01","password":"Init@12345","role":"cs","name":"客服小李"}}'
assert_status 200 "创建客服账号"
login_jar "$CS_JAR" cs01 "Init@12345"
assert_status 200 "客服登录"

# 准备两个机构与两场赛事
http_call POST /v1/institutions '{"name":"返点机构一","referral_code":"RATE-001"}'
assert_status 200 "创建机构一"
I1="$(json_field id)"
http_call POST /v1/institutions '{"name":"返点机构二","referral_code":"RATE-002","commission_rate":2500}'
assert_status 200 "创建机构二"
I2="$(json_field id)"
SEASON_ID="01920000-0000-7000-8000-00000000bbbb"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 返点赛事一\",\"level\":\"grade_a\",\"venue\":\"舞蹈中心\"}}"
assert_status 200 "创建赛事一"
EV1="$(json_field id)"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 返点赛事二\",\"level\":\"super\",\"venue\":\"二号馆\"}}"
assert_status 200 "创建赛事二"
EV2="$(json_field id)"

http_call GET "/v1/events/${EV1}/institution-rates" "" 0
assert_status 401 "未登录查看赛事返点列表"
assert_reason UNAUTHENTICATED "未登录查看赛事返点列表"
http_call PUT "/v1/events/${EV1}/institution-rates/${I1}" '{"commission_rate":2000}' 0
assert_status 401 "未登录设置赛事返点"
assert_reason UNAUTHENTICATED "未登录设置赛事返点"
http_call DELETE "/v1/events/${EV1}/institution-rates/${I1}" "" 0
assert_status 401 "未登录删除赛事返点"
assert_reason UNAUTHENTICATED "未登录删除赛事返点"

jar_call "$CS_JAR" GET "/v1/events/${EV1}/institution-rates"
assert_status 403 "客服查看赛事返点列表"
assert_reason PERMISSION_DENIED "客服查看赛事返点列表"
jar_call "$CS_JAR" GET "/v1/events/${EV1}/institution-rates/${I1}"
assert_status 403 "客服查看赛事返点详情"
assert_reason PERMISSION_DENIED "客服查看赛事返点详情"
jar_call "$CS_JAR" PUT "/v1/events/${EV1}/institution-rates/${I1}" '{"commission_rate":2000}'
assert_status 403 "客服设置赛事返点"
assert_reason PERMISSION_DENIED "客服设置赛事返点"
jar_call "$CS_JAR" DELETE "/v1/events/${EV1}/institution-rates/${I1}"
assert_status 403 "客服删除赛事返点"
assert_reason PERMISSION_DENIED "客服删除赛事返点"
jar_call "$CS_JAR" GET "/v1/institutions/${I1}/event-rates"
assert_status 403 "客服查看机构赛事返点列表"
assert_reason PERMISSION_DENIED "客服查看机构赛事返点列表"
pass "管理员登录、未登录 401 与客服 403 鉴权正常"

# 3. 设置（upsert）与查询单个
http_call PUT "/v1/events/${EV1}/institution-rates/${I1}" '{"commission_rate":2000}'
assert_status 200 "设置赛事专属比例 2000"
RATE_E1I1_ID="$(json_field id)"
assert_field eventId "$EV1" "设置返回 event_id"
assert_field institutionId "$I1" "设置返回 institution_id"
assert_field commissionRate 2000 "设置返回比例"
assert_field createdByAdminId "$ADMIN_ID" "设置返回操作管理员"
CREATED_AT="$(json_field createdAt || true)"
[[ -n "$CREATED_AT" ]] || fail "设置返回缺少 createdAt"
[[ -n "$(json_field updatedAt || true)" ]] || fail "设置返回缺少 updatedAt"

http_call GET "/v1/events/${EV1}/institution-rates/${I1}"
assert_status 200 "查询单个赛事专属比例"
assert_field id "$RATE_E1I1_ID" "查询单个 id"
assert_field commissionRate 2000 "查询单个比例"

# 同一 (event, institution) upsert：保留 id/created_at，更新比例/操作管理员
sleep 0.05
http_call PUT "/v1/events/${EV1}/institution-rates/${I1}" '{"commission_rate":3000}'
assert_status 200 "upsert 更新赛事专属比例"
assert_field id "$RATE_E1I1_ID" "upsert 保留 rate id"
assert_field commissionRate 3000 "upsert 更新比例"
assert_field createdByAdminId "$ADMIN_ID" "upsert 操作管理员"
python3 - "$BODY_FILE" "$CREATED_AT" <<'PY' || fail "upsert 不应改变 createdAt"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("createdAt") == sys.argv[2], (d.get("createdAt"), sys.argv[2])
assert d.get("updatedAt"), d
PY

# 其他组合与边界比例 0 / 10000
http_call PUT "/v1/events/${EV2}/institution-rates/${I1}" '{"commission_rate":10000}'
assert_status 200 "设置边界比例 10000"
assert_field commissionRate 10000 "边界比例 10000"
RATE_E2I1_ID="$(json_field id)"
http_call PUT "/v1/events/${EV1}/institution-rates/${I2}" '{"commission_rate":800}'
assert_status 200 "设置赛事一机构二比例"
RATE_E1I2_ID="$(json_field id)"
http_call PUT "/v1/events/${EV2}/institution-rates/${I2}" '{"commission_rate":0}'
assert_status 200 "设置边界比例 0"
assert_field commissionRate 0 "边界比例 0"
RATE_E2I2_ID="$(json_field id)"
pass "设置/upsert 与边界比例 0/10000 正常"

# 4. 参数校验
http_call PUT "/v1/events/${EV1}/institution-rates/${I1}" '{"commission_rate":-1}'
assert_status 400 "比例负数"
assert_reason INVALID_INSTITUTION_RATE_PARAMETER "比例负数"
http_call PUT "/v1/events/${EV1}/institution-rates/${I1}" '{"commission_rate":10001}'
assert_status 400 "比例超上限"
assert_reason INVALID_INSTITUTION_RATE_PARAMETER "比例超上限"
http_call PUT "/v1/events/01920000-0000-7000-8000-000000009999/institution-rates/${I1}" '{"commission_rate":1000}'
assert_status 404 "赛事不存在"
assert_reason EVENT_NOT_FOUND "赛事不存在"
http_call PUT "/v1/events/${EV1}/institution-rates/01920000-0000-7000-8000-000000009999" '{"commission_rate":1000}'
assert_status 404 "机构不存在"
assert_reason INSTITUTION_NOT_FOUND "机构不存在"
http_call PUT "/v1/events/not-a-uuid/institution-rates/${I1}" '{"commission_rate":1000}'
assert_status 400 "非法赛事 ID"
assert_reason INVALID_EVENT_ID "非法赛事 ID"
http_call PUT "/v1/events/${EV1}/institution-rates/not-a-uuid" '{"commission_rate":1000}'
assert_status 400 "非法机构 ID"
assert_reason INVALID_INSTITUTION_ID "非法机构 ID"
http_call GET "/v1/events/not-a-uuid/institution-rates/${I1}"
assert_status 400 "查询非法赛事 ID"
assert_reason INVALID_EVENT_ID "查询非法赛事 ID"
http_call GET "/v1/events/${EV1}/institution-rates/not-a-uuid"
assert_status 400 "查询非法机构 ID"
assert_reason INVALID_INSTITUTION_ID "查询非法机构 ID"
http_call GET "/v1/events/${EV1}/institution-rates/01920000-0000-7000-8000-000000009999"
assert_status 404 "查询不存在的比例"
assert_reason INSTITUTION_RATE_NOT_FOUND "查询不存在的比例"
http_call GET "/v1/events/01920000-0000-7000-8000-000000009999/institution-rates"
assert_status 404 "按不存在赛事列表"
assert_reason EVENT_NOT_FOUND "按不存在赛事列表"
http_call GET "/v1/events/not-a-uuid/institution-rates"
assert_status 400 "按非法赛事 ID 列表"
assert_reason INVALID_EVENT_ID "按非法赛事 ID 列表"
http_call GET "/v1/institutions/01920000-0000-7000-8000-000000009999/event-rates"
assert_status 404 "按不存在机构列表"
assert_reason INSTITUTION_NOT_FOUND "按不存在机构列表"
http_call GET "/v1/institutions/not-a-uuid/event-rates"
assert_status 400 "按非法机构 ID 列表"
assert_reason INVALID_INSTITUTION_ID "按非法机构 ID 列表"
pass "参数校验与存在性校验正常"

# 5. 列表：按赛事 / 按机构
http_call GET "/v1/events/${EV1}/institution-rates"
assert_status 200 "按赛事查询比例列表"
python3 - "$BODY_FILE" "$I1" "$I2" <<'PY' || fail "按赛事列表响应异常"
import json, sys
rates = json.load(open(sys.argv[1], encoding="utf-8")).get("rates") or []
assert len(rates) == 2, rates
by_inst = {r["institutionId"]: r for r in rates}
assert by_inst[sys.argv[2]]["commissionRate"] == 3000, by_inst
assert by_inst[sys.argv[3]]["commissionRate"] == 800, by_inst
for r in rates:
    assert r.get("id") and r.get("eventId"), r
PY

http_call GET "/v1/events/${EV2}/institution-rates"
assert_status 200 "按赛事二查询比例列表"
python3 - "$BODY_FILE" "$I1" "$I2" <<'PY' || fail "按赛事二列表响应异常"
import json, sys
rates = json.load(open(sys.argv[1], encoding="utf-8")).get("rates") or []
assert len(rates) == 2, rates
by_inst = {r["institutionId"]: r for r in rates}
assert by_inst[sys.argv[2]]["commissionRate"] == 10000, by_inst
assert by_inst[sys.argv[3]]["commissionRate"] == 0, by_inst
PY

http_call GET "/v1/institutions/${I1}/event-rates"
assert_status 200 "按机构查询比例列表"
python3 - "$BODY_FILE" "$EV1" "$EV2" <<'PY' || fail "按机构列表响应异常"
import json, sys
rates = json.load(open(sys.argv[1], encoding="utf-8")).get("rates") or []
assert len(rates) == 2, rates
by_event = {r["eventId"]: r for r in rates}
assert by_event[sys.argv[2]]["commissionRate"] == 3000, by_event
assert by_event[sys.argv[3]]["commissionRate"] == 10000, by_event
for r in rates:
    assert r.get("institutionId"), r
PY
pass "按赛事/按机构列表正常"

# 6. 删除
http_call DELETE "/v1/events/${EV1}/institution-rates/${I2}"
assert_status 200 "删除赛事一机构二比例"
http_call GET "/v1/events/${EV1}/institution-rates/${I2}"
assert_status 404 "删除后查询应为不存在"
assert_reason INSTITUTION_RATE_NOT_FOUND "删除后查询应为不存在"
http_call DELETE "/v1/events/${EV1}/institution-rates/${I2}"
assert_status 404 "重复删除"
assert_reason INSTITUTION_RATE_NOT_FOUND "重复删除"
http_call DELETE "/v1/events/not-a-uuid/institution-rates/${I2}"
assert_status 400 "删除非法赛事 ID"
assert_reason INVALID_EVENT_ID "删除非法赛事 ID"
http_call DELETE "/v1/events/${EV1}/institution-rates/not-a-uuid"
assert_status 400 "删除非法机构 ID"
assert_reason INVALID_INSTITUTION_ID "删除非法机构 ID"
http_call GET "/v1/events/${EV1}/institution-rates"
assert_status 200 "删除后赛事列表"
python3 - "$BODY_FILE" "$I1" <<'PY' || fail "删除后赛事列表异常"
import json, sys
rates = json.load(open(sys.argv[1], encoding="utf-8")).get("rates") or []
assert len(rates) == 1 and rates[0]["institutionId"] == sys.argv[2], rates
assert rates[0]["commissionRate"] == 3000, rates
PY
pass "删除与删除后查询正常"

# 7. 审计日志（admin_logs）
http_call GET "/v1/admin-logs?action=admin.institution_rate.set&target_id=${RATE_E1I1_ID}&page_size=10"
assert_status 200 "查询赛事返点设置日志"
python3 - "$BODY_FILE" "$RATE_E1I1_ID" "$ADMIN_ID" "$EV1" "$I1" <<'PY' || fail "设置审计日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 2, logs
for log in logs:
    assert log.get("action") == "admin.institution_rate.set", log
    assert log.get("targetType") == "institution_event_rate" and log.get("targetId") == sys.argv[2], log
    assert log.get("adminId") == sys.argv[3] and log.get("adminName") == "admin", log
logs.sort(key=lambda x: x.get("createdAt") or "")
first = json.loads(logs[0].get("detail") or "{}")
second = json.loads(logs[1].get("detail") or "{}")
assert first.get("before") is None, first
assert first.get("after", {}).get("commission_rate") == 2000, first
assert first.get("after", {}).get("event_id") == sys.argv[4], first
assert first.get("after", {}).get("institution_id") == sys.argv[5], first
assert second.get("before", {}).get("commission_rate") == 2000, second
assert second.get("after", {}).get("commission_rate") == 3000, second
PY

http_call GET "/v1/admin-logs?action=admin.institution_rate.set&target_id=${RATE_E2I2_ID}&page_size=10"
assert_status 200 "查询边界 0 比例设置日志"
python3 - "$BODY_FILE" "$EV2" "$I2" <<'PY' || fail "边界 0 比例审计日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
d = json.loads(logs[0].get("detail") or "{}")
assert d.get("before") is None, d
assert d.get("after", {}).get("commission_rate") == 0, d
assert d.get("after", {}).get("event_id") == sys.argv[2], d
assert d.get("after", {}).get("institution_id") == sys.argv[3], d
PY

http_call GET "/v1/admin-logs?action=admin.institution_rate.delete&page_size=10"
assert_status 200 "查询赛事返点删除日志"
python3 - "$BODY_FILE" "$RATE_E1I2_ID" "$EV1" "$I2" <<'PY' || fail "删除审计日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
log = logs[0]
assert log.get("action") == "admin.institution_rate.delete", log
assert log.get("targetType") == "institution_event_rate" and log.get("targetId") == sys.argv[2], log
d = json.loads(log.get("detail") or "{}")
assert d.get("before", {}).get("commission_rate") == 800, d
assert d.get("before", {}).get("event_id") == sys.argv[3], d
assert d.get("before", {}).get("institution_id") == sys.argv[4], d
assert d.get("after") is None, d
PY
pass "写入/删除审计日志（action/target/detail 前后变化）正常"

# 8. 数据库结构、索引、约束与落库数据校验
python3 - "$DB_FILE" "$ADMIN_ID" "$EV1" "$EV2" "$I1" "$I2" "$RATE_E1I1_ID" "$RATE_E2I1_ID" "$RATE_E2I2_ID" <<'PY' || fail "数据库结构与数据校验失败"
import json, sqlite3, sys
db, admin_id, ev1, ev2, i1, i2, r_e1i1, r_e2i1, r_e2i2 = sys.argv[1:10]
con = sqlite3.connect(db)

tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "institution_event_rates" in tables, tables
assert "admin_logs" in tables, tables

cols = [c[1] for c in con.execute('pragma table_info("institution_event_rates")')]
for c in ("id", "event_id", "institution_id", "commission_rate", "created_by_admin_id", "created_at", "updated_at"):
    assert c in cols, cols

idx = {r[0]: (r[1] or "") for r in con.execute("select name, sql from sqlite_master where type='index' and tbl_name='institution_event_rates'")}
uq = idx.get("uq_institution_event_rates_event_institution", "")
assert "UNIQUE" in uq.upper() and "event_id" in uq and "institution_id" in uq, (uq, idx.keys())
assert "idx_institution_event_rates_institution" in idx, idx.keys()

table_sql = con.execute("select sql from sqlite_master where type='table' and name='institution_event_rates'").fetchone()[0]
assert "CHECK" in table_sql.upper() and "10000" in table_sql and "commission_rate" in table_sql, table_sql

rows = con.execute(
    "select id, event_id, institution_id, commission_rate, created_by_admin_id, created_at, updated_at from institution_event_rates"
).fetchall()
by_pair = {(r[1], r[2]): r for r in rows}
assert len(rows) == 3, rows
r1 = by_pair[(ev1, i1)]
assert r1[0] == r_e1i1 and r1[3] == 3000 and r1[4] == admin_id, r1
assert r1[5] is not None and r1[6] is not None, r1
r2 = by_pair[(ev2, i1)]
assert r2[0] == r_e2i1 and r2[3] == 10000 and r2[4] == admin_id, r2
r3 = by_pair[(ev2, i2)]
assert r3[0] == r_e2i2 and r3[3] == 0 and r3[4] == admin_id, r3

# 数据库唯一索引与 CHECK 约束真实生效
def expect_integrity_error(sql, params=()):
    try:
        con.execute(sql, params)
        con.commit()
    except sqlite3.IntegrityError:
        con.rollback()
        return
    raise AssertionError("期望数据库约束拒绝: " + sql)

expect_integrity_error(
    "insert into institution_event_rates (id, event_id, institution_id, commission_rate, created_at, updated_at) values (?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)",
    ("01920000-0000-7000-8000-00000000cc01", ev1, i1, 500))
expect_integrity_error(
    "insert into institution_event_rates (id, event_id, institution_id, commission_rate, created_at, updated_at) values (?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)",
    ("01920000-0000-7000-8000-00000000cc02", "01920000-0000-7000-8000-00000000dd02", "01920000-0000-7000-8000-00000000ee02", -1))
expect_integrity_error(
    "insert into institution_event_rates (id, event_id, institution_id, commission_rate, created_at, updated_at) values (?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)",
    ("01920000-0000-7000-8000-00000000cc03", "01920000-0000-7000-8000-00000000dd03", "01920000-0000-7000-8000-00000000ee03", 10001))
expect_integrity_error(
    "update institution_event_rates set commission_rate = 10001 where id = ?", (r_e1i1,))
expect_integrity_error(
    "update institution_event_rates set commission_rate = -1 where id = ?", (r_e1i1,))

# admin_logs 落库校验
log_rows = con.execute(
    "select admin_id, action, target_type, target_id, detail, created_at from admin_logs where target_type = 'institution_event_rate'").fetchall()
assert len(log_rows) == 6, log_rows
by_action = {}
for admin, action, target_type, target_id, detail, created_at in log_rows:
    assert admin == admin_id, (admin, admin_id)
    assert target_type == "institution_event_rate" and created_at is not None
    d = json.loads(detail)
    assert "before" in d and "after" in d, d
    by_action.setdefault(action, []).append((target_id, d))
assert len(by_action.get("admin.institution_rate.set", [])) == 5, by_action
assert len(by_action.get("admin.institution_rate.delete", [])) == 1, by_action
delete_log = by_action["admin.institution_rate.delete"][0]
assert delete_log[1]["before"]["commission_rate"] == 800 and delete_log[1]["after"] is None, delete_log
PY
pass "数据库表结构、唯一索引、CHECK 约束、落库数据与审计日志校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
