#!/usr/bin/env bash
# 支付流水（payments）业务流程测试脚本
# 覆盖：支付成功回调（入账 + 订单置 paid + 关联报名单置 active）->
#       交易号幂等 -> 金额校验 -> 失败回调不影响订单 -> 后续成功结算 ->
#       已支付订单拒绝新交易号 -> 列表/详情/鉴权/数据库约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18086}"
GRPC_PORT="${GRPC_PORT:-19086}"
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
  if curl -s -o /dev/null "${BASE}/v1/payments"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/payments" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 登录与鉴权
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/payments "" 0
assert_status 401 "未登录访问"
pass "管理员登录与未登录拦截正常"

# 3. 基础数据：赛事/组别/选手/待支付报名单/待支付订单
SEASON_ID="01920000-0000-7000-8000-00000000eeff"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 支付测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"
http_call POST /v1/players '{"player":{"name":"选手甲"},"id_card":"110101201501013001"}'
assert_status 200 "创建选手"
PLAYER_ID="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_ID}\"}"
assert_status 200 "创建报名单"
REG_ID="$(json_field id)"
assert_field status pending_payment "报名单初始状态"

http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${REG_ID}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建报名订单"
ORDER1="$(json_field id)"
assert_field status pending_payment "订单1初始状态"
pass "测试基础数据准备完成"

# 4. 支付成功回调：入账 + 订单 paid + 报名单 active
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER1}\",\"transaction_id\":\"4200000001\",\"amount\":98000,\"status\":\"success\",\"raw_callback\":\"{\\\"trade_state\\\":\\\"SUCCESS\\\"}\"}"
assert_status 200 "支付成功回调"
PAY1="$(json_field id)"
assert_field orderId "$ORDER1" "流水 order_id"
assert_field type pay "流水类型"
assert_field status success "流水状态"
assert_field transactionId 4200000001 "交易号"
[[ "$(json_field notifiedAt)" != "" ]] || fail "应记录 notifiedAt"
[[ "$(json_field rawCallback)" == *trade_state* ]] || fail "应保存 raw_callback"

http_call GET "/v1/orders/${ORDER1}"
assert_status 200 "查询订单1"
assert_field status paid "订单1状态"
[[ "$(json_field paidAt)" != "" ]] || fail "订单1应有 paid_at"
http_call GET "/v1/registrations/${REG_ID}"
assert_status 200 "查询报名单"
assert_field status active "报名单状态"
[[ "$(json_field confirmedAt)" != "" ]] || fail "报名单应有 confirmed_at"
pass "支付成功回调入账并联动订单/报名单正常"

# 5. 交易号幂等：同交易号重复回调返回原流水，不重复入账
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER1}\",\"transaction_id\":\"4200000001\",\"amount\":98000,\"status\":\"success\"}"
assert_status 200 "重复支付回调"
assert_field id "$PAY1" "幂等返回原流水"
assert_field status success "幂等回调状态"
pass "支付回调交易号幂等正常"

# 6. 金额不一致拒绝；失败回调不影响订单；后续成功回调结算
http_call POST /v1/orders '{"items":[{"item_type":"add_on","name_snapshot":"赛事摄影","unit_price":500,"quantity":1}]}'
assert_status 200 "创建订单2"
ORDER2="$(json_field id)"
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER2}\",\"transaction_id\":\"4200000002\",\"amount\":999,\"status\":\"success\"}"
assert_status 400 "成功回调金额不一致"
assert_reason INVALID_PAYMENT_PARAMETER "成功回调金额不一致"

http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER2}\",\"transaction_id\":\"4200000002\",\"amount\":500,\"status\":\"failed\"}"
assert_status 200 "失败回调"
assert_field status failed "失败流水状态"
http_call GET "/v1/orders/${ORDER2}"
assert_field status pending_payment "失败回调后订单仍待支付"

http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER2}\",\"transaction_id\":\"4200000003\",\"amount\":500,\"status\":\"success\"}"
assert_status 200 "后续成功回调"
assert_field status success "后续成功流水状态"
http_call GET "/v1/orders/${ORDER2}"
assert_field status paid "订单2最终状态"
pass "金额校验、失败回调与后续成功结算正常"

# 7. 已支付订单拒绝新交易号；参数校验
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER2}\",\"transaction_id\":\"4200000004\",\"amount\":500,\"status\":\"success\"}"
assert_status 400 "已支付订单新交易号"
assert_reason INVALID_PAYMENT_STATUS "已支付订单新交易号"

http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER1}\",\"amount\":100,\"status\":\"success\"}"
assert_status 400 "缺交易号"
assert_reason INVALID_PAYMENT_PARAMETER "缺交易号"
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER1}\",\"transaction_id\":\"tx-x\",\"amount\":100,\"status\":\"unknown\"}"
assert_status 400 "非法流水状态"
assert_reason INVALID_PAYMENT_PARAMETER "非法流水状态"
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER1}\",\"transaction_id\":\"tx-y\",\"amount\":-1,\"status\":\"success\"}"
assert_status 400 "负金额"
assert_reason INVALID_PAYMENT_PARAMETER "负金额"
http_call POST /v1/payments/notify '{"order_id":"01920000-0000-7000-8000-000000000099","transaction_id":"tx-z","amount":100,"status":"success"}'
assert_status 404 "订单不存在"
assert_reason ORDER_NOT_FOUND "订单不存在"
pass "订单状态与回调参数校验正常"

# 8. 列表、筛选与详情
http_call GET '/v1/payments?page_size=10'
assert_status 200 "流水列表"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("payments", [])))
PY
)"
[[ "$COUNT" == "3" ]] || fail "流水列表应返回 3 条，实际 ${COUNT}"
http_call GET '/v1/payments?filter=status%3D%22success%22'
assert_status 200 "按状态筛选"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("payments", [])))
PY
)"
[[ "$COUNT" == "2" ]] || fail "status=success 应返回 2 条，实际 ${COUNT}"
http_call GET "/v1/payments?filter=order_id%3D%22${ORDER2}%22"
assert_status 200 "按订单筛选"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("payments", [])))
PY
)"
[[ "$COUNT" == "2" ]] || fail "订单2应有 2 条流水，实际 ${COUNT}"
http_call GET "/v1/payments/${PAY1}"
assert_status 200 "流水详情"
assert_field id "$PAY1" "详情 ID"
http_call GET "/v1/payments/not-a-uuid"
assert_status 400 "非法流水 ID"
assert_reason INVALID_PAYMENT_ID "非法流水 ID"
http_call GET "/v1/payments/01920000-0000-7000-8000-000000000099"
assert_status 404 "流水不存在"
assert_reason PAYMENT_NOT_FOUND "流水不存在"
pass "流水列表/筛选/详情/错误码正常"

# 9. 数据库结构、索引、CHECK 与落库校验
python3 - "$DB_FILE" "$PAY1" <<'PY' || fail "数据库结构与数据校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
pay_id = sys.argv[2]
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "payments" in tables
index_sql = {r[0]: r[1] for r in con.execute("select name, sql from sqlite_master where type='index'")}
assert "uq_payments_transaction" in index_sql and "UNIQUE" in index_sql["uq_payments_transaction"].upper()
assert "uq_payments_refund_id" in index_sql
assert "UNIQUE" in index_sql["uq_payments_refund_id"].upper() and "WHERE" in index_sql["uq_payments_refund_id"].upper()
assert "idx_payments_order" in index_sql
pay_sql = con.execute("select sql from sqlite_master where name='payments'").fetchone()[0]
assert "amount >= 0" in pay_sql, pay_sql

rows = con.execute("select id, order_id, type, prepay_id, transaction_id, refund_id, amount, status, raw_callback, notified_at from payments").fetchall()
assert len(rows) == 3, len(rows)
tx = [r[4] for r in rows]
assert sorted(tx) == ["4200000001", "4200000002", "4200000003"], tx
assert len(set(tx)) == 3
for r in rows:
    assert r[2] == "pay" and r[5] is None and r[9] is not None
p1 = next(r for r in rows if r[0] == pay_id)
assert p1[4] == "4200000001" and p1[7] == "success"
assert "trade_state" in p1[8] and "SUCCESS" in p1[8]

order_status = dict(con.execute("select id, status from orders").fetchall())
assert sorted(order_status.values()) == ["paid", "paid"], order_status
reg = con.execute("select status, confirmed_at from registrations").fetchone()
assert reg[0] == "active" and reg[1] is not None, reg
PY
pass "数据库表结构、索引、CHECK 与联动落库校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
