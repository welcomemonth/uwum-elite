#!/usr/bin/env bash
# 客服与系统模块（settings / admin_logs / cs_tickets / admins v6）流程测试脚本
# 覆盖：管理员 v6 登录（super_admin/admin/cs 角色）-> 账号创建/校验/停用/重置密码 ->
#       内容配置公开读取与后台更新（JSON 校验、权限、操作日志） ->
#       客服工单登记/流转/权限隔离/筛选 -> 操作日志查询与权限 ->
#       鉴权与数据库结构/约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18095}"
GRPC_PORT="${GRPC_PORT:-19095}"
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
ADMIN2_JAR="$TMP_DIR/admin2_cookies.txt"
touch "$JAR" "$CS_JAR" "$ADMIN2_JAR"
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
# jar_call <jar> <method> <path> [data]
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

# 2. 种子管理员登录（v6 admins）
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "种子管理员登录"
assert_field username admin "种子账号 username"
assert_field role super_admin "种子账号 role"
assert_field status active "种子账号 status"
http_call GET /v1/admins/current "" 1
assert_status 200 "当前管理员"
assert_field username admin "当前管理员 username"
pass "超级管理员登录与当前账号信息正常"

# 3. 账号管理（super_admin 专属）与校验
http_call POST /v1/admins/create '{"admin":{"username":"cs01","password":"Init@12345","role":"cs","name":"客服小李"}}'
assert_status 200 "创建客服账号"
CS_ID="$(json_field id)"
assert_field username cs01 "客服 username"
assert_field role cs "客服 role"
assert_field status active "客服初始状态"
python3 - "$BODY_FILE" <<'PY' || fail "创建账号响应不应包含密码"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("password") in (None, ""), d
PY
http_call POST /v1/admins/create '{"admin":{"username":"cs01","password":"Init@12345","role":"cs","name":"重复"}}'
assert_status 409 "重复账号"
assert_reason ADMIN_USERNAME_EXISTS "重复账号"
http_call POST /v1/admins/create '{"admin":{"username":"cs02","password":"123","role":"cs","name":"弱密码"}}'
assert_status 400 "弱密码"
assert_reason INVALID_ADMIN_PARAMETER "弱密码"
http_call POST /v1/admins/create '{"admin":{"username":"cs03","password":"Init@12345","role":"other","name":"非法角色"}}'
assert_status 400 "非法角色"
assert_reason INVALID_ADMIN_PARAMETER "非法角色"
http_call POST /v1/admins/create '{"admin":{"username":"admin2","password":"Admin@12345","role":"admin","name":"管理员乙"}}'
assert_status 200 "创建普通管理员"
ADMIN2_ID="$(json_field id)"
assert_field role admin "普通管理员 role"

# 3.1 登录客服与普通管理员
login_jar "$CS_JAR" cs01 "Init@12345"
assert_status 200 "客服登录"
jar_call "$CS_JAR" GET /v1/admins/current
assert_status 200 "客服当前账号"
assert_field role cs "客服当前 role"
login_jar "$ADMIN2_JAR" admin2 "Admin@12345"
assert_status 200 "普通管理员登录"

# 普通管理员与客服不能创建账号
jar_call "$ADMIN2_JAR" POST /v1/admins/create '{"admin":{"username":"cs04","password":"Init@12345","role":"cs","name":"x"}}'
assert_status 403 "普通管理员创建账号"
assert_reason PERMISSION_DENIED "普通管理员创建账号"
jar_call "$CS_JAR" POST /v1/admins/create '{"admin":{"username":"cs05","password":"Init@12345","role":"cs","name":"x"}}'
assert_status 403 "客服创建账号"
assert_reason PERMISSION_DENIED "客服创建账号"
pass "账号创建/唯一约束/角色权限正常"

# 4. 内容配置（public GET / admin PUT）
http_call GET /v1/contents/announcement "" 0
assert_status 200 "公开读取未配置内容"
python3 - "$BODY_FILE" <<'PY' || fail "未配置内容应返回空对象"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("key") == "announcement" and d.get("value") == "{}", d
assert d.get("updatedAt") in (None, ""), d
PY
http_call GET /v1/contents/unknown_key "" 0
assert_status 404 "未注册内容 key"
assert_reason CONTENT_NOT_FOUND "未注册内容 key"
jar_call "$CS_JAR" PUT /v1/contents/announcement '{"value":"{\"text\":\"x\"}"}'
assert_status 403 "客服更新内容"
assert_reason PERMISSION_DENIED "客服更新内容"
http_call PUT /v1/contents/announcement '{"value":"not-json"}'
assert_status 400 "非法内容 JSON"
assert_reason INVALID_CONTENT_PARAMETER "非法内容 JSON"
http_call PUT /v1/contents/announcement '{"value":"[1,2]"}'
assert_status 400 "内容 value 不是对象"
assert_reason INVALID_CONTENT_PARAMETER "内容 value 不是对象"
http_call PUT /v1/contents/unknown_key '{"value":"{}"}'
assert_status 404 "更新未注册 key"
assert_reason CONTENT_NOT_FOUND "更新未注册 key"
http_call PUT /v1/contents/announcement '{"value":"{\"text\":\"1 月 20 日抽签\",\"online_at\":\"2027-01-15T00:00:00Z\"}"}'
assert_status 200 "更新公告内容"
python3 - "$BODY_FILE" <<'PY' || fail "更新内容响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
v = json.loads(d.get("value", ""))
assert v.get("text") == "1 月 20 日抽签", d
assert d.get("updatedAt"), d
PY
http_call GET /v1/contents/announcement "" 0
assert_status 200 "公开读取已更新内容"
python3 - "$BODY_FILE" <<'PY' || fail "公开内容响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
v = json.loads(d.get("value", ""))
assert v.get("text") == "1 月 20 日抽签", d
PY
pass "内容配置公开读取/后台更新/校验正常"

# 5. 客服工单
ORDER_ID="01920000-0000-7000-8000-00000000f001"
REG_ID="01920000-0000-7000-8000-00000000f002"
jar_call "$CS_JAR" POST /v1/cs-tickets "{\"type\":\"refund\",\"user_name\":\" 张小雨 \",\"phone\":\" 13812345678 \",\"content\":\" 孩子伤病需退赛 \",\"related_order_id\":\"${ORDER_ID}\",\"related_registration_id\":\"${REG_ID}\"}"
assert_status 200 "客服登记工单"
T1="$(json_field id)"
python3 - "$BODY_FILE" "$CS_ID" "$ORDER_ID" "$REG_ID" <<'PY' || fail "工单响应异常"
import json, sys
raw = open(sys.argv[1], encoding="utf-8").read()
assert "13812345678" not in raw, "工单响应不应包含明文手机号"
d = json.loads(raw)
assert d.get("type") == "refund" and d.get("status") == "pending", d
assert d.get("userName") == "张小雨" and d.get("content") == "孩子伤病需退赛", d
assert d.get("phoneMasked") == "138****5678", d
assert d.get("createdByAdminId") == sys.argv[2], d
assert d.get("relatedOrderId") == sys.argv[3] and d.get("relatedRegistrationId") == sys.argv[4], d
assert d.get("createdAt") and d.get("updatedAt"), d
PY
# 超级管理员登记另一条工单
http_call POST /v1/cs-tickets '{"type":"no_id_card","user_name":"李大卫","phone":"13900139000","content":"无证件号报名登记"}'
assert_status 200 "管理员登记工单"
T2="$(json_field id)"

# cs 只能看自己登记的；管理员看全部
jar_call "$CS_JAR" GET '/v1/cs-tickets?page_size=10'
assert_status 200 "客服查看工单列表"
python3 - "$BODY_FILE" "$T1" <<'PY' || fail "客服应只看到自己登记的工单"
import json, sys
tickets = json.load(open(sys.argv[1], encoding="utf-8")).get("tickets") or []
assert len(tickets) == 1 and tickets[0]["id"] == sys.argv[2], tickets
PY
http_call GET '/v1/cs-tickets?page_size=10'
assert_status 200 "管理员查看工单列表"
python3 - "$BODY_FILE" <<'PY' || fail "管理员应看到全部工单"
import json, sys
tickets = json.load(open(sys.argv[1], encoding="utf-8")).get("tickets") or []
assert len(tickets) == 2, tickets
PY
jar_call "$CS_JAR" GET "/v1/cs-tickets/${T2}"
assert_status 404 "客服查看他人工单"
assert_reason CS_TICKET_NOT_FOUND "客服查看他人工单"
jar_call "$CS_JAR" PUT "/v1/cs-tickets/${T2}" '{"status":"processing","remark":"越权"}'
assert_status 404 "客服更新他人工单"
assert_reason CS_TICKET_NOT_FOUND "客服更新他人工单"

# 状态流转与审计
jar_call "$CS_JAR" PUT "/v1/cs-tickets/${T1}" '{"status":"processing","remark":" 已电话联系 "}'
assert_status 200 "工单流转 processing"
assert_field status processing "processing 状态"
assert_field remark 已电话联系 "remark 去空白"
jar_call "$CS_JAR" PUT "/v1/cs-tickets/${T1}" '{"status":"done"}'
assert_status 200 "工单流转 done"
assert_field status done "done 状态"
jar_call "$CS_JAR" PUT "/v1/cs-tickets/${T1}" '{"status":"processing"}'
assert_status 400 "终态回退"
assert_reason INVALID_CS_TICKET_STATUS "终态回退"
http_call PUT "/v1/cs-tickets/${T2}" '{"status":"processing","remark":"转退款工单"}'
assert_status 200 "管理员处理工单"
assert_field status processing "管理员处理状态"
jar_call "$CS_JAR" PUT "/v1/cs-tickets/${T1}" '{"status":"bogus"}'
assert_status 400 "未知状态"
assert_reason INVALID_CS_TICKET_STATUS "未知状态"
jar_call "$CS_JAR" PUT /v1/cs-tickets/not-a-uuid '{"status":"processing"}'
assert_status 400 "非法工单 ID"
assert_reason INVALID_CS_TICKET_ID "非法工单 ID"
http_call PUT /v1/cs-tickets/01920000-0000-7000-8000-000000009999 '{"status":"processing"}'
assert_status 404 "工单不存在"
assert_reason CS_TICKET_NOT_FOUND "工单不存在"

# 工单校验与筛选
jar_call "$CS_JAR" POST /v1/cs-tickets '{"type":"bad","phone":"13800138000","content":"x"}'
assert_status 400 "非法工单类型"
assert_reason INVALID_CS_TICKET_PARAMETER "非法工单类型"
jar_call "$CS_JAR" POST /v1/cs-tickets '{"type":"refund","phone":"12345","content":"x"}'
assert_status 400 "工单非法手机号"
assert_reason INVALID_CS_TICKET_PARAMETER "工单非法手机号"
LONG_CONTENT="$(python3 -c 'print("字"*1001)')"
jar_call "$CS_JAR" POST /v1/cs-tickets "{\"type\":\"refund\",\"phone\":\"13800138000\",\"content\":\"${LONG_CONTENT}\"}"
assert_status 400 "工单内容超长"
assert_reason INVALID_CS_TICKET_PARAMETER "工单内容超长"
http_call GET '/v1/cs-tickets?status=processing'
assert_status 200 "按状态筛选工单"
python3 - "$BODY_FILE" "$T2" <<'PY' || fail "按状态筛选异常"
import json, sys
tickets = json.load(open(sys.argv[1], encoding="utf-8")).get("tickets") or []
assert len(tickets) == 1 and tickets[0]["id"] == sys.argv[2], tickets
PY
http_call GET '/v1/cs-tickets?type=refund'
assert_status 200 "按类型筛选工单"
python3 - "$BODY_FILE" "$T1" <<'PY' || fail "按类型筛选异常"
import json, sys
tickets = json.load(open(sys.argv[1], encoding="utf-8")).get("tickets") or []
assert len(tickets) == 1 and tickets[0]["id"] == sys.argv[2], tickets
PY
pass "客服工单登记/流转/权限隔离/筛选正常"

# 6. 操作日志查询
jar_call "$CS_JAR" GET /v1/admin-logs
assert_status 403 "客服查看操作日志"
assert_reason PERMISSION_DENIED "客服查看操作日志"
jar_call "$ADMIN2_JAR" GET /v1/admin-logs
assert_status 200 "普通管理员查看操作日志"
http_call GET '/v1/admin-logs?action=admin.content.update&target_id=announcement'
assert_status 200 "按动作筛选操作日志"
python3 - "$BODY_FILE" "$CS_ID" <<'PY' || fail "内容更新日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
log = logs[0]
assert log.get("action") == "admin.content.update", log
assert log.get("targetType") == "settings" and log.get("targetId") == "announcement", log
assert log.get("adminName") == "admin", log
assert log.get("detail"), log
PY
http_call GET "/v1/admin-logs?admin_id=${CS_ID}&action=admin.cs_ticket.create"
assert_status 200 "按操作人与动作筛选"
python3 - "$BODY_FILE" "$CS_ID" "$T1" <<'PY' || fail "工单创建日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
log = logs[0]
assert log.get("adminId") == sys.argv[2] and log.get("targetId") == sys.argv[3], log
assert log.get("targetType") == "cs_ticket" and log.get("adminName") == "客服小李", log
PY
http_call GET "/v1/admin-logs?action=admin.cs_ticket.update&target_id=${T1}"
assert_status 200 "按目标查询工单流转日志"
python3 - "$BODY_FILE" <<'PY' || fail "工单流转日志数量异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 2, logs
PY
http_call GET '/v1/admin-logs?page_size=1'
assert_status 200 "操作日志分页"
python3 - "$BODY_FILE" <<'PY' || fail "操作日志分页异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("logs") or []) == 1, d
assert d.get("nextPageToken"), d
PY
pass "操作日志查询/筛选/分页与权限正常"

# 7. 账号停用/启用/重置密码
http_call PUT /v1/admins/update "{\"admin\":{\"id\":\"${ADMIN2_ID}\",\"status\":\"disabled\"},\"update_mask\":\"status\"}"
assert_status 200 "停用普通管理员"
assert_field status disabled "停用后状态"
login_jar "$ADMIN2_JAR" admin2 "Admin@12345"
assert_status 403 "停用账号登录"
assert_reason ADMIN_DISABLED "停用账号登录"
http_call PUT /v1/admins/update "{\"admin\":{\"id\":\"${ADMIN2_ID}\",\"status\":\"active\"},\"update_mask\":\"status\"}"
assert_status 200 "启用普通管理员"
assert_field status active "启用后状态"
http_call PUT /v1/admins/update "{\"admin\":{\"id\":\"${ADMIN2_ID}\",\"password\":\"Reset@12345\"},\"update_mask\":\"password\"}"
assert_status 200 "重置密码"
login_jar "$ADMIN2_JAR" admin2 "Admin@12345"
assert_status 401 "旧密码失效"
assert_reason INVALID_CREDENTIALS "旧密码失效"
login_jar "$ADMIN2_JAR" admin2 "Reset@12345"
assert_status 200 "新密码登录"
pass "账号停用/启用/重置密码正常"

# 8. 数据库结构、索引与落库校验
python3 - "$DB_FILE" "$CS_ID" "$ADMIN2_ID" "$T1" "$T2" "$CS_ID" <<'PY' || fail "数据库结构与数据校验失败"
import json, sqlite3, sys
db, cs_id, admin2_id, t1, t2 = sys.argv[1:6]
con = sqlite3.connect(db)
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
for t in ("admins", "settings", "admin_logs", "cs_tickets"):
    assert t in tables, (t, tables)

# admins v6 字段与唯一索引
admin_cols = [c[1] for c in con.execute('pragma table_info("admins")')]
for c in ("id", "username", "name", "password_hash", "role", "status", "last_login_at", "created_at", "updated_at"):
    assert c in admin_cols, admin_cols
for old in ("email", "avatar", "access", "password"):
    assert old not in admin_cols, admin_cols
admins = {r[0]: r for r in con.execute("select username, name, password_hash, role, status, last_login_at from admins")}
assert admins["admin"][1] == "admin" and admins["admin"][3] == "super_admin" and admins["admin"][4] == "active", admins["admin"]
assert admins["admin"][2].startswith("$2"), admins["admin"]
assert admins["cs01"][3] == "cs" and admins["cs01"][1] == "客服小李", admins["cs01"]
assert admins["admin2"][3] == "admin" and admins["admin2"][4] == "active", admins["admin2"]
assert admins["admin"][5] is not None and admins["cs01"][5] is not None, admins

# settings 主键为 key
settings_cols = con.execute('pragma table_info("settings")').fetchall()
assert [c[1] for c in settings_cols if c[5] == 1] == ["key"], settings_cols
row = con.execute("select value from settings where key = 'announcement'").fetchone()
assert row and json.loads(row[0])["text"] == "1 月 20 日抽签", row

# admin_logs 只追加：无 updated_at
log_cols = [c[1] for c in con.execute('pragma table_info("admin_logs")')]
for c in ("id", "admin_id", "action", "target_type", "target_id", "detail", "created_at"):
    assert c in log_cols, log_cols
assert "updated_at" not in log_cols, log_cols
content_logs = con.execute("select admin_id, target_type, target_id, detail from admin_logs where action = 'admin.content.update'").fetchall()
assert len(content_logs) == 1 and content_logs[0][1:] == ("settings", "announcement", content_logs[0][3]), content_logs
assert json.loads(content_logs[0][3])["key"] == "announcement"
create_logs = con.execute("select admin_id from admin_logs where action = 'admin.cs_ticket.create' and target_id = ?", (t1,)).fetchall()
assert len(create_logs) == 1 and create_logs[0][0] == cs_id, create_logs
update_logs = con.execute("select count(*) from admin_logs where action = 'admin.cs_ticket.update' and target_id = ?", (t1,)).fetchone()[0]
assert update_logs == 2, update_logs

# cs_tickets 落库
tickets = {r[0]: r for r in con.execute("select id, type, user_name, phone, content, related_order_id, related_registration_id, status, remark, created_by_admin_id from cs_tickets")}
assert len(tickets) == 2, tickets
r1 = tickets[t1]
assert r1[1] == "refund" and r1[2] == "张小雨" and r1[3] == "13812345678" and r1[4] == "孩子伤病需退赛", r1
assert r1[5] == "01920000-0000-7000-8000-00000000f001" and r1[6] == "01920000-0000-7000-8000-00000000f002", r1
assert r1[7] == "done" and r1[8] == "已电话联系" and r1[9] == cs_id, r1
r2 = tickets[t2]
assert r2[1] == "no_id_card" and r2[7] == "processing" and r2[8] == "转退款工单", r2

# 索引
idx = {r[0]: (r[1] or "") for r in con.execute("select name, sql from sqlite_master where type='index'")}
assert "uq_admins_username" in idx and "UNIQUE" in idx["uq_admins_username"].upper(), idx.keys()
for name in ("idx_cs_tickets_status", "idx_cs_tickets_order", "idx_cs_tickets_registration",
             "idx_admin_logs_admin", "idx_admin_logs_target"):
    assert name in idx, (name, idx.keys())
PY
pass "数据库表结构、索引与落库数据校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
