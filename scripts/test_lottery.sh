#!/usr/bin/env bash
# 赛事抽签（lottery_sessions / lottery_groups / lottery_entries）业务流程测试脚本
# 覆盖：赛事来源生成抽签（关联 public_links）->
#       excel 来源生成抽签 -> 修改设置 -> 手动抽签（槽位分配/满组/重复）->
#       自动分配（成功 + 容量不足整笔回滚）-> 删除抽签级联清理 ->
#       列表/详情/鉴权/数据库约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18089}"
GRPC_PORT="${GRPC_PORT:-19089}"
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
  if curl -s -o /dev/null "${BASE}/v1/lottery-sessions"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/lottery-sessions" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 登录与鉴权
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/lottery-sessions "" 0
assert_status 401 "未登录访问"
pass "管理员登录与未登录拦截正常"

# 3. 基础数据：赛事 + 组别 + 报名中的选手
SEASON_ID="01920000-0000-7000-8000-000000002200"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 抽签测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"

http_call POST /v1/players '{"player":{"name":"玩家甲"},"id_card":"110101201501015001"}'
assert_status 200 "创建玩家甲"
PLAYER_A="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"玩家乙"},"id_card":"110101201501015002"}'
assert_status 200 "创建玩家乙"
PLAYER_B="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_A}\",\"contact_phone\":\"13800000001\"}"
assert_status 200 "创建报名甲"
REG_A="$(json_field id)"
http_call POST "/v1/registrations/${REG_A}/confirm" '{}'
assert_status 200 "确认报名甲"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_B}\",\"contact_phone\":\"13800000002\"}"
assert_status 200 "创建报名乙"
REG_B="$(json_field id)"
http_call POST "/v1/registrations/${REG_B}/confirm" '{}'
assert_status 200 "确认报名乙"

http_call POST /v1/players '{"player":{"name":"玩家丙"},"id_card":"110101201501015003"}'
assert_status 200 "创建玩家丙"
PLAYER_C="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"玩家丁"},"id_card":"110101201501015004"}'
assert_status 200 "创建玩家丁"
PLAYER_D="$(json_field id)"
pass "测试基础数据准备完成"

# 4. 赛事来源生成抽签
http_call POST /v1/lottery-sessions "{\"source\":\"event\",\"event_id\":\"${EVENT_ID}\",\"groups\":[{\"genre\":\"classical\",\"age_group\":\"U11\",\"letter\":\"A\",\"size\":2}]}"
assert_status 200 "赛事来源生成抽签"
S1="$(json_field id)"
TOKEN1="$(json_field linkToken)"
assert_field eventName "2027 抽签测试赛" "赛事名快照"
assert_field source event "抽签来源"
assert_field remindBeforeMinutes 120 "默认提醒分钟数"
[[ "$(json_field linkId)" != "" ]] || fail "应创建关联 public_link"
[[ "$TOKEN1" =~ ^[A-Za-z0-9]{16,}$ ]] || fail "linkToken 格式非法: ${TOKEN1}"
python3 - "$BODY_FILE" <<'PY' || fail "赛事来源条目不合预期"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d["groups"]) == 1 and d["groups"][0]["letter"] == "A"
es = d["entries"]
assert len(es) == 2, es
names = sorted(e["nameSnapshot"] for e in es)
assert names == ["玩家乙", "玩家甲"], names
for e in es:
    assert e["genre"] == "classical" and e["ageGroup"] == "U11"
    assert e["registrationId"], e
PY
pass "赛事来源抽签生成正常（${S1}）"

# 5. 列表、筛选与详情
http_call GET '/v1/lottery-sessions?page_size=10'
assert_status 200 "抽签列表"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("lotterySessions", [])))
PY
)"
[[ "$COUNT" == "1" ]] || fail "列表应返回 1 条，实际 ${COUNT}"
http_call GET '/v1/lottery-sessions?filter=source%3D%22event%22'
assert_status 200 "按来源筛选"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("lotterySessions", [])))
PY
)"
[[ "$COUNT" == "1" ]] || fail "source=event 应返回 1 条，实际 ${COUNT}"
http_call GET "/v1/lottery-sessions/${S1}"
assert_status 200 "抽签详情"
assert_field id "$S1" "详情 ID"
http_call GET "/v1/lottery-sessions/not-a-uuid"
assert_status 400 "非法抽签 ID"
assert_reason INVALID_LOTTERY_SESSION_ID "非法抽签 ID"
http_call GET "/v1/lottery-sessions/01920000-0000-7000-8000-000000000099"
assert_status 404 "抽签不存在"
assert_reason LOTTERY_SESSION_NOT_FOUND "抽签不存在"
pass "抽签列表/筛选/详情/错误码正常"

# 6. 修改抽签设置
http_call PUT "/v1/lottery-sessions/${S1}/settings" '{"remind_before_minutes":60,"start_at":"2027-01-01T00:00:00Z","end_at":"2027-01-02T00:00:00Z","competition_time":"2027-03-15 09:00","competition_venue":"上海国际舞蹈中心"}'
assert_status 200 "修改抽签设置"
assert_field remindBeforeMinutes 60 "更新后提醒分钟数"
assert_field competitionVenue 上海国际舞蹈中心 "更新后场馆"
assert_field eventName "2027 抽签测试赛" "更新不改赛事名快照"
http_call PUT "/v1/lottery-sessions/${S1}/settings" '{"remind_before_minutes":-1}'
assert_status 400 "负提醒分钟数"
assert_reason INVALID_LOTTERY_SESSION_PARAMETER "负提醒分钟数"
http_call PUT "/v1/lottery-sessions/${S1}/settings" '{"start_at":"2027-01-02T00:00:00Z","end_at":"2027-01-01T00:00:00Z"}'
assert_status 400 "结束早于开始"
assert_reason INVALID_LOTTERY_SESSION_PARAMETER "结束早于开始"
pass "抽签设置修改与校验正常"

# 7. 手动抽签：槽位分配、满组、重复抽签
http_call GET "/v1/lottery-sessions/${S1}"
read -r ENTRY_A ENTRY_B <<< "$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
by_name = {e["nameSnapshot"]: e["id"] for e in d["entries"]}
print(by_name["玩家甲"], by_name["玩家乙"])
PY
)"
DRAW_USER="01920000-0000-7000-8000-000000000501"
http_call POST "/v1/lottery-sessions/${S1}/entries/${ENTRY_A}/draw" "{\"group_letter\":\"A\",\"drawn_by_user_id\":\"${DRAW_USER}\"}"
assert_status 200 "手动抽签玩家甲"
assert_field groupLetter A "玩家甲分组"
assert_field drawnByUserId "$DRAW_USER" "手动抽签用户"
assert_field autoDrawn false "手动抽签非自动"
SLOT_A="$(json_field slotNo)"
[[ "$SLOT_A" == "1" || "$SLOT_A" == "2" ]] || fail "槽位应为 1 或 2，实际=${SLOT_A}"
[[ "$(json_field drawnAt)" != "" ]] || fail "应记录 drawn_at"

http_call POST "/v1/lottery-sessions/${S1}/entries/${ENTRY_B}/draw" '{"group_letter":"A"}'
assert_status 200 "手动抽签玩家乙"
SLOT_B="$(json_field slotNo)"
[[ "$SLOT_B" == "1" || "$SLOT_B" == "2" ]] || fail "槽位应为 1 或 2，实际=${SLOT_B}"
[[ "$SLOT_A" != "$SLOT_B" ]] || fail "两条条目槽位不应重复: ${SLOT_A}"
http_call POST "/v1/lottery-sessions/${S1}/entries/${ENTRY_A}/draw" '{"group_letter":"A"}'
assert_status 400 "重复抽签"
assert_reason LOTTERY_ENTRY_ALREADY_DRAWN "重复抽签"
pass "手动抽签与槽位分配正常"

# 8. excel 来源创建 + 自动分配
http_call POST /v1/lottery-sessions "{\"source\":\"excel\",\"event_name\":\"独立抽签\",\"groups\":[{\"genre\":\"classical\",\"age_group\":\"U11\",\"letter\":\"A\",\"size\":2}],\"entries\":[{\"player_id\":\"${PLAYER_C}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"玩家丙\"},{\"player_id\":\"${PLAYER_D}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"玩家丁\"}]}"
assert_status 200 "excel 来源生成抽签"
S2="$(json_field id)"
TOKEN2="$(json_field linkToken)"
assert_field eventName "独立抽签" "excel 抽签名称"
assert_field eventId "" "excel 抽签无赛事"
[[ "$TOKEN2" != "$TOKEN1" ]] || fail "不同抽签 token 应不同"
http_call POST "/v1/lottery-sessions/${S2}/auto-draw" '{}'
assert_status 200 "自动分配槽位"
python3 - "$BODY_FILE" <<'PY' || fail "自动分配结果不合预期"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
es = d["entries"]
assert len(es) == 2, es
slots = sorted(int(e["slotNo"]) for e in es)
assert slots == [1, 2], slots
for e in es:
    assert e["autoDrawn"] is True
    assert e["groupLetter"] == "A"
    assert e["drawnAt"], e
PY
pass "excel 来源抽签与自动分配正常（${S2}）"

# 9. 容量不足自动分配整笔回滚 + 错误校验
http_call POST /v1/lottery-sessions "{\"source\":\"excel\",\"event_name\":\"容量不足\",\"groups\":[{\"genre\":\"classical\",\"age_group\":\"U11\",\"letter\":\"A\",\"size\":1}],\"entries\":[{\"player_id\":\"${PLAYER_C}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"玩家丙\"},{\"player_id\":\"${PLAYER_D}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"玩家丁\"}]}"
assert_status 200 "创建容量不足抽签"
S3="$(json_field id)"
http_call POST "/v1/lottery-sessions/${S3}/auto-draw" '{}'
assert_status 409 "容量不足自动分配"
assert_reason LOTTERY_NO_SLOT "容量不足自动分配"
http_call GET "/v1/lottery-sessions/${S3}"
python3 - "$BODY_FILE" <<'PY' || fail "容量不足回滚后条目不应分配槽位"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
for e in d["entries"]:
    assert int(e.get("slotNo", 0)) == 0 and e.get("groupLetter", "") == "", e
PY
http_call GET "/v1/lottery-sessions/${S3}"
ENTRY_C="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(d["entries"][0]["id"])
PY
)"
http_call POST "/v1/lottery-sessions/${S3}/entries/${ENTRY_C}/draw" '{"group_letter":"Z"}'
assert_status 404 "指定不存在的字母组"
assert_reason LOTTERY_GROUP_NOT_FOUND "指定不存在的字母组"
pass "容量不足回滚与抽签错误码正常"

# 10. 参数校验
http_call POST /v1/lottery-sessions '{"source":"other","event_name":"x"}'
assert_status 400 "非法来源"
assert_reason INVALID_LOTTERY_SESSION_PARAMETER "非法来源"
http_call POST /v1/lottery-sessions '{"source":"excel","event_name":"x","groups":[{"genre":"classical","age_group":"U11","letter":"A","size":0}],"entries":[{"player_id":"'"${PLAYER_C}"'","genre":"classical","age_group":"U11","name_snapshot":"x"}]}'
assert_status 400 "分组容量非正"
assert_reason INVALID_LOTTERY_SESSION_PARAMETER "分组容量非正"
pass "抽签参数校验正常"

# 11. 删除抽签：级联删除分组/条目与关联 public_link
http_call DELETE "/v1/lottery-sessions/${S2}"
assert_status 200 "删除抽签"
http_call GET "/v1/lottery-sessions/${S2}"
assert_status 404 "删除后查询"
assert_reason LOTTERY_SESSION_NOT_FOUND "删除后查询"
http_call DELETE "/v1/lottery-sessions/${S2}"
assert_status 404 "重复删除"
assert_reason LOTTERY_SESSION_NOT_FOUND "重复删除"
pass "删除抽签与级联清理正常"

# 12. 数据库结构、索引、唯一约束与落库校验
python3 - "$DB_FILE" "$S1" "$S3" <<'PY' || fail "数据库结构与数据校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
s1, s3 = sys.argv[2], sys.argv[3]
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
for t in ("lottery_sessions", "lottery_groups", "lottery_entries", "public_links"):
    assert t in tables, t
index_sql = {r[0]: r[1] for r in con.execute("select name, sql from sqlite_master where type='index'")}
for name in ("uq_lottery_sessions_link_id", "idx_lottery_sessions_event", "idx_lottery_sessions_end",
             "uq_lottery_groups_session_genre_age_letter", "idx_lottery_groups_session",
             "uq_lottery_entries_session_player_genre", "uq_lottery_entries_slot",
             "uq_lottery_entries_registration", "idx_lottery_entries_session",
             "idx_lottery_entries_player", "idx_lottery_entries_drawn_by"):
    assert name in index_sql, f"缺少索引 {name}"
for name in ("uq_lottery_entries_slot", "uq_lottery_entries_registration"):
    sql = index_sql[name]
    assert "UNIQUE" in sql.upper() and "WHERE" in sql.upper(), sql
assert "slot_no IS NOT NULL" in index_sql["uq_lottery_entries_slot"]
assert "registration_id IS NOT NULL" in index_sql["uq_lottery_entries_registration"]

sessions = con.execute("select id, link_id, event_id, event_name, source, remind_before_minutes, start_at, end_at, competition_venue from lottery_sessions order by event_name").fetchall()
assert len(sessions) == 2, len(sessions)
event_sess = next(r for r in sessions if r[3] == "2027 抽签测试赛")
assert event_sess[0] == s1 and event_sess[1] and event_sess[2] and event_sess[4] == "event"
assert event_sess[5] == 60 and event_sess[6] is not None and event_sess[7] is not None
assert event_sess[8] == "上海国际舞蹈中心"
excel_sess = next(r for r in sessions if r[0] == s3)
assert excel_sess[3] == "容量不足" and excel_sess[2] is None and excel_sess[4] == "excel"

links = con.execute("select id, token, kind, auth_policy, status from public_links").fetchall()
assert len(links) == 2, links
assert all(r[2] == "lottery" and r[3] == "wechat_oauth" and r[4] == "active" for r in links)
link_ids = {r[0] for r in links}
assert event_sess[1] in link_ids and excel_sess[1] in link_ids

groups = con.execute("select session_id, genre, age_group, letter, size from lottery_groups").fetchall()
assert len(groups) == 2, groups
assert all(r[1] == "classical" and r[2] == "U11" and r[3] == "A" for r in groups)

entries = con.execute("select session_id, player_id, registration_id, genre, age_group, name_snapshot, institution_snapshot, program_snapshot, contact_phone, group_letter, slot_no, drawn_at, auto_drawn, drawn_by_user_id from lottery_entries").fetchall()
assert len(entries) == 4, len(entries)
s1_entries = [r for r in entries if r[0] == s1]
assert len(s1_entries) == 2
assert sorted(int(r[10]) for r in s1_entries) == [1, 2]
for r in s1_entries:
    assert r[2] is not None and r[9] == "A" and r[11] is not None and r[12] == 0 and r[8] is not None
assert sum(1 for r in s1_entries if r[13] is not None) == 1
s3_entries = [r for r in entries if r[0] == s3]
assert len(s3_entries) == 2
for r in s3_entries:
    assert r[9] is None and r[10] is None and r[11] is None
# 已删除会话 S2 的条目/分组不存在（S2 不在 sessions 中）
assert all(r[0] in (s1, s3) for r in entries)
assert all(r[0] in (s1, s3) for r in groups)
PY
pass "数据库表结构、索引、部分唯一约束与落库数据校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
