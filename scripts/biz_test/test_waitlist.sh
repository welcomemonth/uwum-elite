#!/usr/bin/env bash
# 候补队列（waitlists）业务流程测试脚本
# 覆盖：登记候补（队列序号分配）-> 重复等待校验 -> 参数/赛事状态校验 ->
#       列表排序与筛选 -> 通知 -> 移出/放弃 -> 候补关联正式报名 ->
#       鉴权与数据库部分唯一索引校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18083}"
GRPC_PORT="${GRPC_PORT:-19083}"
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
  if curl -s -o /dev/null "${BASE}/v1/waitlists"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/waitlists" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 登录与鉴权
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/waitlists "" 0
assert_status 401 "未登录访问"
pass "管理员登录与未登录拦截正常"

# 3. 基础数据：赛事、组别、选手
SEASON_ID="01920000-0000-7000-8000-00000000ccdd"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 候补测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":2}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"

http_call POST /v1/players '{"player":{"name":"选手甲"},"id_card":"110101201501012001"}'
assert_status 200 "创建选手甲"
PLAYER_A="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"选手乙"},"id_card":"110101201501012002"}'
assert_status 200 "创建选手乙"
PLAYER_B="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"选手丙"},"id_card":"110101201501012003"}'
assert_status 200 "创建选手丙"
PLAYER_C="$(json_field id)"
pass "测试基础数据准备完成"

# 4. 登记候补：队列序号递增、快照舞种、支持无选手登记
http_call POST /v1/waitlists "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_A}\",\"name\":\"张三\",\"institution\":\"小天鹅\",\"phone\":\"13800000001\"}"
assert_status 200 "登记候补甲"
W_A="$(json_field id)"
assert_field status waiting "候补初始状态"
assert_field positionNo 1 "候补甲序号"
assert_field danceType classical "舞种快照"
assert_field name 张三 "姓名"
assert_field institution 小天鹅 "机构"

http_call POST /v1/waitlists "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_B}\",\"name\":\"李四\",\"phone\":\"13800000002\"}"
assert_status 200 "登记候补乙"
W_B="$(json_field id)"
assert_field positionNo 2 "候补乙序号"

http_call POST /v1/waitlists "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"name\":\"无证件\",\"phone\":\"13800000003\"}"
assert_status 200 "登记无选手候补"
W_C="$(json_field id)"
assert_field positionNo 3 "候补丙序号"

http_call POST /v1/waitlists "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_C}\",\"name\":\"王五\",\"phone\":\"13800000004\"}"
assert_status 200 "登记候补丁"
W_D="$(json_field id)"
assert_field positionNo 4 "候补丁序号"
pass "候补登记与队列序号分配正常"

# 5. 重复等待与参数校验
http_call POST /v1/waitlists "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_A}\",\"name\":\"张三\",\"phone\":\"13800000001\"}"
assert_status 409 "同一选手重复等待"
assert_reason WAITLIST_ALREADY_EXISTS "同一选手重复等待"

http_call POST /v1/waitlists "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"name\":\"\",\"phone\":\"13800000001\"}"
assert_status 400 "空姓名"
assert_reason INVALID_WAITLIST_PARAMETER "空姓名"
http_call POST /v1/waitlists "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"name\":\"无电话\",\"phone\":\"\"}"
assert_status 400 "空手机号"
assert_reason INVALID_WAITLIST_PARAMETER "空手机号"

# 草稿赛事不可登记候补
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"草稿赛事\",\"level\":\"super\",\"venue\":\"二号馆\"}}"
DRAFT_EVENT="$(json_field id)"
http_call POST "/v1/events/${DRAFT_EVENT}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
DRAFT_GROUP="$(json_field id)"
http_call POST /v1/waitlists "{\"event_id\":\"${DRAFT_EVENT}\",\"group_id\":\"${DRAFT_GROUP}\",\"name\":\"草稿候补\",\"phone\":\"13800000009\"}"
assert_status 400 "草稿赛事登记候补"
assert_reason INVALID_EVENT_STATUS "草稿赛事登记候补"
pass "候补唯一约束与参数/状态校验正常"

# 6. 列表、排序与筛选
http_call GET '/v1/waitlists?page_size=10&order_by=position_no'
assert_status 200 "候补列表排序"
python3 - "$BODY_FILE" <<'PY' || fail "候补列表顺序异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
ws = d.get("waitlists", [])
assert len(ws) == 4, len(ws)
assert [w["positionNo"] for w in ws] == [1, 2, 3, 4], [w["positionNo"] for w in ws]
PY
http_call GET '/v1/waitlists?page_size=10&filter=status%3D%22waiting%22'
assert_status 200 "按状态筛选"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("waitlists", [])))
PY
)"
[[ "$COUNT" == "4" ]] || fail "status=waiting 应返回 4 条，实际 ${COUNT}"
pass "候补列表排序与筛选正常"

# 7. 标记已通知
http_call POST "/v1/waitlists/${W_A}/notify" '{}'
assert_status 200 "标记候补甲已通知"
assert_field status notified "通知后状态"
[[ "$(json_field notifiedAt)" != "" ]] || fail "通知后应有 notified_at"
http_call POST "/v1/waitlists/${W_A}/notify" '{}'
assert_status 400 "重复通知"
assert_reason INVALID_WAITLIST_STATUS "重复通知"
pass "候补通知与状态校验正常"

# 8. 移出队列 / 放弃候补
http_call POST "/v1/waitlists/${W_B}/remove" '{}'
assert_status 200 "移出候补乙"
assert_field status removed "移出后状态"
[[ "$(json_field handledAt)" != "" ]] || fail "移出后应有 handled_at"
http_call POST "/v1/waitlists/${W_B}/remove" '{}'
assert_status 400 "重复移出"
assert_reason INVALID_WAITLIST_STATUS "重复移出"

http_call POST "/v1/waitlists/${W_C}/give-up" '{}'
assert_status 200 "放弃候补丙"
assert_field status given_up "放弃后状态"
[[ "$(json_field handledAt)" != "" ]] || fail "放弃后应有 handled_at"
pass "候补移出与放弃正常"

# 9. 队列序号在 waiting/notified 范围内继续递增（甲 notified=1，丁 waiting=4 -> 新候补=5）
http_call POST /v1/waitlists "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"name\":\"戊\",\"phone\":\"13800000005\"}"
assert_status 200 "登记候补戊"
W_E="$(json_field id)"
assert_field positionNo 5 "候补戊序号"
pass "队列序号计算正常"

# 10. 候补关联正式报名
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_A}\",\"contact_phone\":\"13800000001\"}"
assert_status 200 "为候补甲创建报名单"
REG_A="$(json_field id)"
http_call POST "/v1/waitlists/${W_A}/convert" "{\"registration_id\":\"${REG_A}\"}"
assert_status 200 "候补甲关联报名"
assert_field status converted "关联后状态"
assert_field convertedRegistrationId "$REG_A" "回填报名单 ID"
[[ "$(json_field handledAt)" != "" ]] || fail "关联后应有 handled_at"
http_call POST "/v1/waitlists/${W_A}/convert" "{\"registration_id\":\"${REG_A}\"}"
assert_status 400 "重复关联"
assert_reason INVALID_WAITLIST_STATUS "重复关联"

# 报名单不匹配 / 状态不允许
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_C}\"}"
assert_status 200 "为选手丙创建报名单"
REG_C="$(json_field id)"
http_call POST "/v1/waitlists/${W_D}/convert" "{\"registration_id\":\"${REG_A}\"}"
assert_status 400 "候补与报名选手不一致"
assert_reason INVALID_WAITLIST_PARAMETER "候补与报名选手不一致"
http_call POST "/v1/registrations/${REG_C}/cancel" '{}'
assert_status 200 "取消选手丙报名单"
http_call POST "/v1/waitlists/${W_D}/convert" "{\"registration_id\":\"${REG_C}\"}"
assert_status 400 "关联已取消报名单"
assert_reason INVALID_WAITLIST_PARAMETER "关联已取消报名单"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_C}\"}"
assert_status 200 "重新为选手丙创建报名单"
REG_C2="$(json_field id)"
http_call POST "/v1/waitlists/${W_D}/convert" "{\"registration_id\":\"${REG_C2}\"}"
assert_status 200 "候补丁关联报名"
assert_field status converted "候补丁状态"
assert_field convertedRegistrationId "$REG_C2" "候补丁报名单"
pass "候补转正式报名及校验正常"

# 11. 详情与错误码
http_call GET "/v1/waitlists/${W_D}"
assert_status 200 "候补详情"
assert_field id "$W_D" "详情 ID"
http_call GET "/v1/waitlists/not-a-uuid"
assert_status 400 "非法候补 ID"
assert_reason INVALID_WAITLIST_ID "非法候补 ID"
http_call GET "/v1/waitlists/01920000-0000-7000-8000-000000000099"
assert_status 404 "候补不存在"
assert_reason WAITLIST_NOT_FOUND "候补不存在"
http_call GET '/v1/waitlists?page_size=10&filter=status%3D%22converted%22'
assert_status 200 "筛选已转报名"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("waitlists", [])))
PY
)"
[[ "$COUNT" == "2" ]] || fail "status=converted 应返回 2 条，实际 ${COUNT}"
pass "候补详情/筛选/错误码正常"

# 12. 数据库结构、部分唯一索引与落库校验
python3 - "$DB_FILE" <<'PY' || fail "数据库结构与数据校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "waitlists" in tables, "waitlists 表不存在"
index_sql = {r[0]: r[1] for r in con.execute("select name, sql from sqlite_master where type='index'")}
uq = index_sql.get("uq_waitlists_waiting", "")
assert uq and "UNIQUE" in uq.upper() and "WHERE" in uq.upper()
assert "status = 'waiting'" in uq and "player_id IS NOT NULL" in uq, uq
assert "idx_waitlists_queue" in index_sql
assert "idx_waitlists_user" in index_sql

rows = con.execute("select id, event_id, group_id, user_id, player_id, dance_type, name, institution, phone, status, position_no, converted_registration_id, notified_at, handled_at from waitlists order by position_no").fetchall()
assert len(rows) == 5, len(rows)
assert [r[10] for r in rows] == [1, 2, 3, 4, 5], [r[10] for r in rows]
assert [r[9] for r in rows] == ["converted", "removed", "given_up", "converted", "waiting"]
for r in rows:
    assert r[5] == "classical" and r[1] and r[2] and r[8]
# 无证件候补 player_id 为空；甲通知与转报名时间/报名单回填
assert rows[2][4] is None
assert rows[0][12] is not None and rows[0][13] is not None and rows[0][11] is not None
assert rows[1][13] is not None
assert rows[2][13] is not None
assert rows[3][11] is not None and rows[3][13] is not None
# 结论：甲+丙的报名单占满 quota=2
taken = con.execute("select taken from event_groups where id = ?", (rows[0][2],)).fetchone()[0]
assert taken == 2, taken
PY
pass "数据库表结构、部分唯一索引与状态落库校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
