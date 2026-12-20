#!/usr/bin/env bash
# 微信退款与退款回调（T15）流程测试脚本（mock 网关）
# 覆盖：同意退款调用网关并持久化 refund_id -> 回调验签失败 401 -> PROCESSING 不改状态 ->
#       金额不一致拒绝 -> SUCCESS 结账（订单/报名/名额/退款流水/佣金冲正/通知入队，幂等）->
#       网关失败回退可重试（复用 out_refund_no）-> CLOSED 回退可重试 -> 迟到 SUCCESS 仍完成退款 ->
#       数据库落库、通知入队幂等、审计与 refund.* 事件日志校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18115}"
GRPC_PORT="${GRPC_PORT:-19115}"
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
cat > "$CONF_DIR/config.yaml" <<CONF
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
CONF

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

refund_notify() {
  local body="$1"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Content-Type: application/json' --data-binary "$body" \
    "${BASE}/v1/payments/wechat/refund-notify")" || fail "退款回调请求失败"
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

# 创建已支付报名订单（带联系电话与机构归属，用于佣金/通知校验）。
make_paid_order() {
  local name="$1" idcard="$2" txid="$3" phone="$4"
  http_call POST /v1/players "{\"player\":{\"name\":\"${name}\",\"id_type\":\"id_card\"},\"id_card\":\"${idcard}\"}"
  assert_status 200 "创建选手 ${name}"
  local pid
  pid="$(json_field id)"
  http_call POST "/v1/events/${EVENT_ID}/players/${pid}/institution-attribution" "{\"institution_id\":\"${INST_ID}\"}"
  assert_status 200 "指定机构归属 ${name}"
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

# 1. 启动服务（mock 网关）
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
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
pass "服务启动成功 (${BASE})"

go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"

# 2. 公共回调路由：免登录 POST、GET 不放行
http_call GET /v1/payments/wechat/refund-notify "" 0
assert_status 401 "GET 退款回调路径不应免登录"
BAD_BODY='{"id":"ev-bad","event_type":"REFUND.SUCCESS","resource_type":"encrypt-resource","resource":{"algorithm":"AEAD_AES_256_GCM","original_type":"refund","ciphertext":"ZmFrZQ==","associated_data":"refund","nonce":"abcdef123456"}}'
refund_notify "$BAD_BODY"
assert_status 401 "伪造签名加密退款回调"
assert_field code FAIL "验签失败返回 FAIL"
pass "退款回调免登录路由与验签失败 401 正常"

# 3. 基础数据与已支付订单
SEASON_ID="01920000-0000-7000-8000-000000001115"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 退款回调测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"
http_call POST /v1/institutions '{"name":"退款回调测试机构","referral_code":"RF-A1","commission_rate":1000}'
assert_status 200 "创建机构"
INST_ID="$(json_field id)"
http_call POST "/v1/institutions/${INST_ID}/status" '{"status":"active"}'
assert_status 200 "审核机构"

read -r ORDER1 REG1 ORDER1_NO <<< "$(make_paid_order 退款选手甲 110101201801015111 4200011501 13800138000)"
pass "基础数据准备完成（订单 ${ORDER1} 已支付，佣金与通知手机号已就绪）"

# 4. 同意退款：调用 gopay 网关、持久化 refund_id，订单进入 refunding
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER1}\",\"reason\":\"伤病退赛\"}"
assert_status 200 "登记工单甲"
TICKET1="$(json_field id)"
TICKET1_NO="$(json_field ticketNo)"
http_call POST "/v1/refund-tickets/${TICKET1}/approve" '{"amount":98000}'
assert_status 200 "同意退款甲"
assert_field status approved "同意后工单状态"
REFUND1="$(json_field refundId)"
[[ "$REFUND1" == mock-refund-* ]] || fail "应持久化 mock 退款单号，实际=${REFUND1}"
http_call GET "/v1/orders/${ORDER1}"
assert_field status refunding "同意后退款中订单状态"
python3 - "$DB_FILE" "$TICKET1" "$REFUND1" "$TICKET1_NO" <<'PY' || fail "refund_id 持久化校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
row = con.execute("select refund_id, ticket_no, status from refund_tickets where id=?", (sys.argv[2],)).fetchone()
assert row is not None and row[0] == sys.argv[3] and row[1] == sys.argv[4] and row[2] == "approved", row
assert con.execute("select count(*) from payments where type='refund'").fetchone()[0] == 0
PY
grep -q "event=refund.initiated" "$TMP_DIR/server.log" || fail "应输出 refund.initiated 日志"
pass "同意退款调用网关、持久化 refund_id 并进入 refunding"

# 5. 回调校验：PROCESSING 不改状态、金额不一致拒绝
PROCESSING_BODY="{\"out_trade_no\":\"${ORDER1_NO}\",\"out_refund_no\":\"${TICKET1_NO}\",\"refund_id\":\"${REFUND1}\",\"refund_status\":\"PROCESSING\",\"amount\":{\"total\":98000,\"refund\":98000}}"
refund_notify "$PROCESSING_BODY"
assert_status 200 "PROCESSING 退款回调"
assert_field code SUCCESS "PROCESSING 回调 code"
http_call GET "/v1/refund-tickets/${TICKET1}"
assert_field status approved "PROCESSING 后工单保持 approved"
http_call GET "/v1/orders/${ORDER1}"
assert_field status refunding "PROCESSING 后订单保持 refunding"
MISMATCH_BODY="{\"out_trade_no\":\"${ORDER1_NO}\",\"out_refund_no\":\"${TICKET1_NO}\",\"refund_id\":\"${REFUND1}\",\"refund_status\":\"SUCCESS\",\"amount\":{\"total\":98000,\"refund\":100}}"
refund_notify "$MISMATCH_BODY"
assert_status 500 "金额不一致退款回调"
assert_field code FAIL "金额不一致回调 code"
http_call GET "/v1/refund-tickets/${TICKET1}"
assert_field status approved "金额不一致后工单保持 approved"
http_call GET "/v1/orders/${ORDER1}"
assert_field status refunding "金额不一致后订单保持 refunding"
pass "退款回调 PROCESSING 不改状态、金额不一致拒绝正常"

# 6. SUCCESS 回调：结账订单/报名/名额/退款流水/佣金冲正/通知入队，幂等
SUCCESS_BODY="{\"out_trade_no\":\"${ORDER1_NO}\",\"out_refund_no\":\"${TICKET1_NO}\",\"refund_id\":\"${REFUND1}\",\"refund_status\":\"SUCCESS\",\"amount\":{\"total\":98000,\"refund\":98000}}"
refund_notify "$SUCCESS_BODY"
assert_status 200 "SUCCESS 退款回调"
assert_field code SUCCESS "SUCCESS 回调 code"
assert_field message 成功 "SUCCESS 回调 message"
http_call GET "/v1/refund-tickets/${TICKET1}"
assert_field status refunded "退款成功后工单状态"
assert_field refundId "$REFUND1" "退款成功后 refund_id"
http_call GET "/v1/orders/${ORDER1}"
assert_field status refunded "退款成功后订单状态"
http_call GET "/v1/registrations/${REG1}"
assert_field status withdrawn "退款成功后报名单状态"
http_call GET "/v1/institution-commissions?order_id=${ORDER1}"
python3 - "$BODY_FILE" <<'PY' || fail "退款后佣金冲正异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1, items
c = items[0]
assert c["status"] == "canceled" and int(c["commissionAmount"]) == 0, c
PY
http_call GET "/v1/institution-balances/${INST_ID}"
python3 - "$BODY_FILE" <<'PY' || fail "退款后机构余额冲正异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 0 and int(b["availableAmount"]) == 0, b
PY
# 重复 SUCCESS 回调：幂等不重复结账/写通知
refund_notify "$SUCCESS_BODY"
assert_status 200 "重复 SUCCESS 退款回调"
assert_field code SUCCESS "重复 SUCCESS 回调 code"
python3 - "$TMP_DIR/server.log" <<'PY' || fail "重复成功回调不应重复输出 refund.settled"
import sys
text = open(sys.argv[1], encoding="utf-8", errors="ignore").read()
assert text.count("event=refund.settled") == 1, text.count("event=refund.settled")
PY
pass "退款成功回调推进订单/报名/名额、冲正佣金并入队通知且幂等"

# 7. 网关失败回退可重试 + CLOSED 回退 + 迟到 SUCCESS 仍完成退款
read -r ORDER2 REG2 ORDER2_NO <<< "$(make_paid_order 退款选手乙 110101201801015112 4200011502 13900139000)"
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER2}\",\"reason\":\"个人原因退赛\",\"amount\":422}"
assert_status 200 "登记工单乙（金额 422 触发网关失败）"
TICKET2="$(json_field id)"
TICKET2_NO="$(json_field ticketNo)"
http_call POST "/v1/refund-tickets/${TICKET2}/approve" '{"amount":422}'
assert_status 503 "网关退款失败"
assert_reason REFUND_GATEWAY_FAILED "网关退款失败 reason"
http_call GET "/v1/refund-tickets/${TICKET2}"
assert_field status refund_failed "网关失败后工单状态"
http_call GET "/v1/orders/${ORDER2}"
assert_field status paid "网关失败后订单回退 paid"
# 重试同意：复用同一 out_refund_no，调整金额
http_call POST "/v1/refund-tickets/${TICKET2}/approve" '{"amount":98000,"adjust_reason":"恢复全额退款"}'
assert_status 200 "失败后重试同意退款"
assert_field status approved "重试后工单状态"
REFUND2="$(json_field refundId)"
[[ "$REFUND2" == mock-refund-* ]] || fail "重试后应持久化退款单号，实际=${REFUND2}"
http_call GET "/v1/orders/${ORDER2}"
assert_field status refunding "重试后订单 refunding"

# CLOSED 回调：工单回退 refund_failed、订单回退 paid、写入 failed 退款流水
CLOSED_BODY="{\"out_trade_no\":\"${ORDER2_NO}\",\"out_refund_no\":\"${TICKET2_NO}\",\"refund_id\":\"${REFUND2}\",\"refund_status\":\"CLOSED\",\"amount\":{\"total\":98000,\"refund\":98000}}"
refund_notify "$CLOSED_BODY"
assert_status 200 "CLOSED 退款回调"
assert_field code SUCCESS "CLOSED 回调 code"
http_call GET "/v1/refund-tickets/${TICKET2}"
assert_field status refund_failed "CLOSED 后工单状态"
http_call GET "/v1/orders/${ORDER2}"
assert_field status paid "CLOSED 后订单回退 paid"
refund_notify "$CLOSED_BODY"
assert_status 200 "重复 CLOSED 退款回调"

# 迟到 SUCCESS（退款接口超时但微信实际成功，以回调为准）：仍应完成退款
SUCCESS2_BODY="{\"out_trade_no\":\"${ORDER2_NO}\",\"out_refund_no\":\"${TICKET2_NO}\",\"refund_id\":\"${REFUND2}\",\"refund_status\":\"SUCCESS\",\"amount\":{\"total\":98000,\"refund\":98000}}"
refund_notify "$SUCCESS2_BODY"
assert_status 200 "迟到 SUCCESS 退款回调"
assert_field code SUCCESS "迟到 SUCCESS 回调 code"
http_call GET "/v1/refund-tickets/${TICKET2}"
assert_field status refunded "迟到成功后工单状态"
http_call GET "/v1/orders/${ORDER2}"
assert_field status refunded "迟到成功后订单状态"
http_call GET "/v1/registrations/${REG2}"
assert_field status withdrawn "迟到成功后报名单状态"
http_call GET "/v1/institution-balances/${INST_ID}"
python3 - "$BODY_FILE" <<'PY' || fail "迟到成功后机构余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 0 and int(b["availableAmount"]) == 0, b
PY
grep -q "event=refund.failed" "$TMP_DIR/server.log" || fail "应输出 refund.failed 日志"
pass "网关失败回退重试、CLOSED 回退与迟到成功回调正常"

# 8. 数据库落库、通知入队幂等、审计与事件日志校验
python3 - "$DB_FILE" "$ORDER1" "$ORDER2" "$REG1" "$REG2" "$TICKET1" "$TICKET2" "$REFUND1" "$REFUND2" "$INST_ID" "$GROUP_ID" <<'PY' || fail "数据库/通知/审计校验失败"
import json, sqlite3, sys
(db, o1, o2, r1, r2, t1, t2, rf1, rf2, inst, group) = sys.argv[1:12]
con = sqlite3.connect(db)

# 索引与字段
index_sql = {r[0]: r[1] for r in con.execute("select name, sql from sqlite_master where type='index'")}
assert "uq_refund_tickets_refund_id" in index_sql, index_sql.keys()
sql = con.execute("select sql from sqlite_master where name='refund_tickets'").fetchone()[0]
assert "refund_id" in sql, sql

tickets = {r[0]: r for r in con.execute("select id, ticket_no, status, refund_id from refund_tickets")}
assert tickets[t1][2] == "refunded" and tickets[t1][3] == rf1, tickets[t1]
assert tickets[t2][2] == "refunded" and tickets[t2][3] == rf2 and rf1 != rf2, tickets[t2]

orders = {r[0]: r[1] for r in con.execute("select id, status from orders")}
assert orders[o1] == "refunded" and orders[o2] == "refunded", orders
regs = {r[0]: r[1] for r in con.execute("select id, status from registrations")}
assert regs[r1] == "withdrawn" and regs[r2] == "withdrawn", regs
assert con.execute("select taken from event_groups where id=?", (group,)).fetchone()[0] == 0

refund_pays = con.execute(
    "select order_id, refund_id, amount, status, raw_callback, notified_at from payments where type='refund' order by refund_id"
).fetchall()
assert len(refund_pays) == 2, refund_pays
by_refund = {r[1]: r for r in refund_pays}
assert by_refund[rf1][0] == o1 and by_refund[rf1][2] == 98000 and by_refund[rf1][3] == "success", by_refund[rf1]
assert by_refund[rf1][4] and rf1 in by_refund[rf1][4] and by_refund[rf1][5] is not None, by_refund[rf1]
assert by_refund[rf2][0] == o2 and by_refund[rf2][2] == 98000 and by_refund[rf2][3] == "success", by_refund[rf2]
assert by_refund[rf2][4] and "SUCCESS" in by_refund[rf2][4] and by_refund[rf2][5] is not None, by_refund[rf2]

comm = con.execute("select status, commission_amount from institution_commissions").fetchall()
assert len(comm) == 2 and all(c == ("canceled", 0) for c in comm), comm
bal = con.execute("select pending_amount, available_amount from institution_balances where institution_id=?", (inst,)).fetchone()
assert bal == (0, 0), bal
cancel_logs = con.execute("select count(*) from institution_balance_logs where type='commission_cancel'").fetchone()[0]
assert cancel_logs == 2, cancel_logs

# 退款结果通知队列：工单甲 1 条 refunded，工单乙 1 条 refund_failed + 1 条 refunded，dedupe_key 幂等
msgs = con.execute("select scene, target_type, target_id, phone, status, dedupe_key from message_logs where scene='refund_result' order by dedupe_key").fetchall()
assert len(msgs) == 3, msgs
keys = {m[5] for m in msgs}
t1_no = tickets[t1][1]
t2_no = tickets[t2][1]
assert keys == {
    f"refund_result:{t1_no}:refunded",
    f"refund_result:{t2_no}:refund_failed",
    f"refund_result:{t2_no}:refunded",
}, keys
by_key = {m[5]: m for m in msgs}
assert by_key[f"refund_result:{t1_no}:refunded"][2:5] == (t1, "13800138000", "pending"), by_key
assert by_key[f"refund_result:{t2_no}:refund_failed"][2:5] == (t2, "13900139000", "pending"), by_key
assert by_key[f"refund_result:{t2_no}:refunded"][2:5] == (t2, "13900139000", "pending"), by_key
assert all(m[0] == "refund_result" and m[1] == "refund_ticket" for m in msgs), msgs

# 审计：同意 2 次（含重试）、失败 1 次（网关失败）、回调结果 3 次（甲成功、乙关闭、乙迟到成功）
approve_logs = con.execute("select admin_id, detail from admin_logs where action='admin.refund.approve'").fetchall()
assert len(approve_logs) == 2, approve_logs
for admin_id, detail in approve_logs:
    assert admin_id is not None, approve_logs
    d = json.loads(detail)["after"]
    assert d.get("refund_id", "").startswith("mock-refund-"), d
fail_logs = con.execute("select count(*) from admin_logs where action='admin.refund.fail'").fetchone()[0]
assert fail_logs == 1, fail_logs
notify_logs = con.execute("select admin_id, detail from admin_logs where action='admin.refund.notify'").fetchall()
assert len(notify_logs) == 3, notify_logs
for admin_id, detail in notify_logs:
    assert admin_id is None, notify_logs
    d = json.loads(detail)["after"]
    assert d.get("source") == "callback", d
PY

python3 - "$TMP_DIR/server.log" <<'PY' || fail "事件日志数量校验失败"
import sys
text = open(sys.argv[1], encoding="utf-8", errors="ignore").read()
counts = {
    "event=refund.notify_rejected": 1,
    "event=refund.initiated": 2,
    "event=refund.settled": 2,
    "event=refund.failed": 2,
}
for key, want in counts.items():
    got = text.count(key)
    assert got == want, f"{key}: 期望 {want} 实际 {got}"
PY
pass "数据库落库、通知入队幂等、审计与 refund.* 事件日志校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
