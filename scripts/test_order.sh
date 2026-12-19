#!/usr/bin/env bash
# 订单（orders + order_items）业务流程测试脚本
# 覆盖：创建订单（明细金额/总额计算）-> 幂等键 -> 唯一约束 -> 参数校验 ->
#       支付/取消状态流转（幂等）-> 列表筛选/详情 -> 鉴权与数据库约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18085}"
GRPC_PORT="${GRPC_PORT:-19085}"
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
  if curl -s -o /dev/null "${BASE}/v1/orders"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/orders" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 登录与鉴权
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/orders "" 0
assert_status 401 "未登录访问"
pass "管理员登录与未登录拦截正常"

# 3. 创建多明细订单：金额由服务端计算
REF_ADDON="01920000-0000-7000-8000-000000000101"
REF_REG="01920000-0000-7000-8000-000000000102"
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"add_on\",\"ref_id\":\"${REF_ADDON}\",\"name_snapshot\":\" 赛事摄影 \",\"unit_price\":29900,\"quantity\":2},{\"item_type\":\"registration_fee\",\"ref_id\":\"${REF_REG}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建订单1"
ORDER1="$(json_field id)"
ORDER1_NO="$(json_field orderNo)"
ORDER1_NO="$ORDER1_NO" python3 - "$BODY_FILE" <<'PY' || fail "订单1响应结构不符合预期"
import json, os, re, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert re.fullmatch(r"\d{22}", os.environ["ORDER1_NO"]), d.get("orderNo")
assert d["status"] == "pending_payment"
assert d["source"] == "manual"
assert int(d["amount"]) == 157800, d["amount"]
assert d["createdByAdminId"], d.get("createdByAdminId")
assert d["userId"] == ""
items = d["items"]
assert len(items) == 2, items
assert items[0]["itemType"] == "add_on" and items[0]["nameSnapshot"] == "赛事摄影"
assert int(items[0]["amount"]) == 59800
assert int(items[0]["unitPrice"]) == 29900
assert items[0]["orderId"] == d["id"] and items[0]["id"]
assert items[1]["itemType"] == "registration_fee" and int(items[1]["amount"]) == 98000
PY
pass "创建订单 ${ORDER1}（明细金额与总额计算正常）"

# 4. 幂等键：同用户同 request_id 返回已有订单；不同用户可复用
USER1="01920000-0000-7000-8000-000000000201"
USER2="01920000-0000-7000-8000-000000000202"
ORDER2_BODY="{\"user_id\":\"${USER1}\",\"request_id\":\"req-001\",\"items\":[{\"item_type\":\"add_on\",\"name_snapshot\":\"选手化妆\",\"unit_price\":1000,\"quantity\":1}]}"
http_call POST /v1/orders "$ORDER2_BODY"
assert_status 200 "创建订单2"
ORDER2="$(json_field id)"
ORDER2_NO="$(json_field orderNo)"
assert_field status pending_payment "订单2状态"
http_call POST /v1/orders "$ORDER2_BODY"
assert_status 200 "幂等重复提交"
assert_field id "$ORDER2" "幂等返回同一订单"
assert_field orderNo "$ORDER2_NO" "幂等返回同一订单号"
http_call POST /v1/orders "{\"user_id\":\"${USER2}\",\"request_id\":\"req-001\",\"items\":[{\"item_type\":\"add_on\",\"name_snapshot\":\"证书邮寄\",\"unit_price\":500,\"quantity\":1}]}"
assert_status 200 "不同用户相同幂等键"
ORDER3="$(json_field id)"
[[ "$ORDER3" != "$ORDER2" ]] || fail "不同用户相同幂等键应创建新订单"
pass "订单幂等键正常"

# 5. 唯一约束与参数校验
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"add_on\",\"ref_id\":\"${REF_ADDON}\",\"name_snapshot\":\"甲\",\"unit_price\":100,\"quantity\":1},{\"item_type\":\"add_on\",\"ref_id\":\"${REF_ADDON}\",\"name_snapshot\":\"乙\",\"unit_price\":100,\"quantity\":1}]}"
assert_status 409 "同明细 ref 重复"
assert_reason ORDER_ITEM_DUPLICATE "同明细 ref 重复"

http_call POST /v1/orders '{"items":[]}'
assert_status 400 "无明细"
assert_reason INVALID_ORDER_PARAMETER "无明细"
http_call POST /v1/orders '{"items":[{"item_type":"add_on","name_snapshot":"x","unit_price":-1,"quantity":1}]}'
assert_status 400 "负单价"
assert_reason INVALID_ORDER_PARAMETER "负单价"
http_call POST /v1/orders '{"items":[{"item_type":"add_on","name_snapshot":"x","unit_price":100,"quantity":0}]}'
assert_status 400 "数量为 0"
assert_reason INVALID_ORDER_PARAMETER "数量为 0"
http_call POST /v1/orders '{"items":[{"item_type":"other","name_snapshot":"x","unit_price":100,"quantity":1}]}'
assert_status 400 "非法明细类型"
assert_reason INVALID_ORDER_PARAMETER "非法明细类型"
http_call POST /v1/orders '{"request_id":"req-no-user","items":[{"item_type":"add_on","name_snapshot":"x","unit_price":100,"quantity":1}]}'
assert_status 400 "有幂等键无用户"
assert_reason INVALID_ORDER_PARAMETER "有幂等键无用户"
pass "订单唯一约束与参数校验正常"

# 6. 支付确认与状态限制
http_call POST "/v1/orders/${ORDER1}/pay" '{}'
assert_status 200 "支付订单1"
assert_field status paid "支付后状态"
[[ "$(json_field paidAt)" != "" ]] || fail "支付后应有 paid_at"
http_call POST "/v1/orders/${ORDER1}/pay" '{}'
assert_status 400 "重复支付"
assert_reason INVALID_ORDER_STATUS "重复支付"
http_call POST "/v1/orders/${ORDER1}/cancel" '{"cancel_reason":"user_cancel"}'
assert_status 400 "已支付订单取消"
assert_reason INVALID_ORDER_STATUS "已支付订单取消"
pass "订单支付与状态校验正常"

# 7. 取消订单（原因校验、幂等保留首次原因）
http_call POST "/v1/orders/${ORDER2}/cancel" '{"cancel_reason":"bad"}'
assert_status 400 "非法取消原因"
assert_reason INVALID_ORDER_PARAMETER "非法取消原因"
http_call POST "/v1/orders/${ORDER2}/cancel" '{"cancel_reason":"user_cancel"}'
assert_status 200 "取消订单2"
assert_field status canceled "取消后状态"
assert_field cancelReason user_cancel "取消原因"
[[ "$(json_field canceledAt)" != "" ]] || fail "取消后应有 canceled_at"
http_call POST "/v1/orders/${ORDER2}/cancel" '{"cancel_reason":"system"}'
assert_status 200 "重复取消幂等"
assert_field status canceled "重复取消状态"
assert_field cancelReason user_cancel "重复取消保留首次原因"
http_call POST "/v1/orders/${ORDER2}/pay" '{}'
assert_status 400 "已取消订单支付"
assert_reason INVALID_ORDER_STATUS "已取消订单支付"
http_call POST /v1/orders '{"items":[{"item_type":"add_on","name_snapshot":"x","unit_price":100,"quantity":1}]}'
assert_status 200 "创建订单4"
ORDER4="$(json_field id)"
http_call POST "/v1/orders/${ORDER4}/cancel" '{"cancel_reason":"system"}'
assert_status 200 "系统取消订单4"
assert_field cancelReason system "系统取消原因"
pass "订单取消与幂等正常"

# 8. 详情、列表与筛选
http_call GET "/v1/orders/${ORDER1}"
assert_status 200 "订单详情"
assert_field id "$ORDER1" "详情 ID"
ITEMS_COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("items", [])))
PY
)"
[[ "$ITEMS_COUNT" == "2" ]] || fail "订单1详情应含 2 条明细，实际 ${ITEMS_COUNT}"
http_call GET "/v1/orders/not-a-uuid"
assert_status 400 "非法订单 ID"
assert_reason INVALID_ORDER_ID "非法订单 ID"
http_call GET "/v1/orders/01920000-0000-7000-8000-000000000099"
assert_status 404 "订单不存在"
assert_reason ORDER_NOT_FOUND "订单不存在"
http_call GET '/v1/orders?page_size=10'
assert_status 200 "订单列表"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("orders", [])))
PY
)"
[[ "$COUNT" == "4" ]] || fail "订单列表应返回 4 条，实际 ${COUNT}"
http_call GET '/v1/orders?filter=status%3D%22paid%22'
assert_status 200 "按状态筛选"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("orders", [])))
PY
)"
[[ "$COUNT" == "1" ]] || fail "status=paid 应返回 1 条，实际 ${COUNT}"
pass "订单详情/列表/筛选/错误码正常"

# 9. 数据库结构、部分唯一索引、CHECK 与落库校验
python3 - "$DB_FILE" <<'PY' || fail "数据库结构与数据校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "orders" in tables and "order_items" in tables
index_sql = {r[0]: r[1] for r in con.execute("select name, sql from sqlite_master where type='index'")}
for name in ("uq_orders_order_no", "uq_orders_request", "uq_order_items_ref"):
    assert name in index_sql, f"缺少索引 {name}"
for name in ("uq_orders_request", "uq_order_items_ref"):
    sql = index_sql[name]
    assert "UNIQUE" in sql.upper() and "WHERE" in sql.upper(), sql
for name in ("idx_orders_user", "idx_orders_status", "idx_orders_status_expire", "idx_order_items_order", "idx_order_items_item_ref"):
    assert name in index_sql, f"缺少索引 {name}"

# order_items 只有 created_at，没有 updated_at
item_cols = [r[1] for r in con.execute("pragma table_info(order_items)")]
assert "created_at" in item_cols and "updated_at" not in item_cols, item_cols
assert "id" in item_cols and "order_id" in item_cols and "item_type" in item_cols and "ref_id" in item_cols

orders_sql = con.execute("select sql from sqlite_master where name='orders'").fetchone()[0]
items_sql = con.execute("select sql from sqlite_master where name='order_items'").fetchone()[0]
assert "amount >= 0" in orders_sql, orders_sql
assert "unit_price >= 0" in items_sql and "quantity > 0" in items_sql and "amount >= 0" in items_sql, items_sql

orders = con.execute("select id, order_no, user_id, source, status, amount, request_id, paid_at, canceled_at, cancel_reason, created_by_admin_id from orders").fetchall()
assert len(orders) == 4, len(orders)
by_status = {}
for o in orders:
    by_status.setdefault(o[4], []).append(o)
    assert o[5] >= 0 and o[1] and len(o[1]) == 22 and o[1].isdigit()
    # 订单金额 = 明细金额之和
    s = con.execute("select coalesce(sum(amount), 0) from order_items where order_id = ?", (o[0],)).fetchone()[0]
    assert s == o[5], (o[0], s, o[5])
paid = by_status["paid"][0]
assert paid[7] is not None and paid[8] is None and paid[10]
canceled = by_status["canceled"]
reasons = sorted(o[9] for o in canceled)
assert reasons == ["system", "user_cancel"], reasons
for o in canceled:
    assert o[8] is not None
items_count = con.execute("select count(*) from order_items").fetchone()[0]
assert items_count == 5, items_count
PY
pass "数据库表结构、部分唯一索引、CHECK 与落库数据校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
