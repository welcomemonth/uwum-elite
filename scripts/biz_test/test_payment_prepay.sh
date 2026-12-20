#!/usr/bin/env bash
# 微信支付 JSAPI 预下单与按订单查单流程测试脚本（mock 网关）
# 覆盖：真实预下单入口（mock 网关）、pay_params camelCase、prepay_id 持久化复用、
#       request_id 幂等、订单 expire_at 作为 time_expire、订单过期校验（先查单未支付才取消）、
#       金额/状态/openid 校验、按订单查单兜底、后台模拟支付回调保留、审计与数据库落库校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18113}"
GRPC_PORT="${GRPC_PORT:-19113}"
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
value = data
for key in sys.argv[2].split("."):
    if not isinstance(value, dict) or key not in value:
        sys.exit(1)
    value = value[key]
if value is None:
    sys.exit(1)
if isinstance(value, bool):
    print("true" if value else "false")
elif isinstance(value, (dict, list)):
    print(json.dumps(value, ensure_ascii=False))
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

set_order_expire() {
  local order_id="$1" delta_minutes="$2"
  python3 - "$DB_FILE" "$order_id" "$delta_minutes" <<'PY'
import datetime, sqlite3, sys
db, order_id, delta = sys.argv[1], sys.argv[2], int(sys.argv[3])
con = sqlite3.connect(db)
t = datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(minutes=delta)
# 与 Go time.Time.String() 保持一致
s = t.strftime("%Y-%m-%d %H:%M:%S.%f") + "000 +0000 UTC"
con.execute("update orders set expire_at = ? where id = ?", (s, order_id))
con.commit()
PY
}

# 1. 启动服务（微信支付 mock 网关；微信登录 mock 用于准备 openid）
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_PAY_MOCK=1 WECHAT_AUTH_MOCK=1 WECHAT_MP_APPID=wxmockapp "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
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
pass "服务启动成功 (${BASE})，WECHAT_PAY_MOCK=1"

# 2. 鉴权与管理员登录
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call POST /v1/payments/prepay '{"order_id":"01920000-0000-7000-8000-000000000099"}' 0
assert_status 401 "未登录预下单"
http_call GET /v1/payments/orders/01920000-0000-7000-8000-000000000099 "" 0
assert_status 401 "未登录查单"
pass "管理员登录与未登录拦截正常"

# 3. 准备微信用户（openid）与待支付订单
http_call POST /v1/auth/wx-login '{"code":"mock:openid-prepay-1:union-prepay-1:1","nickname":"支付用户"}' 0
assert_status 200 "小程序用户登录"
USER_ID="$(json_field user.id)"
[[ -n "$USER_ID" ]] || fail "应取得用户 ID"

http_call POST /v1/orders "{\"user_id\":\"${USER_ID}\",\"items\":[{\"item_type\":\"add_on\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建订单 A"
ORDER_A="$(json_field id)"
ORDER_A_NO="$(json_field orderNo)"
# 设置 15 分钟有效期，验证 time_expire 取订单 expire_at
set_order_expire "$ORDER_A" 15
pass "测试用户与订单 A 准备完成 (${ORDER_A})"

# 4. 首次预下单：持久化 prepay_id、pay_params camelCase、time_expire
http_call POST /v1/payments/prepay "{\"order_id\":\"${ORDER_A}\",\"request_id\":\"prepay-req-1\"}"
assert_status 200 "首次预下单"
assert_field orderId "$ORDER_A" "预下单 orderId"
assert_field orderNo "$ORDER_A_NO" "预下单 orderNo"
assert_field reused false "首次预下单 reused"
[[ "$(json_field timeExpire)" != "" ]] || fail "应返回订单 timeExpire"
PREPAY_A="$(json_field prepayId)"
[[ "$PREPAY_A" == mock-prepay-* ]] || fail "mock 模式下 prepay_id 应以 mock-prepay- 开头，实际=${PREPAY_A}"

python3 - "$BODY_FILE" "$PREPAY_A" <<'PY' || fail "pay_params camelCase 校验失败"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
prepay_id = sys.argv[2]
pp = d.get("payParams")
assert isinstance(pp, dict), pp
required = {"timeStamp", "nonceStr", "package", "signType", "paySign", "appId"}
missing = required - set(pp)
assert not missing, (missing, pp)
assert all("_" not in k for k in pp), pp
assert pp["package"] == "prepay_id=" + prepay_id, pp
assert pp["signType"] == "RSA", pp
assert pp["paySign"] == "MOCK-SIGN", pp
assert pp["appId"], pp
assert pp["timeStamp"] and pp["nonceStr"], pp
PY

python3 - "$DB_FILE" "$ORDER_A" "$PREPAY_A" <<'PY' || fail "prepay_id 持久化/审计校验失败"
import sqlite3, sys
db, order_id, prepay_id = sys.argv[1], sys.argv[2], sys.argv[3]
con = sqlite3.connect(db)
row = con.execute("select prepay_id from orders where id = ?", (order_id,)).fetchone()
assert row and row[0] == prepay_id, row
logs = con.execute("select target_type, target_id, detail from admin_logs where action = 'admin.payment.prepay'").fetchall()
assert len(logs) == 1, logs
assert logs[0][0] == "order" and logs[0][1] == order_id, logs[0]
assert prepay_id in (logs[0][2] or ""), logs[0]
PY
pass "首次预下单成功，prepay_id 持久化且 pay_params 为 camelCase"

# 5. request_id 幂等：相同请求重复调用返回相同 prepay_id、不重复下单、不重复审计
http_call POST /v1/payments/prepay "{\"order_id\":\"${ORDER_A}\",\"request_id\":\"prepay-req-1\"}"
assert_status 200 "重复预下单"
assert_field prepayId "$PREPAY_A" "幂等返回同一 prepay_id"
assert_field reused true "重复预下单 reused"
assert_field orderNo "$ORDER_A_NO" "幂等返回同一 order_no"
python3 - "$BODY_FILE" "$PREPAY_A" <<'PY' || fail "复用 pay_params 校验失败"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
pp = d.get("payParams") or {}
assert pp.get("package") == "prepay_id=" + sys.argv[2], pp
assert all("_" not in k for k in pp), pp
PY
python3 - "$DB_FILE" "$ORDER_A" <<'PY' || fail "幂等复用不应重复写审计"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
n = con.execute("select count(*) from admin_logs where action = 'admin.payment.prepay' and target_id = ?", (sys.argv[2],)).fetchone()[0]
assert n == 1, n
PY
pass "request_id 幂等与 prepay_id 复用正常"

# 6. 按订单查单兜底（mock 网关未支付返回 NOTPAY）
http_call GET "/v1/payments/orders/${ORDER_A}"
assert_status 200 "按订单查单"
assert_field orderId "$ORDER_A" "查单 orderId"
assert_field orderNo "$ORDER_A_NO" "查单 orderNo"
assert_field orderStatus pending_payment "查单本地订单状态"
assert_field tradeState NOTPAY "查单微信交易状态"
assert_field wechatPaid false "查单 wechatPaid"
assert_field localPaid false "查单 localPaid"
pass "按订单查单接口返回微信交易状态正常"

# 7. 报名单关联用户的 openid 回退
SEASON_ID="01920000-0000-7000-8000-00000000eeff"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 预下单测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"
http_call POST /v1/players '{"player":{"name":"预下单选手"},"id_card":"110101201501013131"}'
assert_status 200 "创建选手"
PLAYER_ID="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_ID}\",\"user_id\":\"${USER_ID}\"}"
assert_status 200 "创建报名单（带用户）"
REG_ID="$(json_field id)"
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${REG_ID}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建报名订单（无 order.user_id）"
ORDER_R="$(json_field id)"
http_call POST /v1/payments/prepay "{\"order_id\":\"${ORDER_R}\"}"
assert_status 200 "报名订单预下单（回退报名单用户 openid）"
[[ "$(json_field prepayId)" == mock-prepay-* ]] || fail "报名订单应返回 mock prepay_id"
pass "订单/报名单用户 openid 解析正常"

# 8. 状态校验：已支付 / 已取消拒绝预下单
http_call POST /v1/orders "{\"user_id\":\"${USER_ID}\",\"items\":[{\"item_type\":\"add_on\",\"name_snapshot\":\"已支付订单\",\"unit_price\":1000,\"quantity\":1}]}"
assert_status 200 "创建订单 B"
ORDER_B="$(json_field id)"
http_call POST "/v1/orders/${ORDER_B}/pay" '{}'
assert_status 200 "确认订单 B 支付"
http_call POST /v1/payments/prepay "{\"order_id\":\"${ORDER_B}\"}"
assert_status 400 "已支付订单预下单"
assert_reason INVALID_PAYMENT_STATUS "已支付订单预下单"

http_call POST /v1/orders "{\"user_id\":\"${USER_ID}\",\"items\":[{\"item_type\":\"add_on\",\"name_snapshot\":\"已取消订单\",\"unit_price\":1000,\"quantity\":1}]}"
assert_status 200 "创建订单 C"
ORDER_C="$(json_field id)"
http_call POST "/v1/orders/${ORDER_C}/cancel" '{"cancel_reason":"user_cancel"}'
assert_status 200 "取消订单 C"
http_call POST /v1/payments/prepay "{\"order_id\":\"${ORDER_C}\"}"
assert_status 400 "已取消订单预下单"
assert_reason INVALID_PAYMENT_STATUS "已取消订单预下单"
pass "已支付/已取消订单拒绝预下单"

# 9. 订单过期校验：mock 查单未支付 -> 系统取消并返回 PAYMENT_ORDER_EXPIRED
http_call POST /v1/orders "{\"user_id\":\"${USER_ID}\",\"items\":[{\"item_type\":\"add_on\",\"name_snapshot\":\"过期订单\",\"unit_price\":500,\"quantity\":1}]}"
assert_status 200 "创建订单 D"
ORDER_D="$(json_field id)"
set_order_expire "$ORDER_D" -5
http_call POST /v1/payments/prepay "{\"order_id\":\"${ORDER_D}\"}"
assert_status 409 "过期订单预下单"
assert_reason PAYMENT_ORDER_EXPIRED "过期订单预下单"
http_call GET "/v1/orders/${ORDER_D}"
assert_status 200 "查询过期订单"
assert_field status canceled "过期订单状态"
assert_field cancelReason system "过期订单取消原因"
http_call POST /v1/payments/prepay "{\"order_id\":\"${ORDER_D}\"}"
assert_status 400 "已取消的过期订单再次预下单"
assert_reason INVALID_PAYMENT_STATUS "已取消的过期订单再次预下单"
pass "订单过期校验与系统取消正常"

# 9.1 报名订单过期：系统取消订单时同步取消待支付报名单并释放名额
taken_value() {
  python3 - "$DB_FILE" "$1" <<'PY_DATA'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
row = con.execute("select taken from event_groups where id = ?", (sys.argv[2],)).fetchone()
print(row[0] if row else "")
PY_DATA
}
TAKEN_BEFORE="$(taken_value "$GROUP_ID")"
http_call POST /v1/players '{"player":{"name":"过期报名选手"},"id_card":"110101201501013132"}'
assert_status 200 "创建过期报名选手"
PLAYER_EXP="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_EXP}\",\"user_id\":\"${USER_ID}\"}"
assert_status 200 "创建过期报名单"
REG_EXP="$(json_field id)"
TAKEN_AFTER_REG="$(taken_value "$GROUP_ID")"
[[ "$TAKEN_AFTER_REG" == "$((TAKEN_BEFORE + 1))" ]] || fail "创建报名后名额应 +1: before=${TAKEN_BEFORE} after=${TAKEN_AFTER_REG}"
http_call POST /v1/orders "{\"user_id\":\"${USER_ID}\",\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${REG_EXP}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建过期报名订单"
ORDER_EXP="$(json_field id)"
set_order_expire "$ORDER_EXP" -5
http_call POST /v1/payments/prepay "{\"order_id\":\"${ORDER_EXP}\"}"
assert_status 409 "过期报名订单预下单"
assert_reason PAYMENT_ORDER_EXPIRED "过期报名订单预下单"
http_call GET "/v1/orders/${ORDER_EXP}"
assert_status 200 "查询过期报名订单"
assert_field status canceled "过期报名订单状态"
http_call GET "/v1/registrations/${REG_EXP}"
assert_status 200 "查询过期报名单"
assert_field status canceled "过期报名单状态"
TAKEN_FINAL="$(taken_value "$GROUP_ID")"
[[ "$TAKEN_FINAL" == "$TAKEN_BEFORE" ]] || fail "过期取消报名后名额应释放回原值: before=${TAKEN_BEFORE} final=${TAKEN_FINAL}"
http_call GET "/v1/admin-logs?action=admin.order.cancel&target_id=${ORDER_EXP}"
assert_status 200 "查询过期订单取消审计"
python3 - "$BODY_FILE" "$ORDER_EXP" "$REG_EXP" <<'PY_DATA' || fail "过期订单取消审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
log = logs[0]
assert log["action"] == "admin.order.cancel" and log["targetId"] == sys.argv[2], log
detail = json.loads(log.get("detail") or "{}")
after = detail.get("after") or {}
assert after.get("cancel_reason") == "system", detail
assert after.get("canceled_registration_ids") == [sys.argv[3]], detail
PY_DATA
pass "过期报名订单取消同步取消报名单、释放名额并写审计正常"

# 10. 金额 / openid / 订单号校验
http_call POST /v1/orders "{\"user_id\":\"${USER_ID}\",\"items\":[{\"item_type\":\"add_on\",\"name_snapshot\":\"金额校验\",\"unit_price\":422,\"quantity\":1}]}"
assert_status 200 "创建订单 E（金额 422 触发 mock 网关失败）"
ORDER_E="$(json_field id)"
http_call POST /v1/payments/prepay "{\"order_id\":\"${ORDER_E}\"}"
assert_status 503 "网关金额校验失败"
assert_reason PAYMENT_GATEWAY_FAILED "网关金额校验失败"
python3 - "$DB_FILE" "$ORDER_E" <<'PY' || fail "网关失败不应持久化 prepay_id"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
row = con.execute("select prepay_id from orders where id = ?", (sys.argv[2],)).fetchone()
assert row and row[0] is None, row
PY

http_call POST /v1/orders '{"items":[{"item_type":"add_on","name_snapshot":"无用户订单","unit_price":500,"quantity":1}]}'
assert_status 200 "创建无用户订单 F"
ORDER_F="$(json_field id)"
http_call POST /v1/payments/prepay "{\"order_id\":\"${ORDER_F}\"}"
assert_status 400 "缺少 openid 预下单"
assert_reason PAYMENT_OPENID_MISSING "缺少 openid 预下单"

http_call POST /v1/payments/prepay '{"order_id":"not-a-uuid"}'
assert_status 400 "非法订单 ID 预下单"
assert_reason INVALID_ORDER_ID "非法订单 ID 预下单"
http_call POST /v1/payments/prepay '{"order_id":"01920000-0000-7000-8000-000000000099"}'
assert_status 404 "订单不存在预下单"
assert_reason ORDER_NOT_FOUND "订单不存在预下单"

http_call GET /v1/payments/orders/not-a-uuid
assert_status 400 "非法订单 ID 查单"
assert_reason INVALID_ORDER_ID "非法订单 ID 查单"
http_call GET /v1/payments/orders/01920000-0000-7000-8000-000000000099
assert_status 404 "订单不存在查单"
assert_reason ORDER_NOT_FOUND "订单不存在查单"
pass "金额、openid 与订单号校验正常"

# 11. 保留后台模拟支付回调入口：入账后订单已支付、再次预下单拒绝、查单返回本地已支付
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER_A}\",\"transaction_id\":\"420000013001\",\"amount\":98000,\"status\":\"success\",\"prepay_id\":\"${PREPAY_A}\",\"raw_callback\":\"{\\\"trade_state\\\":\\\"SUCCESS\\\"}\"}"
assert_status 200 "后台模拟支付回调"
assert_field status success "模拟支付流水状态"
http_call GET "/v1/orders/${ORDER_A}"
assert_status 200 "查询订单 A"
assert_field status paid "订单 A 已支付"
http_call POST /v1/payments/prepay "{\"order_id\":\"${ORDER_A}\"}"
assert_status 400 "已支付订单 A 再次预下单"
assert_reason INVALID_PAYMENT_STATUS "已支付订单 A 再次预下单"
http_call GET "/v1/payments/orders/${ORDER_A}"
assert_status 200 "已支付订单查单"
assert_field orderStatus paid "查单本地已支付状态"
assert_field localPaid true "查单 localPaid=true"
pass "后台模拟支付入口保留且与真实预下单入口隔离正常"

# 12. 数据库结构、索引与落库校验
python3 - "$DB_FILE" "$ORDER_A" "$PREPAY_A" "$ORDER_R" <<'PY' || fail "数据库结构与落库校验失败"
import sqlite3, sys
db, order_a, prepay_a, order_r = sys.argv[1:5]
con = sqlite3.connect(db)
order_cols = [r[1] for r in con.execute("pragma table_info(orders)")]
assert "prepay_id" in order_cols, order_cols
row = con.execute("select prepay_id from orders where id = ?", (order_a,)).fetchone()
assert row and row[0] == prepay_a, row
row_r = con.execute("select prepay_id, status from orders where id = ?", (order_r,)).fetchone()
assert row_r and row_r[0] and row_r[0].startswith("mock-prepay-") and row_r[1] == "pending_payment", row_r
# prepay 审计只记一次首写 + 模拟支付回调审计存在
logs = con.execute("select action, target_type, target_id from admin_logs where action in ('admin.payment.prepay', 'admin.payment.notify')").fetchall()
prepay_logs = [r for r in logs if r[0] == "admin.payment.prepay" and r[2] == order_a]
assert len(prepay_logs) == 1, prepay_logs
notify_logs = [r for r in logs if r[0] == "admin.payment.notify"]
assert len(notify_logs) == 1, notify_logs
PY
pass "数据库表结构、prepay_id 落库与审计校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
