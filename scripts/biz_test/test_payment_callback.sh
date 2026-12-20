#!/usr/bin/env bash
# 微信支付结果回调与真实结账（T14）流程测试脚本（mock 网关明文回调）
# 覆盖：免登录回调路由、验签失败 401、成功结账（payments→orders→registrations + 同事务佣金/余额）->
#       transaction_id 幂等 -> 金额不一致拒绝 -> 关闭/失败回调取消订单并释放名额、NOTPAY 不改状态 ->
#       数据库落库、raw_callback 留档、审计与 payment.* 事件日志校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18114}"
GRPC_PORT="${GRPC_PORT:-19114}"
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
    tail -40 "$TMP_DIR/server.log" >&2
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

notify_call() {
  local body="$1" extra_header="${2:-}"
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Content-Type: application/json' --data-binary "$body")
  if [[ -n "$extra_header" ]]; then
    args+=(-H "$extra_header")
  fi
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}/v1/payments/wechat/notify")" || fail "回调请求失败"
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

# 1. 启动服务（mock 网关，回调路由免登录）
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

go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"

# 2. 验签失败：伪造加密回调缺少合法签名 -> HTTP 401 且返回非 success
BAD_BODY='{"id":"ev-bad","event_type":"TRANSACTION.SUCCESS","resource_type":"encrypt-resource","resource":{"algorithm":"AEAD_AES_256_GCM","original_type":"transaction","ciphertext":"ZmFrZQ==","associated_data":"transaction","nonce":"abcdef123456"}}'
notify_call "$BAD_BODY"
assert_status 401 "伪造签名加密回调"
assert_field code FAIL "验签失败返回 FAIL"
notify_call "$BAD_BODY" "Wechatpay-Timestamp: 1700000000"
assert_status 401 "错误签名请求头回调"
pass "回调验签失败返回 HTTP 401 与非 success 正常"

# 3. 基础数据：赛事/组别/机构/选手/报名/归属/订单
SEASON_ID="01920000-0000-7000-8000-00000000c114"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 支付回调测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":10}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"

http_call POST /v1/institutions '{"name":"回调测试机构","referral_code":"CB-A1","commission_rate":1000}'
assert_status 200 "创建机构"
INST_ID="$(json_field id)"
http_call POST "/v1/institutions/${INST_ID}/status" '{"status":"active"}'
assert_status 200 "审核机构"

taken_value() {
  python3 - "$DB_FILE" "$GROUP_ID" <<'PY_DATA'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
row = con.execute("select taken from event_groups where id = ?", (sys.argv[2],)).fetchone()
print(row[0] if row else "")
PY_DATA
}

make_player_reg_order() {
  local name="$1" idcard="$2" order_no="$3"
  http_call POST /v1/players "{\"player\":{\"name\":\"${name}\",\"id_type\":\"id_card\"},\"id_card\":\"${idcard}\"}"
  assert_status 200 "创建选手 ${name}"
  local player
  player="$(json_field id)"
  http_call POST "/v1/events/${EVENT_ID}/players/${player}/institution-attribution" "{\"institution_id\":\"${INST_ID}\"}"
  assert_status 200 "指定归属 ${name}"
  http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${player}\"}"
  assert_status 200 "创建报名单 ${name}"
  local reg
  reg="$(json_field id)"
  http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${reg}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
  assert_status 200 "创建订单 ${order_no}"
  local order
  order="$(json_field id)"
  local real_order_no
  real_order_no="$(json_field orderNo)"
  echo "${order} ${reg} ${real_order_no}"
}

read -r ORDER1 REG1 ORDER1_NO <<< "$(make_player_reg_order 回调选手甲 110101201801014111 CB-ORDER-1)"
pass "回调测试基础数据准备完成"

# 4. 成功回调：结账 payments → orders → registrations，同事务计提佣金与余额
CALLBACK1="{\"out_trade_no\":\"${ORDER1_NO}\",\"transaction_id\":\"4200011401\",\"trade_state\":\"SUCCESS\",\"amount\":{\"total\":98000,\"currency\":\"CNY\"}}"
notify_call "$CALLBACK1"
assert_status 200 "支付成功回调"
assert_field code SUCCESS "支付成功回调 code"
assert_field message 成功 "支付成功回调 message"

http_call GET "/v1/orders/${ORDER1}"
assert_status 200 "查询回调后订单"
assert_field status paid "回调后订单状态"
[[ "$(json_field paidAt)" != "" ]] || fail "回调后订单应有 paid_at"
http_call GET "/v1/registrations/${REG1}"
assert_status 200 "查询回调后报名单"
assert_field status active "回调后报名单状态"
[[ "$(json_field confirmedAt)" != "" ]] || fail "回调后报名单应有 confirmed_at"

http_call GET "/v1/payments?filter=order_id%3D%22${ORDER1}%22"
assert_status 200 "查询回调生成支付流水"
python3 - "$BODY_FILE" "$ORDER1" "$ORDER1_NO" <<'PY' || fail "回调支付流水异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("payments") or []
assert len(items) == 1, items
p = items[0]
assert p["orderId"] == sys.argv[2] and p["type"] == "pay" and p["status"] == "success", p
assert p["transactionId"] == "4200011401" and int(p["amount"]) == 98000, p
assert p.get("notifiedAt") and sys.argv[3] in p.get("rawCallback", ""), p
PY
http_call GET "/v1/institution-commissions?order_id=${ORDER1}"
assert_status 200 "查询回调计提佣金"
python3 - "$BODY_FILE" "$INST_ID" <<'PY' || fail "回调同事务佣金计提异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1, items
c = items[0]
assert c["institutionId"] == sys.argv[2] and c["status"] == "pending", c
assert int(c["baseAmount"]) == 98000 and int(c["commissionRate"]) == 1000 and int(c["commissionAmount"]) == 9800, c
PY
http_call GET "/v1/institution-balances/${INST_ID}"
assert_status 200 "查询回调后机构余额"
python3 - "$BODY_FILE" <<'PY' || fail "回调同事务余额入账异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 9800 and int(b["availableAmount"]) == 0, b
PY
grep -q "event=payment.settled" "$TMP_DIR/server.log" || fail "服务日志应输出 payment.settled"
pass "支付成功回调解密结账、报名激活、佣金与余额同事务入账正常"

# 5. transaction_id 幂等：重复回调返回 SUCCESS，不重复入账/计提/写日志
notify_call "$CALLBACK1"
assert_status 200 "重复支付成功回调"
assert_field code SUCCESS "重复回调 code"
http_call GET "/v1/payments?filter=order_id%3D%22${ORDER1}%22"
assert_status 200 "重复回调后查询流水"
python3 - "$BODY_FILE" <<'PY' || fail "重复回调不应新增流水"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("payments") or []
assert len(items) == 1, items
PY
http_call GET "/v1/institution-commissions?order_id=${ORDER1}"
python3 - "$BODY_FILE" <<'PY' || fail "重复回调不应重复计提佣金"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1, items
PY
http_call GET "/v1/institution-balances/${INST_ID}"
python3 - "$BODY_FILE" <<'PY' || fail "重复回调不应重复增加余额"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 9800, b
PY
python3 - "$TMP_DIR/server.log" <<'PY' || fail "重复回调不应重复输出 payment.settled"
import sys
text = open(sys.argv[1], encoding="utf-8", errors="ignore").read()
assert text.count("event=payment.settled") == 1, text.count("event=payment.settled")
PY
pass "transaction_id 幂等、不重复结账与日志正常"

# 6. 金额不一致拒绝：返回非 success，订单保持待支付且不写流水
http_call POST /v1/orders '{"items":[{"item_type":"add_on","name_snapshot":"摄影","unit_price":500,"quantity":1}]}'
assert_status 200 "创建金额校验订单"
ORDER2="$(json_field id)"
http_call GET "/v1/orders/${ORDER2}"
assert_status 200 "查询金额校验订单"
ORDER2_NO="$(json_field orderNo)"
CALLBACK2="{\"out_trade_no\":\"${ORDER2_NO}\",\"transaction_id\":\"4200011402\",\"trade_state\":\"SUCCESS\",\"amount\":{\"total\":499,\"currency\":\"CNY\"}}"
notify_call "$CALLBACK2"
assert_status 500 "金额不一致回调"
assert_field code FAIL "金额不一致返回 FAIL"
http_call GET "/v1/orders/${ORDER2}"
assert_status 200 "金额不一致后查询订单"
assert_field status pending_payment "金额不一致后订单应保持待支付"
http_call GET "/v1/payments?filter=order_id%3D%22${ORDER2}%22"
python3 - "$BODY_FILE" <<'PY' || fail "金额不一致不应写入支付流水"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("payments") or []
assert len(items) == 0, items
PY
grep -q "event=payment.amount_mismatch" "$TMP_DIR/server.log" || fail "应输出 payment.amount_mismatch 日志"
pass "回调金额不一致拒绝与错误日志正常"

# 7. 关闭/失败回调：取消订单、取消报名单、释放名额并留档流水
TAKEN_BEFORE="$(taken_value)"
read -r ORDER3 REG3 ORDER3_NO <<< "$(make_player_reg_order 回调选手乙 110101201801014112 CB-ORDER-3)"
TAKEN_AFTER="$(taken_value)"
[[ "$TAKEN_AFTER" == "$((TAKEN_BEFORE + 1))" ]] || fail "创建报名单后名额应 +1"
CALLBACK3="{\"out_trade_no\":\"${ORDER3_NO}\",\"transaction_id\":\"4200011403\",\"trade_state\":\"CLOSED\",\"amount\":{\"total\":98000,\"currency\":\"CNY\"}}"
notify_call "$CALLBACK3"
assert_status 200 "关闭回调"
assert_field code SUCCESS "关闭回调 code"
http_call GET "/v1/orders/${ORDER3}"
assert_status 200 "关闭回调后查询订单"
assert_field status canceled "关闭回调后订单状态"
assert_field cancelReason pay_failed "关闭回调取消原因"
http_call GET "/v1/registrations/${REG3}"
assert_status 200 "关闭回调后查询报名单"
assert_field status canceled "关闭回调后报名单状态"
TAKEN_AFTER_CLOSE="$(taken_value)"
[[ "$TAKEN_AFTER_CLOSE" == "$TAKEN_BEFORE" ]] || fail "关闭回调应释放名额: before=${TAKEN_BEFORE} after=${TAKEN_AFTER_CLOSE}"
http_call GET "/v1/payments?filter=order_id%3D%22${ORDER3}%22"
python3 - "$BODY_FILE" "$ORDER3" <<'PY' || fail "关闭回调流水异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("payments") or []
assert len(items) == 1, items
p = items[0]
assert p["status"] == "closed" and p["transactionId"] == "4200011403", p
assert "CLOSED" in p.get("rawCallback", ""), p
PY
http_call GET "/v1/institution-commissions?order_id=${ORDER3}"
python3 - "$BODY_FILE" <<'PY' || fail "关闭订单不应计提佣金"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 0, items
PY
# PAYERROR 回调置 failed 流水并取消订单
http_call POST /v1/orders '{"items":[{"item_type":"add_on","name_snapshot":"失败订单","unit_price":300,"quantity":1}]}'
assert_status 200 "创建支付失败订单"
ORDER4="$(json_field id)"
http_call GET "/v1/orders/${ORDER4}"
ORDER4_NO="$(json_field orderNo)"
CALLBACK4="{\"out_trade_no\":\"${ORDER4_NO}\",\"transaction_id\":\"4200011404\",\"trade_state\":\"PAYERROR\",\"amount\":{\"total\":300,\"currency\":\"CNY\"}}"
notify_call "$CALLBACK4"
assert_status 200 "PAYERROR 回调"
http_call GET "/v1/orders/${ORDER4}"
assert_field status canceled "PAYERROR 后订单状态"
http_call GET "/v1/payments?filter=order_id%3D%22${ORDER4}%22"
python3 - "$BODY_FILE" <<'PY' || fail "PAYERROR 流水状态异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("payments") or []
assert len(items) == 1 and items[0]["status"] == "failed", items
PY
grep -q "event=payment.closed" "$TMP_DIR/server.log" || fail "应输出 payment.closed 日志"
pass "关闭/失败回调取消订单、释放名额并留档流水正常"

# 8. NOTPAY 回调仅确认收到，不改变订单状态
http_call POST /v1/orders '{"items":[{"item_type":"add_on","name_snapshot":"未支付订单","unit_price":200,"quantity":1}]}'
assert_status 200 "创建未支付订单"
ORDER5="$(json_field id)"
http_call GET "/v1/orders/${ORDER5}"
ORDER5_NO="$(json_field orderNo)"
notify_call "{\"out_trade_no\":\"${ORDER5_NO}\",\"transaction_id\":\"4200011405\",\"trade_state\":\"NOTPAY\",\"amount\":{\"total\":200,\"currency\":\"CNY\"}}"
assert_status 200 "NOTPAY 回调"
assert_field code SUCCESS "NOTPAY 回调 code"
http_call GET "/v1/orders/${ORDER5}"
assert_field status pending_payment "NOTPAY 后订单应保持待支付"
http_call GET "/v1/payments?filter=order_id%3D%22${ORDER5}%22"
python3 - "$BODY_FILE" <<'PY' || fail "NOTPAY 不应写入流水"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("payments") or []
assert len(items) == 0, items
PY
# 不存在的订单号返回非 success
notify_call '{"out_trade_no":"NO-SUCH-ORDER","transaction_id":"4200011499","trade_state":"SUCCESS","amount":{"total":100,"currency":"CNY"}}'
assert_status 500 "不存在订单回调"
assert_field code FAIL "不存在订单回调 code"
pass "NOTPAY 回调与异常订单处理正常"

# 9. 数据库、审计日志与响应校验
python3 - "$DB_FILE" "$ORDER1" "$ORDER2" "$ORDER3" "$ORDER4" "$ORDER5" "$REG1" "$REG3" "$INST_ID" "$ORDER1_NO" <<'PY' || fail "数据库/审计校验失败"
import json, sqlite3, sys
(db, o1, o2, o3, o4, o5, r1, r3, inst, order1_no) = sys.argv[1:11]
con = sqlite3.connect(db)

orders = {r[0]: r for r in con.execute("select id, status, cancel_reason from orders")}
assert orders[o1][1:] == ("paid", None), orders[o1]
assert orders[o2][1:] == ("pending_payment", None), orders[o2]
assert orders[o3][1:] == ("canceled", "pay_failed"), orders[o3]
assert orders[o4][1:] == ("canceled", "pay_failed"), orders[o4]
assert orders[o5][1:] == ("pending_payment", None), orders[o5]

regs = {r[0]: r for r in con.execute("select id, status from registrations")}
assert regs[r1][1] == "active", regs[r1]
assert regs[r3][1] == "canceled", regs[r3]

pays = {r[0]: r for r in con.execute(
    "select id, transaction_id, status, amount, raw_callback, notified_at from payments")}
assert len(pays) == 3, pays
by_tx = {r[1]: r for r in pays.values()}
assert by_tx["4200011401"][2] == "success" and by_tx["4200011401"][3] == 98000 and by_tx["4200011401"][4], by_tx["4200011401"]
assert order1_no in by_tx["4200011401"][4], by_tx["4200011401"]
assert by_tx["4200011403"][2] == "closed" and "CLOSED" in by_tx["4200011403"][4], by_tx["4200011403"]
assert by_tx["4200011404"][2] == "failed" and "PAYERROR" in by_tx["4200011404"][4], by_tx["4200011404"]
assert all(r[5] is not None for r in pays.values()), pays

comm = con.execute("select institution_id, commission_amount, status from institution_commissions").fetchall()
assert len(comm) == 1 and comm[0] == (inst, 9800, "pending"), comm
bal = con.execute("select pending_amount, available_amount from institution_balances where institution_id=?", (inst,)).fetchone()
assert bal == (9800, 0), bal

logs = con.execute(
    "select admin_id, action, target_type, detail from admin_logs where action = 'admin.payment.notify' order by rowid asc").fetchall()
assert len(logs) == 3, logs
for r in logs:
    assert r[0] is None and r[2] == "payment", r
    detail = json.loads(r[3])
    assert detail["after"]["source"] == "callback", detail
PY
# 未知订单号回调返回非 success 让微信重试
notify_call '{"out_trade_no":"NO-SUCH-ORDER-2","transaction_id":"4200011498","trade_state":"NOTPAY"}'
assert_status 500 "未知订单 NOTPAY 回调"
assert_field code FAIL "未知订单回调 code"
pass "数据库落库、raw_callback、审计与回调响应校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
