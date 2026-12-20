#!/usr/bin/env bash
# 退款工单（refund_tickets）业务流程测试脚本
# 覆盖：登记工单（金额/原因/唯一进行中工单）-> 同意退款（金额调整原因）->
#       退款失败重试 -> 退款成功完成（订单 refunded、报名 withdrawn、名额释放、退款流水）->
#       驳回退款 -> 状态限制 -> 列表/详情/鉴权/数据库校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18087}"
GRPC_PORT="${GRPC_PORT:-19087}"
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

# 创建已支付报名订单：$1=player name $2=id_card $3=tx_id；输出 "ORDER_ID REG_ID"
make_paid_registration_order() {
  local name="$1" idcard="$2" txid="$3"
  http_call POST /v1/players "{\"player\":{\"name\":\"${name}\"},\"id_card\":\"${idcard}\"}"
  assert_status 200 "创建选手 ${name}"
  local pid
  pid="$(json_field id)"
  http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${pid}\"}"
  assert_status 200 "创建报名单 ${name}"
  local reg
  reg="$(json_field id)"
  http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${reg}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
  assert_status 200 "创建订单 ${name}"
  local oid
  oid="$(json_field id)"
  http_call POST /v1/payments/notify "{\"order_id\":\"${oid}\",\"transaction_id\":\"${txid}\",\"amount\":98000,\"status\":\"success\"}"
  assert_status 200 "支付订单 ${name}"
  echo "${oid} ${reg}"
}

# 1. 启动服务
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

# 2. 登录与鉴权
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/refund-tickets "" 0
assert_status 401 "未登录访问"
pass "管理员登录与未登录拦截正常"

# 3. 基础数据：赛事、组别、已支付报名订单（甲）
SEASON_ID="01920000-0000-7000-8000-000000001100"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 退款测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"

read -r ORDER1 REG1 <<< "$(make_paid_registration_order 选手甲 110101201501014001 420000004001)"
pass "基础数据准备完成（订单 ${ORDER1} 已支付）"

# 4. 登记退款工单
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER1}\",\"reason\":\" 孩子伤病需退赛 \",\"applicant\":\"客服代录\"}"
assert_status 200 "登记退款工单"
TICKET1="$(json_field id)"
TICKET1_NO="$(json_field ticketNo)"
assert_field status pending "工单初始状态"
assert_field amount 98000 "默认申请金额=实付金额"
assert_field reason 孩子伤病需退赛 "原因去空白"
[[ "$TICKET1_NO" =~ ^TK[0-9]{20}$ ]] || fail "ticket_no 应为 TK+20 位数字，实际=${TICKET1_NO}"
[[ "$(json_field createdByAdminId)" != "" ]] || fail "应记录 created_by_admin_id"
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER1}\",\"reason\":\"重复申请\"}"
assert_status 409 "同订单重复进行中工单"
assert_reason REFUND_TICKET_ALREADY_EXISTS "同订单重复进行中工单"
pass "退款工单登记与唯一性校验正常"

# 5. 参数与订单状态校验
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER1}\",\"reason\":\"\"}"
assert_status 400 "空原因"
assert_reason INVALID_REFUND_TICKET_PARAMETER "空原因"
LONG_REASON="$(python3 -c 'print("长"*501)')"
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER1}\",\"reason\":\"${LONG_REASON}\"}"
assert_status 400 "原因超长"
assert_reason INVALID_REFUND_TICKET_PARAMETER "原因超长"
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER1}\",\"reason\":\"退赛\",\"amount\":98001}"
assert_status 400 "申请金额超实付"
assert_reason INVALID_REFUND_TICKET_PARAMETER "申请金额超实付"
http_call POST /v1/refund-tickets '{"order_id":"01920000-0000-7000-8000-000000000099","reason":"退赛"}'
assert_status 404 "订单不存在"
assert_reason ORDER_NOT_FOUND "订单不存在"

http_call POST /v1/orders '{"items":[{"item_type":"add_on","name_snapshot":"增值","unit_price":100,"quantity":1}]}'
assert_status 200 "创建待支付订单"
UNPAID_ORDER="$(json_field id)"
http_call POST /v1/refund-tickets "{\"order_id\":\"${UNPAID_ORDER}\",\"reason\":\"退赛\"}"
assert_status 400 "订单未支付不可退"
assert_reason INVALID_REFUND_TICKET_STATUS "订单未支付不可退"
pass "退款工单参数与订单状态校验正常"

# 6. 同意退款（调整金额需填调整原因）
http_call POST "/v1/refund-tickets/${TICKET1}/approve" '{"amount":49000}'
assert_status 400 "调整金额未填原因"
assert_reason INVALID_REFUND_TICKET_PARAMETER "调整金额未填原因"
http_call POST "/v1/refund-tickets/${TICKET1}/approve" '{"amount":49000,"adjust_reason":"伤病凭诊断证明半退"}'
assert_status 200 "同意退款（调价）"
assert_field status approved "同意后工单状态"
assert_field amount 49000 "同意金额"
REFUND1="$(json_field refundId)"
[[ "$REFUND1" == mock-refund-* ]] || fail "同意退款应持久化 mock 微信退款单号，实际=${REFUND1}"
[[ "$(json_field handlerId)" != "" ]] || fail "同意后应记录 handler_id"
[[ "$(json_field handledAt)" != "" ]] || fail "同意后应记录 handled_at"
http_call GET "/v1/orders/${ORDER1}"
assert_field status refunding "同意后退款中订单状态"
pass "同意退款与金额调整校验正常"

# 7. 退款失败重试 -> 退款成功完成
read -r ORDER3 REG3 <<< "$(make_paid_registration_order 选手乙 110101201501014002 420000004002)"
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER3}\",\"reason\":\"个人原因退赛\",\"applicant\":\"用户本人\"}"
assert_status 200 "登记工单乙"
TICKET3="$(json_field id)"
http_call POST "/v1/refund-tickets/${TICKET3}/approve" '{"amount":98000}'
assert_status 200 "同意退款乙"
REFUND3="$(json_field refundId)"
[[ "$REFUND3" == mock-refund-* ]] || fail "同意退款乙应持久化退款单号，实际=${REFUND3}"
http_call POST "/v1/refund-tickets/${TICKET3}/fail" '{"fail_reason":"微信退款接口失败"}'
assert_status 200 "模拟退款失败"
assert_field status refund_failed "退款失败状态"
http_call GET "/v1/orders/${ORDER3}"
assert_field status paid "退款失败后订单回退 paid"
http_call POST "/v1/refund-tickets/${TICKET3}/approve" '{"amount":98000}'
assert_status 200 "退款失败后重试同意"
assert_field status approved "重试后状态"
assert_field refundId "$REFUND3" "重试复用同一退款单号"
http_call POST "/v1/refund-tickets/${TICKET3}/complete" "{\"refund_id\":\"${REFUND3}\"}"
assert_status 200 "退款成功完成"
assert_field status refunded "完成后退款工单状态"
http_call GET "/v1/orders/${ORDER3}"
assert_field status refunded "完成后退款订单状态"
http_call GET "/v1/registrations/${REG3}"
assert_field status withdrawn "退款成功后报名单状态"

# 完成工单甲的退款（调整金额 49000）
http_call POST "/v1/refund-tickets/${TICKET1}/complete" "{\"refund_id\":\"${REFUND1}\"}"
assert_status 200 "完成工单甲退款"
assert_field status refunded "工单甲最终状态"
http_call GET "/v1/orders/${ORDER1}"
assert_field status refunded "订单甲最终状态"
http_call GET "/v1/registrations/${REG1}"
assert_field status withdrawn "报名单甲最终状态"
pass "退款失败重试与退款完成联动正常"

# 8. 驳回退款
read -r ORDER4 REG4 <<< "$(make_paid_registration_order 选手丙 110101201501014003 420000004003)"
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER4}\",\"reason\":\"退赛\"}"
assert_status 200 "登记工单丙"
TICKET4="$(json_field id)"
http_call POST "/v1/refund-tickets/${TICKET4}/reject" '{"reject_reason":""}'
assert_status 400 "驳回原因为空"
assert_reason INVALID_REFUND_TICKET_PARAMETER "驳回原因为空"
http_call POST "/v1/refund-tickets/${TICKET4}/reject" '{"reject_reason":"已过退费期"}'
assert_status 200 "驳回退款"
assert_field status rejected "驳回状态"
assert_field rejectReason 已过退费期 "驳回原因"
[[ "$(json_field handlerId)" != "" ]] || fail "驳回应记录 handler_id"
http_call GET "/v1/orders/${ORDER4}"
assert_field status paid "驳回后订单保持 paid"
pass "驳回退款正常"

# 9. 状态限制与重复完成
http_call POST "/v1/refund-tickets/${TICKET4}/approve" '{"amount":98000}'
assert_status 400 "驳回后不可同意"
assert_reason INVALID_REFUND_TICKET_STATUS "驳回后不可同意"
http_call POST "/v1/refund-tickets/${TICKET1}/reject" '{"reject_reason":"再次驳回"}'
assert_status 400 "已退款不可驳回"
assert_reason INVALID_REFUND_TICKET_STATUS "已退款不可驳回"
http_call POST "/v1/refund-tickets/${TICKET1}/complete" '{"refund_id":"5000000003"}'
assert_status 400 "已退款不可重复完成"
assert_reason INVALID_REFUND_TICKET_STATUS "已退款不可重复完成"
pass "退款工单状态机限制正常"

# 10. 列表、筛选与详情
http_call GET '/v1/refund-tickets?page_size=10'
assert_status 200 "工单列表"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("refundTickets", [])))
PY
)"
[[ "$COUNT" == "3" ]] || fail "工单列表应返回 3 条，实际 ${COUNT}"
http_call GET '/v1/refund-tickets?filter=status%3D%22refunded%22'
assert_status 200 "按状态筛选"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("refundTickets", [])))
PY
)"
[[ "$COUNT" == "2" ]] || fail "status=refunded 应返回 2 条，实际 ${COUNT}"
http_call GET "/v1/refund-tickets/${TICKET1}"
assert_status 200 "工单详情"
assert_field id "$TICKET1" "详情 ID"
assert_field status refunded "详情状态"
http_call GET "/v1/refund-tickets/not-a-uuid"
assert_status 400 "非法工单 ID"
assert_reason INVALID_REFUND_TICKET_ID "非法工单 ID"
http_call GET "/v1/refund-tickets/01920000-0000-7000-8000-000000000099"
assert_status 404 "工单不存在"
assert_reason REFUND_TICKET_NOT_FOUND "工单不存在"
pass "退款工单列表/筛选/详情/错误码正常"

# 11. 数据库结构、索引、CHECK 与联动落库校验
python3 - "$DB_FILE" <<'PY' || fail "数据库结构与数据校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "refund_tickets" in tables
index_sql = {r[0]: r[1] for r in con.execute("select name, sql from sqlite_master where type='index'")}
for name in ("uq_refund_tickets_ticket_no", "uq_refund_tickets_refund_id", "idx_refund_tickets_order", "idx_refund_tickets_status"):
    assert name in index_sql, f"缺少索引 {name}"
sql = con.execute("select sql from sqlite_master where name='refund_tickets'").fetchone()[0]
assert "amount >= 0" in sql, sql

rows = con.execute("select id, ticket_no, order_id, reason, applicant, amount, status, handler_id, reject_reason, handled_at, created_by_admin_id, refund_id from refund_tickets").fetchall()
assert len(rows) == 3, len(rows)
assert len({r[1] for r in rows}) == 3
statuses = sorted(r[6] for r in rows)
assert statuses == ["refunded", "refunded", "rejected"], statuses
for r in rows:
    assert r[1].startswith("TK") and len(r[1]) == 22
    assert r[7] is not None and r[9] is not None and r[10] is not None
rejected = next(r for r in rows if r[6] == "rejected")
assert rejected[8] == "已过退费期"
amounts = sorted(r[5] for r in rows)
assert amounts == [49000, 98000, 98000], amounts
refunded_rows = [r for r in rows if r[6] == "refunded"]
assert all(r[11] and r[11].startswith("mock-refund-") for r in refunded_rows), refunded_rows
expected_refund_ids = sorted(r[11] for r in refunded_rows)

order_status = dict(con.execute("select id, status from orders").fetchall())
assert sorted(order_status.values()) == ["paid", "pending_payment", "refunded", "refunded"], sorted(order_status.values())
reg_statuses = sorted(r[0] for r in con.execute("select status from registrations").fetchall())
assert reg_statuses == ["active", "withdrawn", "withdrawn"], reg_statuses
taken = con.execute("select taken from event_groups").fetchone()[0]
assert taken == 1, taken

refund_pays = con.execute("select order_id, amount, status, refund_id from payments where type='refund'").fetchall()
assert len(refund_pays) == 2, refund_pays
assert sorted(int(r[1]) for r in refund_pays) == [49000, 98000]
assert sorted(r[3] for r in refund_pays) == expected_refund_ids
assert all(r[2] == "success" for r in refund_pays)
PY
pass "数据库表结构、索引、CHECK 与退款联动落库校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
