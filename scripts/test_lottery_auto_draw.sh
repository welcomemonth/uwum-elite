#!/usr/bin/env bash
# 抽签截止自动分配（T18）流程测试脚本
# 覆盖：短 tick 调度器扫描到期抽签会话 -> 未抽完条目自动分配槽位（auto_drawn=true）->
#       已手动抽签条目不被覆盖 -> 停用公开链接跳过自动分配 -> 容量不足整笔回滚并告警 ->
#       不发送/入队抽签短信（message_logs 无 lottery_remind/lottery_result、无 sms.mock 日志）->
#       审计与 lottery.auto_drawn / lottery.auto_drawn_short 事件日志校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18118}"
GRPC_PORT="${GRPC_PORT:-19118}"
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
scheduler:
  status_tick_seconds: 1
  task_timeout_seconds: 5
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
    tail -50 "$TMP_DIR/server.log" >&2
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

assert_field() {
  local field="$1" expected="$2" desc="$3"
  local got
  got="$(json_field "$field" || true)"
  if [[ "$got" != "$expected" ]]; then
    fail "${desc}: 字段 ${field} 期望 ${expected}，实际 ${got}"
  fi
}

# 统计会话中已自动分配（autoDrawn=true 且 slotNo>0）的条目数
auto_drawn_count() {
  python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
entries = d.get("entries") or []
print(len([e for e in entries if e.get("autoDrawn") and int(e.get("slotNo") or 0) > 0]))
PY
}

wait_auto_drawn() {
  local sid="$1" expected="$2"
  local i got
  for i in $(seq 1 40); do
    http_call GET "/v1/lottery-sessions/${sid}"
    got="$(auto_drawn_count || echo 0)"
    if [[ "$got" == "$expected" ]]; then
      return 0
    fi
    sleep 0.25
  done
  fail "等待抽签会话 ${sid} 自动分配 ${expected} 条超时（当前 ${got:-0}）"
}

wait_log_event() {
  local pattern="$1"
  local i
  for i in $(seq 1 40); do
    if grep -q "$pattern" "$TMP_DIR/server.log" 2>/dev/null; then
      return 0
    fi
    sleep 0.25
  done
  fail "等待日志事件超时: ${pattern}"
}

# 1. 启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_PAY_MOCK=1 SMS_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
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
pass "服务启动成功（短 tick 调度器配置） (${BASE})"

go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"

# 2. 创建选手
create_player() {
  local name="$1" idcard="$2"
  http_call POST /v1/players "{\"player\":{\"name\":\"${name}\"},\"id_card\":\"${idcard}\"}"
  assert_status 200 "创建选手 ${name}"
  json_field id
}
P1="$(create_player 抽签甲 110101201501018001)"
P2="$(create_player 抽签乙 110101201501018002)"
P3="$(create_player 抽签丙 110101201501018003)"
P4="$(create_player 抽签丁 110101201501018004)"
P5="$(create_player 抽签戊 110101201501018005)"
pass "测试选手准备完成"

# 3. 到期未抽会话：自动分配、auto_drawn=true；配置了短信字段与手机号但不发送/入队短信
http_call POST /v1/lottery-sessions "{\"source\":\"excel\",\"event_name\":\"到期自动分配场\",\"end_at\":\"2020-01-01T00:00:00Z\",\"sms_remind_template\":\"SMS_LOTTERY_REMIND\",\"sms_result_template\":\"SMS_LOTTERY_RESULT\",\"groups\":[{\"genre\":\"classical\",\"age_group\":\"U11\",\"letter\":\"A\",\"size\":2}],\"entries\":[{\"player_id\":\"${P1}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"抽签甲\",\"contact_phone\":\"13800138000\"},{\"player_id\":\"${P2}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"抽签乙\",\"contact_phone\":\"13900139000\"}]}"
assert_status 200 "创建到期自动分配会话"
S1="$(json_field id)"
wait_auto_drawn "$S1" 2
http_call GET "/v1/lottery-sessions/${S1}"
assert_status 200 "查询自动分配后会话"
python3 - "$BODY_FILE" <<'PY' || fail "自动分配结果异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
entries = d.get("entries") or []
assert len(entries) == 2, entries
slots = []
for e in entries:
    assert e.get("autoDrawn") is True, e
    assert e.get("groupLetter") == "A" and int(e.get("slotNo") or 0) > 0, e
    assert e.get("drawnAt"), e
    assert not e.get("drawnByUserId") and not e.get("drawnByIdentityId"), e
    slots.append(int(e["slotNo"]))
assert sorted(slots) == [1, 2], slots
PY
pass "到期未抽会话自动分配槽位（auto_drawn=true）"

# 4. 手动抽签 + 到期自动分配剩余：已手动抽签条目不被覆盖
http_call POST /v1/lottery-sessions "{\"source\":\"excel\",\"event_name\":\"手动与自动混合场\",\"groups\":[{\"genre\":\"classical\",\"age_group\":\"U11\",\"letter\":\"A\",\"size\":2}],\"entries\":[{\"player_id\":\"${P3}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"抽签丙\"},{\"player_id\":\"${P4}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"抽签丁\"}]}"
assert_status 200 "创建混合会话"
S2="$(json_field id)"
ENTRY2="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print((d.get("entries") or [])[0]["id"])
PY
)"
http_call POST "/v1/lottery-sessions/${S2}/entries/${ENTRY2}/draw" '{"group_letter":"A"}'
assert_status 200 "手动抽签一条"
assert_field autoDrawn false "手动抽签标记"
MANUAL_SLOT="$(json_field slotNo)"
[[ "$MANUAL_SLOT" == "1" || "$MANUAL_SLOT" == "2" ]] || fail "手动抽签槽位应为 1 或 2，实际=${MANUAL_SLOT}"
http_call PUT "/v1/lottery-sessions/${S2}/settings" '{"end_at":"2020-01-01T00:00:00Z"}'
assert_status 200 "设置混合会话截止时间"
wait_auto_drawn "$S2" 1
http_call GET "/v1/lottery-sessions/${S2}"
assert_status 200 "查询混合会话"
python3 - "$BODY_FILE" "$MANUAL_SLOT" <<'PY' || fail "手动与自动混合结果异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
manual_slot = int(sys.argv[2])
entries = {e["nameSnapshot"]: e for e in (d.get("entries") or [])}
manual = entries["抽签丙"]
auto = entries["抽签丁"]
assert manual.get("autoDrawn") is False and int(manual.get("slotNo") or 0) == manual_slot, manual
assert auto.get("autoDrawn") is True and int(auto.get("slotNo") or 0) == 3 - manual_slot, auto
PY
pass "手动抽签结果保留、剩余条目自动分配正常"

# 5. 停用公开链接：跳过自动分配
http_call POST /v1/lottery-sessions "{\"source\":\"excel\",\"event_name\":\"停用链接跳过场\",\"groups\":[{\"genre\":\"classical\",\"age_group\":\"U11\",\"letter\":\"A\",\"size\":2}],\"entries\":[{\"player_id\":\"${P5}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"抽签戊\"}]}"
assert_status 200 "创建停用链接场景会话"
S3="$(json_field id)"
LINK3="$(json_field linkId)"
http_call POST "/v1/public-links/${LINK3}/disable" '{}'
assert_status 200 "停用关联公开链接"
http_call PUT "/v1/lottery-sessions/${S3}/settings" '{"end_at":"2020-01-01T00:00:00Z"}'
assert_status 200 "设置停用链接场景截止时间"
sleep 2.2
http_call GET "/v1/lottery-sessions/${S3}"
assert_status 200 "查询停用链接场景会话"
python3 - "$BODY_FILE" <<'PY' || fail "停用链接会话不应自动分配"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
e = (d.get("entries") or [])[0]
assert not e.get("autoDrawn") and int(e.get("slotNo") or 0) == 0 and not e.get("groupLetter"), e
PY
pass "停用公开链接的抽签会话跳过自动分配"

# 6. 容量不足：自动分配整笔回滚并输出告警
http_call POST /v1/lottery-sessions "{\"source\":\"excel\",\"event_name\":\"容量不足告警场\",\"end_at\":\"2020-01-01T00:00:00Z\",\"groups\":[{\"genre\":\"classical\",\"age_group\":\"U11\",\"letter\":\"A\",\"size\":1}],\"entries\":[{\"player_id\":\"${P1}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"抽签甲\"},{\"player_id\":\"${P2}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"抽签乙\"}]}"
assert_status 200 "创建容量不足会话"
S4="$(json_field id)"
wait_log_event "event=lottery.auto_drawn_short"
http_call GET "/v1/lottery-sessions/${S4}"
assert_status 200 "查询容量不足会话"
python3 - "$BODY_FILE" <<'PY' || fail "容量不足应整笔回滚"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
for e in d.get("entries") or []:
    assert not e.get("autoDrawn") and int(e.get("slotNo") or 0) == 0 and not e.get("groupLetter"), e
PY
pass "容量不足自动分配回滚并输出告警"

# 7. 数据库、不发送短信、审计与事件日志校验
python3 - "$DB_FILE" "$S1" "$S2" "$S3" "$S4" "$MANUAL_SLOT" <<'PY' || fail "数据库/短信/审计校验失败"
import json, sqlite3, sys
(db, s1, s2, s3, s4, manual_slot) = sys.argv[1:7]
manual_slot = int(manual_slot)
con = sqlite3.connect(db)
entries = con.execute(
    "select session_id, name_snapshot, group_letter, slot_no, auto_drawn, drawn_at from lottery_entries"
).fetchall()
by_session = {}
for r in entries:
    by_session.setdefault(r[0], []).append(r)
for r in by_session[s1]:
    assert r[2] == "A" and r[3] in (1, 2) and r[4] == 1 and r[5] is not None, r
auto_s2 = [r for r in by_session[s2] if r[4] == 1]
manual_s2 = [r for r in by_session[s2] if r[4] == 0]
assert len(auto_s2) == 1 and auto_s2[0][3] == 3 - manual_slot, auto_s2
assert len(manual_s2) == 1 and manual_s2[0][3] == manual_slot, manual_s2
assert len(by_session[s3]) == 1 and by_session[s3][0][3] is None and by_session[s3][0][4] == 0, by_session[s3]
assert all(r[3] is None and r[4] == 0 for r in by_session[s4]), by_session[s4]

# 按要求抽签暂不发送短信：不产生 lottery_remind / lottery_result 入队记录
sms_rows = con.execute("select count(*) from message_logs where scene in ('lottery_remind','lottery_result')").fetchone()[0]
assert sms_rows == 0, sms_rows
total_msgs = con.execute("select count(*) from message_logs").fetchone()[0]
assert total_msgs == 0, total_msgs

# 审计：自动分配写 admin.lottery.auto_draw（系统动作 admin_id 为空）
logs = con.execute(
    "select admin_id, target_type, target_id, detail from admin_logs where action='admin.lottery.auto_draw' order by rowid"
).fetchall()
assert len(logs) == 2, logs
by_target = {r[2]: r for r in logs}
for sid, want in ((s1, 2), (s2, 1)):
    assert sid in by_target, by_target
    admin_id, target_type, target_id, detail = by_target[sid]
    assert admin_id is None and target_type == "lottery_session", by_target[sid]
    after = json.loads(detail)["after"]
    assert int(after["drawn_count"]) == want and after.get("auto_drawn") is True, after
PY

python3 - "$TMP_DIR/server.log" "$S1" "$S2" "$S3" <<'PY' || fail "事件日志校验失败"
import sys
text = open(sys.argv[1], encoding="utf-8", errors="ignore").read()
lines = text.splitlines()
def event_lines(event):
    return [l for l in lines if f" event={event} " in l]
auto_lines = event_lines("lottery.auto_drawn")
assert any("event_name=到期自动分配场" in l and "drawn=2" in l and "skipped=0" in l for l in auto_lines), auto_lines
assert any("event_name=手动与自动混合场" in l and "drawn=1" in l and "skipped=0" in l for l in auto_lines), auto_lines
assert not any("event_name=停用链接跳过场" in l for l in auto_lines), auto_lines
assert not any("event_name=容量不足告警场" in l for l in auto_lines), auto_lines
short_lines = event_lines("lottery.auto_drawn_short")
assert any("event_name=容量不足告警场" in l and "skipped=2" in l for l in short_lines), short_lines
assert "event=job.failed" not in text, lines[-30:]
assert "msg=sms.mock" not in text, "按要求抽签暂不发送短信，不应出现 sms.mock 日志"
PY
pass "数据库、不发送短信、审计与事件日志校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
