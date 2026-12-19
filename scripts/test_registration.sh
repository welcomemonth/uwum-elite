#!/usr/bin/env bash
# 报名单（registrations）业务流程测试脚本
# 覆盖：创建报名（快照 + 原子占名额）-> 组别/级别唯一冲突 -> 满员 ->
#       确认 -> 取消/退赛释放名额（幂等）-> 取消后重新报名 ->
#       赛事状态限制 -> 列表筛选/详情 -> 鉴权与数据库约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18082}"
GRPC_PORT="${GRPC_PORT:-19082}"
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

# 1. 构建并启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do
  if curl -s -o /dev/null "${BASE}/v1/registrations"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/registrations" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 登录与未登录拦截
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/registrations "" 0
assert_status 401 "未登录访问"
pass "管理员登录与未登录拦截正常"

# 3. 准备基础数据：赛事（已发布报名中）+ 两个组别 + 三名选手
SEASON_ID="01920000-0000-7000-8000-00000000aabb"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 报名测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":2}'
assert_status 200 "创建组别 classical"
GROUP_CLASSICAL="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"folk","quota":3}'
assert_status 200 "创建组别 folk"
GROUP_FOLK="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"
assert_field status registering "发布后状态"

http_call POST /v1/players '{"player":{"name":"选手甲"},"id_card":"110101201501011234"}'
assert_status 200 "创建选手甲"
PLAYER_A="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"选手乙"},"id_card":"110101201501011235"}'
assert_status 200 "创建选手乙"
PLAYER_B="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"选手丙"},"id_card":"110101201501011236"}'
assert_status 200 "创建选手丙"
PLAYER_C="$(json_field id)"
pass "测试基础数据准备完成"

group_taken() {
  http_call GET "/v1/events/${EVENT_ID}/groups/$1"
  json_field taken
}

# 4. 创建报名：快照、默认来源 manual、占名额
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_CLASSICAL}\",\"player_id\":\"${PLAYER_A}\",\"contact_phone\":\" 13800138000 \"}"
assert_status 200 "创建报名甲"
REG_A="$(json_field id)"
assert_field status pending_payment "新建报名状态"
assert_field level U11 "组别快照"
assert_field danceType classical "舞种快照"
assert_field source manual "后台创建默认来源"
assert_field contactPhone 13800138000 "联系电话去空白"
[[ "$(json_field createdByAdminId)" != "" ]] || fail "应记录 created_by_admin_id"
[[ "$(json_field submittedAt)" != "" ]] || fail "应记录 submitted_at"
[[ "$(group_taken "$GROUP_CLASSICAL")" == "1" ]] || fail "创建后 classical 组名额应为 taken=1"
pass "创建报名单 ${REG_A}（快照、来源、占名额正常）"

# 5. 唯一冲突
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_CLASSICAL}\",\"player_id\":\"${PLAYER_A}\"}"
assert_status 409 "同报名单元重复"
assert_reason REGISTRATION_GROUP_CONFLICT "同报名单元重复"
[[ "$(group_taken "$GROUP_CLASSICAL")" == "1" ]] || fail "冲突不应占用名额"

http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FOLK}\",\"player_id\":\"${PLAYER_A}\"}"
assert_status 409 "同赛事同选手同级别冲突"
assert_reason REGISTRATION_LEVEL_CONFLICT "同赛事同选手同级别冲突"
[[ "$(group_taken "$GROUP_FOLK")" == "0" ]] || fail "级别冲突不应占用名额"
pass "组别/级别唯一冲突与名额回滚正常"

# 6. 满员校验
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_CLASSICAL}\",\"player_id\":\"${PLAYER_B}\"}"
assert_status 200 "创建报名乙"
REG_B="$(json_field id)"
[[ "$(group_taken "$GROUP_CLASSICAL")" == "2" ]] || fail "名额应占满 taken=2"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_CLASSICAL}\",\"player_id\":\"${PLAYER_C}\"}"
assert_status 409 "名额已满"
assert_reason EVENT_GROUP_FULL "名额已满"
[[ "$(group_taken "$GROUP_CLASSICAL")" == "2" ]] || fail "满员失败后名额应保持 2"
pass "名额占满与满员拦截正常"

# 7. 确认报名
http_call POST "/v1/registrations/${REG_A}/confirm" '{}'
assert_status 200 "确认报名甲"
assert_field status active "确认后状态"
[[ "$(json_field confirmedAt)" != "" ]] || fail "确认后应有 confirmed_at"
http_call POST "/v1/registrations/${REG_A}/confirm" '{}'
assert_status 400 "重复确认"
assert_reason INVALID_REGISTRATION_STATUS "重复确认"
pass "报名确认与状态校验正常"

# 8. 取消报名释放名额（幂等）
http_call POST "/v1/registrations/${REG_A}/cancel" '{}'
assert_status 200 "取消报名甲"
assert_field status canceled "取消后状态"
assert_field released true "取消释放名额"
http_call GET "/v1/registrations/${REG_A}"
[[ "$(json_field canceledAt)" != "" ]] || fail "取消后应有 canceled_at"
http_call GET "/v1/events/${EVENT_ID}/groups/${GROUP_CLASSICAL}"
[[ "$(json_field taken)" == "1" ]] || fail "取消后名额应释放为 taken=1"
http_call POST "/v1/registrations/${REG_A}/cancel" '{}'
assert_status 200 "重复取消"
assert_field status canceled "重复取消状态"
assert_field released false "重复取消不重复释放"
[[ "$(group_taken "$GROUP_CLASSICAL")" == "1" ]] || fail "重复取消不应继续减少名额"
pass "取消报名与幂等释放名额正常"

# 9. 退赛流程（仅 active 可退赛 + 幂等）
http_call POST "/v1/registrations/${REG_B}/withdraw" '{}'
assert_status 400 "待支付报名退赛"
assert_reason INVALID_REGISTRATION_STATUS "待支付报名退赛"
http_call POST "/v1/registrations/${REG_B}/confirm" '{}'
assert_status 200 "确认报名乙"
http_call POST "/v1/registrations/${REG_B}/withdraw" '{}'
assert_status 200 "退赛报名乙"
assert_field status withdrawn "退赛后状态"
assert_field released true "退赛释放名额"
http_call GET "/v1/registrations/${REG_B}"
assert_field status withdrawn "退赛后详情状态"
[[ "$(json_field withdrawnAt)" != "" ]] || fail "退赛后应有 withdrawn_at"
http_call GET "/v1/events/${EVENT_ID}/groups/${GROUP_CLASSICAL}"
[[ "$(json_field taken)" == "0" ]] || fail "退赛后名额应释放为 0"
http_call POST "/v1/registrations/${REG_B}/withdraw" '{}'
assert_status 200 "重复退赛"
assert_field released false "重复退赛不重复释放"
http_call POST "/v1/registrations/${REG_B}/cancel" '{}'
assert_status 400 "已退赛取消"
assert_reason INVALID_REGISTRATION_STATUS "已退赛取消"
pass "退赛流程与状态限制正常"

# 10. 取消后可重新报名（部分唯一索引只约束进行中）；取消待支付报名
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_CLASSICAL}\",\"player_id\":\"${PLAYER_A}\"}"
assert_status 200 "取消后重新报名"
REG_A2="$(json_field id)"
assert_field status pending_payment "重新报名状态"
http_call POST "/v1/registrations/${REG_A2}/cancel" '{}'
assert_status 200 "取消待支付报名"
assert_field released true "取消待支付释放名额"
http_call POST "/v1/registrations/${REG_A2}/confirm" '{}'
assert_status 400 "已取消不可确认"
assert_reason INVALID_REGISTRATION_STATUS "已取消不可确认"
[[ "$(group_taken "$GROUP_CLASSICAL")" == "0" ]] || fail "最终名额应释放为 0"
pass "取消后重新报名与待支付取消正常"

# 11. 赛事状态限制（草稿赛事不可报名）
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"草稿赛事\",\"level\":\"super\",\"venue\":\"二号馆\"}}"
assert_status 200 "创建草稿赛事"
DRAFT_EVENT="$(json_field id)"
http_call POST "/v1/events/${DRAFT_EVENT}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "草稿赛事建组别"
DRAFT_GROUP="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${DRAFT_EVENT}\",\"group_id\":\"${DRAFT_GROUP}\",\"player_id\":\"${PLAYER_A}\"}"
assert_status 400 "草稿赛事报名"
assert_reason INVALID_EVENT_STATUS "草稿赛事报名"
pass "赛事状态限制正常"

# 12. 详情、列表、筛选与错误码
http_call GET "/v1/registrations/${REG_A}"
assert_status 200 "报名详情"
assert_field id "$REG_A" "详情 ID"
assert_field status canceled "详情状态"
http_call GET "/v1/registrations/not-a-uuid"
assert_status 400 "非法报名 ID"
assert_reason INVALID_REGISTRATION_ID "非法报名 ID"
http_call GET "/v1/registrations/01920000-0000-7000-8000-000000000099"
assert_status 404 "报名不存在"
assert_reason REGISTRATION_NOT_FOUND "报名不存在"
http_call GET "/v1/registrations?page_size=10"
assert_status 200 "报名列表"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("registrations", [])))
PY
)"
[[ "$COUNT" == "3" ]] || fail "报名列表应返回 3 条，实际 ${COUNT}"
http_call GET '/v1/registrations?page_size=10&filter=status%3D%22withdrawn%22'
assert_status 200 "按状态筛选"
WCOUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("registrations", [])))
PY
)"
[[ "$WCOUNT" == "1" ]] || fail "status=withdrawn 应返回 1 条，实际 ${WCOUNT}"
pass "报名详情/列表/状态筛选/错误码正常"

# 13. 数据库结构、部分唯一索引与状态落库校验
python3 - "$DB_FILE" <<'PY' || fail "数据库结构与数据校验失败"
import json, sqlite3, sys
con = sqlite3.connect(sys.argv[1])
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "registrations" in tables, "registrations 表不存在"
index_sql = {r[0]: r[1] for r in con.execute("select name, sql from sqlite_master where type='index'")}
for name in ("uq_registrations_level_in_flight", "uq_registrations_group_in_flight"):
    sql = index_sql.get(name, "")
    assert sql and "UNIQUE" in sql.upper() and "WHERE" in sql.upper(), f"部分唯一索引异常: {name}: {sql}"
for name in ("idx_registrations_event_status", "idx_registrations_group_status", "idx_registrations_user", "idx_registrations_player"):
    assert name in index_sql, f"缺少索引 {name}"

rows = con.execute("select id, event_id, group_id, player_id, user_id, level, dance_type, contact_phone, status, source, created_by_admin_id, submitted_at, confirmed_at, canceled_at, withdrawn_at from registrations").fetchall()
assert len(rows) == 3, len(rows)
by_status = {}
for r in rows:
    by_status.setdefault(r[8], []).append(r)
assert len(by_status.get("canceled", [])) == 2
assert len(by_status.get("withdrawn", [])) == 1
for r in rows:
    assert r[5] == "U11" and r[6] == "classical"
    assert r[9] == "manual" and r[10]
    assert r[11] is not None
    assert r[4] is None
for r in by_status["canceled"]:
    assert r[13] is not None, "取消报名应有 canceled_at"
withdrawn = by_status["withdrawn"][0]
assert withdrawn[14] is not None and withdrawn[12] is not None, "退赛应有 confirmed_at 与 withdrawn_at"
taken = con.execute("select taken from event_groups where id = ?", (rows[0][2],)).fetchone()[0]
assert taken == 0, f"最终名额应释放为 0，实际 {taken}"
PY
pass "数据库表结构、部分唯一索引与状态落库校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
