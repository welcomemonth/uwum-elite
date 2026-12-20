#!/usr/bin/env bash
# 退款看门狗与对账任务（T19）流程测试脚本
# 覆盖：短 tick 调度器扫描超时未回调退款单 -> 查询成功后补结账（幂等）->
#       查询 CLOSED 失败回退可重试 -> 查询失败仅告警不阻断其他工单/不产生 job.failed ->
#       refund.* 事件日志、系统审计与数据库落库校验。
# 说明：mock 网关默认跳过退款看门狗；脚本通过 REFUND_WATCHDOG_ENABLE_MOCK=1 显式开启，
#       并使用退款原因前缀 mock_query_success_/mock_query_closed_/mock_query_fail_ 模拟查单结果。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18119}"
GRPC_PORT="${GRPC_PORT:-19119}"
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
  refund_watchdog_minutes: 1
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
    tail -60 "$TMP_DIR/server.log" >&2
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

# 将工单 handled_at 回拨 $2 分钟，使其进入退款看门狗窗口
set_ticket_handled_old() {
  local ticket_id="$1" delta_minutes="$2"
  python3 - "$DB_FILE" "$ticket_id" "$delta_minutes" <<'PY'
import datetime, sqlite3, sys
db, ticket_id, delta = sys.argv[1], sys.argv[2], int(sys.argv[3])
con = sqlite3.connect(db)
t = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(minutes=delta)
s = t.strftime("%Y-%m-%d %H:%M:%S.%f") + "000 +0000 UTC"
con.execute("update refund_tickets set handled_at = ? where id = ?", (s, ticket_id))
con.commit()
PY
}

wait_ticket_status() {
  local ticket_id="$1" expected="$2"
  local i got
  for i in $(seq 1 40); do
    http_call GET "/v1/refund-tickets/${ticket_id}"
    got="$(json_field status || true)"
    if [[ "$got" == "$expected" ]]; then
      return 0
    fi
    sleep 0.25
  done
  fail "等待工单 ${ticket_id} 变为 ${expected} 超时（当前=${got:-unknown}）"
}

wait_log() {
  local pattern="$1"
  local i
  for i in $(seq 1 50); do
    if grep -q "$pattern" "$TMP_DIR/server.log" 2>/dev/null; then
      return 0
    fi
    sleep 0.2
  done
  fail "等待日志超时: ${pattern}"
}

make_paid_order() {
  local name="$1" idcard="$2" txid="$3" phone="$4"
  http_call POST /v1/players "{\"player\":{\"name\":\"${name}\",\"id_type\":\"id_card\"},\"id_card\":\"${idcard}\"}"
  assert_status 200 "创建选手 ${name}"
  local pid
  pid="$(json_field id)"
  http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${pid}\",\"contact_phone\":\"${phone}\"}"
  assert_status 200 "创建报名单 ${name}"
  local reg
  reg="$(json_field id)"
  http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${reg}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
  assert_status 200 "创建订单 ${name}"
  local oid ono
  oid="$(json_field id)"
  ono="$(json_field orderNo)"
  http_call POST /v1/payments/notify "{\"order_id\":\"${oid}\",\"transaction_id\":\"${txid}\",\"amount\":98000,\"status\":\"success\"}"
  assert_status 200 "支付订单 ${name}"
  echo "${oid} ${reg} ${ono}"
}

# 1. 启动服务（mock 网关 + 显式开启 mock 看门狗用于测试）
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_PAY_MOCK=1 REFUND_WATCHDOG_ENABLE_MOCK=1 SMS_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do
  if curl -s -o /dev/null "${BASE}/v1/refund-tickets"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/refund-tickets" || fail "服务未就绪"
pass "服务启动成功（短 tick + 退款看门狗配置） (${BASE})"

go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"

# 2. 基础数据：赛事/组别/三笔已支付报名订单
SEASON_ID="01920000-0000-7000-8000-000000001119"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 退款看门狗测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":10}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"

read -r ORDER1 REG1 ORDER1_NO <<< "$(make_paid_order 看门狗甲 110101201801019101 4200011901 13800138001)"
read -r ORDER2 REG2 ORDER2_NO <<< "$(make_paid_order 看门狗乙 110101201801019102 4200011902 13800138002)"
read -r ORDER3 REG3 ORDER3_NO <<< "$(make_paid_order 看门狗丙 110101201801019103 4200011903 13800138003)"
pass "已支付订单准备完成"

# 3. 查询 SUCCESS：看门狗补结账并幂等
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER1}\",\"reason\":\"mock_query_success_伤病退赛\"}"
assert_status 200 "登记工单甲"
T1="$(json_field id)"
T1_NO="$(json_field ticketNo)"
http_call POST "/v1/refund-tickets/${T1}/approve" '{"amount":98000}'
assert_status 200 "同意退款甲"
REFUND1="$(json_field refundId)"
set_ticket_handled_old "$T1" 30
wait_ticket_status "$T1" refunded
http_call GET "/v1/orders/${ORDER1}"
assert_field status refunded "看门狗补结账后订单状态"
http_call GET "/v1/registrations/${REG1}"
assert_field status withdrawn "看门狗补结账后报名单状态"
http_call GET "/v1/refund-tickets/${T1}"
assert_field refundId "$REFUND1" "看门狗补结账 refund_id"
wait_log "event=refund.settled"
# 多等两个 tick，验证不会重复补结账/重复写流水/重复日志
sleep 2.2
python3 - "$TMP_DIR/server.log" "$T1_NO" <<'PY' || fail "看门狗补结账幂等校验失败"
import sys
text = open(sys.argv[1], encoding="utf-8", errors="ignore").read()
lines = [l for l in text.splitlines() if " event=refund.settled " in l and "ticket_no=" + sys.argv[2] in l]
assert len(lines) == 1, lines
line = lines[0]
assert "source=watchdog" in line and "refund_id=" in line, line
PY
pass "超时未回调工单查询 SUCCESS 后补结账且幂等"

# 4. 查询 CLOSED：失败回退可重试
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER2}\",\"reason\":\"mock_query_closed_个人原因退赛\"}"
assert_status 200 "登记工单乙"
T2="$(json_field id)"
T2_NO="$(json_field ticketNo)"
http_call POST "/v1/refund-tickets/${T2}/approve" '{"amount":98000}'
assert_status 200 "同意退款乙"
REFUND2="$(json_field refundId)"
set_ticket_handled_old "$T2" 30
wait_ticket_status "$T2" refund_failed
http_call GET "/v1/orders/${ORDER2}"
assert_field status paid "看门狗失败回退后订单状态"
http_call GET "/v1/registrations/${REG2}"
assert_field status active "看门狗失败回退后报名单状态"
wait_log "event=refund.failed"
# 失败后可再次同意重试（复用同一 out_refund_no/refund_id）
http_call POST "/v1/refund-tickets/${T2}/approve" '{"amount":98000}'
assert_status 200 "失败后重试同意退款乙"
assert_field status approved "重试后工单状态"
assert_field refundId "$REFUND2" "重试复用 refund_id"
http_call GET "/v1/orders/${ORDER2}"
assert_field status refunding "重试后订单状态"
pass "超时未回调工单查询 CLOSED 后回退失败并可重试"

# 5. 查询失败：仅告警跳过，不阻断其他工单、不产生 job.failed
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER3}\",\"reason\":\"mock_query_fail_退赛\"}"
assert_status 200 "登记工单丙"
T3="$(json_field id)"
T3_NO="$(json_field ticketNo)"
http_call POST "/v1/refund-tickets/${T3}/approve" '{"amount":98000}'
assert_status 200 "同意退款丙"
REFUND3="$(json_field refundId)"
set_ticket_handled_old "$T3" 30
wait_log "event=refund.query_failed"
sleep 2.2
http_call GET "/v1/refund-tickets/${T3}"
assert_field status approved "查询失败后工单保持 approved"
http_call GET "/v1/orders/${ORDER3}"
assert_field status refunding "查询失败后订单保持 refunding"
python3 - "$TMP_DIR/server.log" "$T3_NO" <<'PY' || fail "查询失败告警/不限循环校验失败"
import sys
text = open(sys.argv[1], encoding="utf-8", errors="ignore").read()
lines = [l for l in text.splitlines() if " event=refund.query_failed " in l and "ticket_no=" + sys.argv[2] in l]
assert len(lines) >= 2, lines
assert "event=job.failed" not in text, text[-3000:]
assert "event=refund.settle_failed" not in text, text[-3000:]
assert "event=refund.record_failed" not in text, text[-3000:]
PY
pass "查询失败仅告警并跳过，不阻断调度循环"

# 6. 数据库、审计与事件日志校验
python3 - "$DB_FILE" "$ORDER1" "$ORDER2" "$ORDER3" "$REG1" "$REG2" "$T1" "$T2" "$T3" "$REFUND1" "$REFUND2" "$GROUP_ID" <<'PY' || fail "数据库/审计校验失败"
import json, sqlite3, sys
(db, o1, o2, o3, r1, r2, t1, t2, t3, rf1, rf2, group) = sys.argv[1:13]
con = sqlite3.connect(db)
tickets = {r[0]: r for r in con.execute("select id, ticket_no, status, refund_id from refund_tickets")}
assert tickets[t1][2] == "refunded" and tickets[t1][3] == rf1, tickets[t1]
assert tickets[t2][2] == "approved" and tickets[t2][3] == rf2, tickets[t2]
assert tickets[t3][2] == "approved", tickets[t3]
orders = {r[0]: r[1] for r in con.execute("select id, status from orders")}
assert orders[o1] == "refunded", orders
assert orders[o2] == "refunding", orders
assert orders[o3] == "refunding", orders
regs = {r[0]: r[1] for r in con.execute("select id, status from registrations")}
assert regs[r1] == "withdrawn" and regs[r2] == "active", regs
# 名额：甲退赛释放 1，乙/丙仍 active
assert con.execute("select taken from event_groups where id=?", (group,)).fetchone()[0] == 2
pays = con.execute("select order_id, refund_id, status, amount, raw_callback from payments where type='refund'").fetchall()
assert len(pays) == 2, pays
by_order = {r[0]: r for r in pays}
assert by_order[o1][1] == rf1 and by_order[o1][2] == "success" and by_order[o1][3] == 98000, by_order[o1]
assert by_order[o2][1] == rf2 and by_order[o2][2] == "failed" and by_order[o2][3] == 98000, by_order[o2]
assert all(r[4] is None for r in pays), pays

# 系统审计（admin_id 为空，source=watchdog）
logs = con.execute(
    "select admin_id, target_type, target_id, detail from admin_logs where action='admin.refund.notify' order by rowid"
).fetchall()
assert len(logs) == 2, logs
by_target = {r[2]: r for r in logs}
assert t1 in by_target and t2 in by_target, by_target
for tid, source in ((t1, "watchdog"), (t2, "watchdog")):
    admin_id, target_type, target_id, detail = by_target[tid]
    assert admin_id is None and target_type == "refund", by_target[tid]
    after = json.loads(detail)["after"]
    assert after.get("source") == source, after
assert json.loads(by_target[t1][3])["after"]["status"] == "refunded"
assert json.loads(by_target[t2][3])["after"]["status"] == "refund_failed"
assert json.loads(by_target[t2][3])["after"].get("wechat_status") == "CLOSED"
PY
pass "数据库落库、系统审计与事件日志校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
