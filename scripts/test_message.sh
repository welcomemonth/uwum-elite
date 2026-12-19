#!/usr/bin/env bash
# 通知记录（message_logs）业务流程测试脚本
# 覆盖：创建通知（字段归一化/脱敏返回/幂等键去重）-> 参数校验 ->
#       单条发送（成功幂等）-> 失败累加重试与 last_error ->
#       到期任务批量发送（定时未到/达到重试上限跳过）-> 重试上限拒绝 ->
#       列表筛选/分页/详情 -> 鉴权与数据库约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18094}"
GRPC_PORT="${GRPC_PORT:-19094}"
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
SMS_MOCK=1 WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do
  if curl -s -o /dev/null "${BASE}/v1/messages"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/messages" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 管理员登录
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/messages "" 0
assert_status 401 "未登录访问通知列表"
pass "管理员登录与未登录拦截正常"

# 3. 创建通知与幂等键去重
TARGET1="01920000-0000-7000-8000-000000000a01"
TARGET2="01920000-0000-7000-8000-000000000a02"
USER2="01920000-0000-7000-8000-000000000b02"
http_call POST /v1/messages "{\"scene\":\" lottery_remind \",\"target_type\":\"lottery_entry\",\"target_id\":\"${TARGET1}\",\"phone\":\" 13800138000 \",\"template\":\" SMS_1 \",\"dedupe_key\":\" lottery_remind:${TARGET1} \"}"
assert_status 200 "创建通知（幂等键）"
MSG1="$(json_field id)"
python3 - "$BODY_FILE" <<'PY' || fail "创建通知响应异常"
import json, sys
raw = open(sys.argv[1], encoding="utf-8").read()
assert "13800138000" not in raw, "响应不应包含明文手机号"
d = json.loads(raw)
assert d.get("scene") == "lottery_remind", d
assert d.get("targetType") == "lottery_entry" and d.get("targetId"), d
assert d.get("phoneMasked") == "138****8000", d
assert d.get("template") == "SMS_1", d
assert d.get("status") == "pending" and d.get("attempts") in (0, None), d
assert d.get("dedupeKey"), d
assert d.get("createdAt") and d.get("updatedAt"), d
PY
# 相同幂等键返回已有记录
http_call POST /v1/messages "{\"scene\":\"lottery_remind\",\"target_type\":\"lottery_entry\",\"target_id\":\"${TARGET2}\",\"phone\":\"13900139000\",\"dedupe_key\":\"lottery_remind:${TARGET1}\"}"
assert_status 200 "重复幂等键"
assert_field id "$MSG1" "幂等返回同一记录"
assert_field phoneMasked "138****8000" "幂等返回原手机号"

# 无幂等键创建其他记录
http_call POST /v1/messages "{\"scene\":\"refund_result\",\"target_type\":\"refund_ticket\",\"target_id\":\"${TARGET2}\",\"user_id\":\"${USER2}\",\"phone\":\"13700137000\",\"template\":\"SMS_2\"}"
assert_status 200 "创建退款结果通知"
MSG2="$(json_field id)"
http_call POST /v1/messages "{\"scene\":\"lottery_result\",\"target_type\":\"lottery_entry\",\"target_id\":\"${TARGET2}\",\"phone\":\"13900139000\",\"template\":\"SMS_3\",\"scheduled_at\":\"2030-01-01T00:00:00Z\"}"
assert_status 200 "创建定时通知"
MSG3="$(json_field id)"
assert_field status pending "定时通知初始状态"
http_call POST /v1/messages "{\"scene\":\"lottery_result\",\"target_type\":\"lottery_entry\",\"target_id\":\"${TARGET2}\",\"phone\":\"13600136000\",\"template\":\"mock_fail\"}"
assert_status 200 "创建模拟失败通知"
MSG4="$(json_field id)"

# 参数校验
http_call POST /v1/messages '{"scene":"  ","target_type":"lottery_entry","target_id":"01920000-0000-7000-8000-000000000a01","phone":"13800138000"}'
assert_status 400 "空 scene"
assert_reason INVALID_MESSAGE_PARAMETER "空 scene"
http_call POST /v1/messages '{"scene":"lottery_remind","target_type":"lottery_entry","target_id":"01920000-0000-7000-8000-000000000a01","phone":"12345"}'
assert_status 400 "非法手机号"
assert_reason INVALID_MESSAGE_PARAMETER "非法手机号"
http_call POST /v1/messages '{"scene":"lottery_remind","target_type":"lottery_entry","target_id":"not-a-uuid","phone":"13800138000"}'
assert_status 400 "非法 target_id"
assert_reason INVALID_MESSAGE_PARAMETER "非法 target_id"
pass "创建通知与幂等键去重正常"

# 4. 发送与失败重试
http_call POST "/v1/messages/${MSG1}/send" '{}'
assert_status 200 "发送通知"
python3 - "$BODY_FILE" <<'PY' || fail "发送成功响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("status") == "sent" and d.get("attempts") == 1, d
assert d.get("sentAt"), d
assert d.get("lastError") in (None, ""), d
PY
SENT_AT="$(json_field sentAt)"
http_call POST "/v1/messages/${MSG1}/send" '{}'
assert_status 200 "重复发送幂等"
assert_field status sent "重复发送状态"
assert_field attempts 1 "重复发送不累加 attempts"
assert_field sentAt "$SENT_AT" "重复发送不刷新 sentAt"

http_call POST "/v1/messages/${MSG4}/send" '{}'
assert_status 200 "首次发送失败仍返回日志"
assert_field status failed "首次失败状态"
assert_field attempts 1 "首次失败 attempts"
http_call POST "/v1/messages/${MSG4}/send" '{}'
assert_status 200 "第二次发送失败"
assert_field status failed "第二次失败状态"
assert_field attempts 2 "第二次失败 attempts"
python3 - "$BODY_FILE" <<'PY' || fail "失败日志缺少 lastError"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("lastError"), d
PY
pass "单条发送、幂等与失败记录正常"

# 5. 到期任务批量发送
http_call POST /v1/messages/dispatch '{"limit":10}'
assert_status 200 "批量发送到期通知"
python3 - "$BODY_FILE" <<'PY' || fail "批量发送统计异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("sent") == 1 and d.get("failed") == 1 and d.get("total") == 2, d
PY
http_call GET "/v1/messages/${MSG2}"
assert_status 200 "批量后查询 MSG2"
assert_field status sent "MSG2 已发送"
assert_field attempts 1 "MSG2 attempts"
http_call GET "/v1/messages/${MSG4}"
assert_status 200 "批量后查询 MSG4"
assert_field status failed "MSG4 仍失败"
assert_field attempts 3 "MSG4 达到重试上限"
http_call GET "/v1/messages/${MSG3}"
assert_status 200 "批量后查询 MSG3"
assert_field status pending "定时未到保持 pending"
assert_field attempts 0 "定时未到 attempts=0"
http_call POST "/v1/messages/${MSG4}/send" '{}'
assert_status 400 "超过重试上限"
assert_reason MESSAGE_ATTEMPTS_EXCEEDED "超过重试上限"
http_call POST /v1/messages/dispatch '{}'
assert_status 200 "无到期任务"
python3 - "$BODY_FILE" <<'PY' || fail "无到期任务统计异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("sent") == 0 and d.get("failed") == 0 and d.get("total") == 0, d
PY
pass "到期任务批量发送与重试上限正常"

# 6. 列表筛选、分页与详情
http_call GET '/v1/messages?page_size=10'
assert_status 200 "通知列表"
python3 - "$BODY_FILE" "$MSG1" "$MSG2" "$MSG3" "$MSG4" <<'PY' || fail "通知列表响应异常"
import json, sys
msgs = json.load(open(sys.argv[1], encoding="utf-8")).get("messages") or []
assert len(msgs) == 4, msgs
by_id = {m["id"]: m for m in msgs}
assert by_id[sys.argv[2]]["status"] == "sent" and by_id[sys.argv[2]]["phoneMasked"] == "138****8000", by_id[sys.argv[2]]
assert by_id[sys.argv[3]]["userId"] == "01920000-0000-7000-8000-000000000b02", by_id[sys.argv[3]]
assert by_id[sys.argv[4]]["scheduledAt"] and by_id[sys.argv[4]]["status"] == "pending", by_id[sys.argv[4]]
assert by_id[sys.argv[5]]["status"] == "failed" and by_id[sys.argv[5]]["attempts"] == 3 and by_id[sys.argv[5]]["lastError"], by_id[sys.argv[5]]
PY
http_call GET '/v1/messages?scene=lottery_remind'
assert_status 200 "按 scene 筛选"
python3 - "$BODY_FILE" "$MSG1" <<'PY' || fail "按场景筛选异常"
import json, sys
msgs = json.load(open(sys.argv[1], encoding="utf-8")).get("messages") or []
assert len(msgs) == 1 and msgs[0]["id"] == sys.argv[2], msgs
PY
http_call GET '/v1/messages?status=failed'
assert_status 200 "按 status 筛选"
python3 - "$BODY_FILE" "$MSG4" <<'PY' || fail "按状态筛选异常"
import json, sys
msgs = json.load(open(sys.argv[1], encoding="utf-8")).get("messages") or []
assert len(msgs) == 1 and msgs[0]["id"] == sys.argv[2], msgs
PY
http_call GET '/v1/messages?target_type=refund_ticket'
assert_status 200 "按 target_type 筛选"
python3 - "$BODY_FILE" "$MSG2" <<'PY' || fail "按目标类型筛选异常"
import json, sys
msgs = json.load(open(sys.argv[1], encoding="utf-8")).get("messages") or []
assert len(msgs) == 1 and msgs[0]["id"] == sys.argv[2], msgs
PY
http_call GET "/v1/messages?target_id=${TARGET1}"
assert_status 200 "按 target_id 筛选"
python3 - "$BODY_FILE" "$MSG1" <<'PY' || fail "按目标 ID 筛选异常"
import json, sys
msgs = json.load(open(sys.argv[1], encoding="utf-8")).get("messages") or []
assert len(msgs) == 1 and msgs[0]["id"] == sys.argv[2], msgs
PY
http_call GET '/v1/messages?status=unknown'
assert_status 400 "非法状态筛选"
assert_reason INVALID_MESSAGE_PARAMETER "非法状态筛选"
http_call GET '/v1/messages?page_size=2'
assert_status 200 "分页第一页"
NEXT_TOKEN="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("messages") or []) == 2, d
assert d.get("nextPageToken"), d
print(d["nextPageToken"])
PY
)" || fail "分页响应异常"
http_call GET "/v1/messages?page_size=2&page_token=${NEXT_TOKEN}"
assert_status 200 "分页第二页"
python3 - "$BODY_FILE" <<'PY' || fail "分页第二页异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("messages") or []) == 2, d
PY
http_call GET "/v1/messages/${MSG1}"
assert_status 200 "通知详情"
assert_field id "$MSG1" "通知详情 ID"
http_call GET /v1/messages/not-a-uuid
assert_status 400 "非法通知 ID"
assert_reason INVALID_MESSAGE_ID "非法通知 ID"
http_call GET /v1/messages/01920000-0000-7000-8000-000000000099
assert_status 404 "通知不存在"
assert_reason MESSAGE_NOT_FOUND "通知不存在"
pass "通知列表筛选、分页与详情正常"

# 7. 数据库结构、索引与落库校验
python3 - "$DB_FILE" "$MSG1" "$MSG2" "$MSG3" "$MSG4" "$TARGET1" "$TARGET2" <<'PY' || fail "数据库结构与数据校验失败"
import sqlite3, sys
db, m1, m2, m3, m4, target1, target2 = sys.argv[1:8]
con = sqlite3.connect(db)
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "message_logs" in tables, tables
cols = [c[1] for c in con.execute('pragma table_info("message_logs")')]
for c in ("id", "scene", "target_type", "target_id", "user_id", "phone", "template", "dedupe_key",
          "status", "attempts", "last_error", "scheduled_at", "sent_at", "created_at", "updated_at"):
    assert c in cols, cols
idx = {r[0]: (r[1] or "") for r in con.execute("select name, sql from sqlite_master where type='index'")}
assert "uq_message_logs_dedupe_key" in idx and "UNIQUE" in idx["uq_message_logs_dedupe_key"].upper(), idx.keys()
assert "idx_message_logs_target" in idx and "idx_message_logs_status_scheduled" in idx, idx.keys()
table_sql = con.execute("select sql from sqlite_master where type='table' and name='message_logs'").fetchone()[0]
assert "CHECK" in table_sql.upper(), table_sql

rows = {r[0]: r for r in con.execute("select id, scene, target_type, target_id, user_id, phone, template, dedupe_key, status, attempts, last_error, scheduled_at, sent_at from message_logs")}
assert len(rows) == 4, rows
r1 = rows[m1]
assert r1[1] == "lottery_remind" and r1[2] == "lottery_entry" and r1[3] == target1, r1
assert r1[5] == "13800138000" and r1[6] == "SMS_1" and r1[7] is not None, r1
assert r1[8] == "sent" and r1[9] == 1 and r1[12] is not None and r1[10] is None, r1
r2 = rows[m2]
assert r2[1] == "refund_result" and r2[4] == "01920000-0000-7000-8000-000000000b02", r2
assert r2[8] == "sent" and r2[9] == 1 and r2[12] is not None, r2
r3 = rows[m3]
assert r3[8] == "pending" and r3[9] == 0 and r3[11] is not None and r3[12] is None, r3
r4 = rows[m4]
assert r4[8] == "failed" and r4[9] == 3 and r4[10] is not None and r4[12] is None, r4
assert con.execute("select count(*) from message_logs where dedupe_key is not null").fetchone()[0] == 1
PY
pass "数据库表结构、索引、约束与落库数据校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
