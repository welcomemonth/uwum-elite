#!/usr/bin/env bash
# 调度器与订单超时回收（T17）流程测试脚本
# 覆盖：短 tick 调度器配置启动 -> 待支付过期订单经微信查单确认未支付后系统取消（cancel_reason=system）->
#       关联待支付报名单取消、组别名额释放、审计 admin.order.cancel（admin_id 为空）->
#       未过期订单不被取消 -> order_expiry.swept 事件日志、无 job.failed、数据库落库校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18117}"
GRPC_PORT="${GRPC_PORT:-19117}"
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
  # 短 tick 配置用于端到端验证超时回收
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

# 轮询等待订单状态变为期望值（调度器 tick 为 1s）
wait_order_status() {
  local order_id="$1" expected="$2"
  local i got
  for i in $(seq 1 30); do
    http_call GET "/v1/orders/${order_id}"
    got="$(json_field status || true)"
    if [[ "$got" == "$expected" ]]; then
      return 0
    fi
    sleep 0.3
  done
  fail "等待订单 ${order_id} 变为 ${expected} 超时（最后状态=${got:-unknown}）"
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
pass "服务启动成功（短 tick 调度器配置） (${BASE})"

go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"

# 2. 基础数据：赛事/组别/选手/待支付报名单与订单
SEASON_ID="01920000-0000-7000-8000-000000001117"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 超时回收测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"

http_call POST /v1/players '{"player":{"name":"超时选手甲","id_type":"id_card"},"id_card":"110101201801017117"}'
assert_status 200 "创建选手"
PLAYER_ID="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_ID}\"}"
assert_status 200 "创建待支付报名单"
REG_ID="$(json_field id)"
assert_field status pending_payment "报名单初始状态"
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${REG_ID}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建订单"
ORDER_ID="$(json_field id)"
assert_field status pending_payment "订单初始状态"

python3 - "$DB_FILE" "$GROUP_ID" <<'PY' || fail "初始名额占用校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
taken = con.execute("select taken from event_groups where id=?", (sys.argv[2],)).fetchone()[0]
assert taken == 1, taken
PY
pass "待支付订单与报名单/名额准备完成"

# 3. 将订单置为已过期：调度器查单确认未支付后系统取消并释放名额
set_order_expire "$ORDER_ID" -1
wait_order_status "$ORDER_ID" canceled
assert_field cancelReason system "超时取消原因"
[[ "$(json_field canceledAt || true)" != "" ]] || fail "超时取消应写入 canceled_at"
http_call GET "/v1/registrations/${REG_ID}"
assert_status 200 "查询取消后报名单"
assert_field status canceled "超时取消后报名单状态"
python3 - "$DB_FILE" "$GROUP_ID" <<'PY' || fail "超时取消后名额释放校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
taken = con.execute("select taken from event_groups where id=?", (sys.argv[2],)).fetchone()[0]
assert taken == 0, taken
PY
pass "过期订单经查单确认未支付后系统取消、报名单取消并释放名额"

# 4. 未过期订单不被取消
http_call POST /v1/orders '{"items":[{"item_type":"add_on","name_snapshot":"赛事摄影","unit_price":100,"quantity":1}]}'
assert_status 200 "创建未过期订单"
ORDER2="$(json_field id)"
set_order_expire "$ORDER2" 15
sleep 2.2
http_call GET "/v1/orders/${ORDER2}"
assert_status 200 "查询未过期订单"
assert_field status pending_payment "未过期订单保持待支付"
pass "未过期订单不会被超时回收"

# 5. 数据库、审计与事件日志校验
python3 - "$DB_FILE" "$ORDER_ID" "$ORDER2" "$REG_ID" "$GROUP_ID" <<'PY' || fail "数据库/审计校验失败"
import json, sqlite3, sys
(db, o1, o2, reg, group) = sys.argv[1:6]
con = sqlite3.connect(db)
orders = {r[0]: r for r in con.execute("select id, status, cancel_reason, canceled_at from orders")}
assert orders[o1][1] == "canceled" and orders[o1][2] == "system" and orders[o1][3], orders[o1]
assert orders[o2][1] == "pending_payment" and orders[o2][2] is None, orders[o2]
regs = {r[0]: r[1] for r in con.execute("select id, status from registrations")}
assert regs[reg] == "canceled", regs
assert con.execute("select taken from event_groups where id=?", (group,)).fetchone()[0] == 0

logs = con.execute(
    "select admin_id, action, target_type, target_id, detail from admin_logs where action='admin.order.cancel'"
).fetchall()
assert len(logs) == 1, logs
admin_id, action, target_type, target_id, detail = logs[0]
assert admin_id is None and target_type == "order" and target_id == o1, logs[0]
d = json.loads(detail)
assert d["before"]["status"] == "pending_payment", d
assert d["after"]["status"] == "canceled" and d["after"]["cancel_reason"] == "system", d
assert reg in d["after"].get("canceled_registration_ids", []), d
PY

python3 - "$TMP_DIR/server.log" <<'PY' || fail "事件日志校验失败"
import sys
text = open(sys.argv[1], encoding="utf-8", errors="ignore").read()
assert "event=order_expiry.swept" in text, text[-2000:]
swept_lines = [l for l in text.splitlines() if "event=order_expiry.swept" in l]
assert any("checked=1" in l and "canceled=1" in l and "settled=0" in l for l in swept_lines), swept_lines
assert "event=job.failed" not in text, text[-2000:]
assert "event=order.expire_check_failed" not in text, text[-2000:]
PY
pass "数据库落库、系统审计与 order_expiry.swept 事件日志校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
