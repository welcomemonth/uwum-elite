#!/usr/bin/env bash
# 操作日志审计全模块接入抽样流程测试脚本
# 覆盖：管理员登录成功/失败（系统动作 admin_id 为空）、内容配置更新、赛季创建/更新、
#       选手创建（敏感证件号不入日志）、订单创建/支付、模拟支付入账、退款登记/同意/完成、
#       管理员登出；校验 admin_logs 落库字段、action/target/operator/admin_id、
#       查询筛选接口与 detail JSON 脱敏/前后值。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18133}"
GRPC_PORT="${GRPC_PORT:-19133}"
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
SEED_ADMIN_ID="01920000-0000-7000-8000-000000000001"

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

# 2. 管理员登录：成功记录真实 admin_id，失败记录系统动作（admin_id 为空）
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"wrong"}' 0
assert_status 401 "错误密码登录"
assert_reason INVALID_CREDENTIALS "错误密码登录"
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
assert_field id "$SEED_ADMIN_ID" "登录管理员 ID"
pass "管理员登录成功/失败正常"

# 3. 内容配置更新
http_call PUT /v1/contents/announcement '{"value":"{\"text\":\"审计公告\"}"}'
assert_status 200 "更新内容配置"
pass "内容配置更新正常"

# 4. 赛季创建与更新
http_call POST /v1/seasons '{"season":{"name":"2027 审计测试赛季"}}'
assert_status 200 "创建赛季"
SEASON_ID="$(json_field id)"
http_call PUT "/v1/seasons/${SEASON_ID}" '{"season":{"name":"2027 审计更新赛季"},"update_mask":"name"}'
assert_status 200 "更新赛季"
assert_field name "2027 审计更新赛季" "更新后赛季名称"
pass "赛季创建/更新正常"

# 5. 选手创建（证件号明文与哈希不得进入审计详情）
http_call POST /v1/players '{"player":{"name":"审计选手","id_type":"id_card","gender":"female"},"id_card":"110101201501011234"}'
assert_status 200 "创建选手"
PLAYER_ID="$(json_field id)"
pass "选手创建正常"

# 6. 订单创建/支付、模拟支付入账
http_call POST /v1/orders '{"items":[{"item_type":"add_on","name_snapshot":"审计增值服务","unit_price":1000,"quantity":1}]}'
assert_status 200 "创建订单"
ORDER_ID="$(json_field id)"
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER_ID}\",\"transaction_id\":\"4200000999001\",\"amount\":1000,\"status\":\"success\"}"
assert_status 200 "模拟支付入账"
PAYMENT_ID="$(json_field id)"
http_call POST /v1/orders '{"items":[{"item_type":"add_on","name_snapshot":"审计支付订单","unit_price":500,"quantity":1}]}'
assert_status 200 "创建待支付订单"
ORDER_PAY_ID="$(json_field id)"
http_call POST "/v1/orders/${ORDER_PAY_ID}/pay" '{}'
assert_status 200 "订单确认支付"
pass "订单创建/支付与模拟支付入账正常"

# 7. 退款登记/同意/完成
http_call POST /v1/refund-tickets "{\"order_id\":\"${ORDER_ID}\",\"reason\":\"审计退款\",\"applicant\":\"客服\"}"
assert_status 200 "登记退款工单"
TICKET_ID="$(json_field id)"
http_call POST "/v1/refund-tickets/${TICKET_ID}/approve" '{"amount":1000}'
assert_status 200 "同意退款"
REFUND_ID="$(json_field refundId)"
[[ "$REFUND_ID" == mock-refund-* ]] || fail "同意退款应持久化 mock 退款单号，实际=${REFUND_ID}"
http_call POST "/v1/refund-tickets/${TICKET_ID}/complete" "{\"refund_id\":\"${REFUND_ID}\"}"
assert_status 200 "完成退款"
pass "退款登记/同意/完成正常"

# 8. 操作日志查询筛选接口
http_call GET '/v1/admin-logs?action=admin.auth.login&page_size=10'
assert_status 200 "按动作筛选登录日志"
python3 - "$BODY_FILE" "$SEED_ADMIN_ID" <<'PY' || fail "登录日志查询结果异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 2, logs
by_admin = [l for l in logs if l.get("adminId") == sys.argv[2]]
by_system = [l for l in logs if not l.get("adminId")]
assert len(by_admin) == 1 and len(by_system) == 1, logs
assert by_admin[0].get("adminName") == "admin", by_admin[0]
assert by_system[0].get("targetType") == "admin", by_system[0]
PY
http_call GET "/v1/admin-logs?admin_id=${SEED_ADMIN_ID}&action=admin.season.create&target_id=${SEASON_ID}"
assert_status 200 "按操作人+动作+目标筛选"
python3 - "$BODY_FILE" "$SEASON_ID" "$SEED_ADMIN_ID" <<'PY' || fail "赛季创建日志查询异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
log = logs[0]
assert log.get("action") == "admin.season.create", log
assert log.get("targetType") == "season" and log.get("targetId") == sys.argv[2], log
assert log.get("adminId") == sys.argv[3] and log.get("adminName") == "admin", log
detail = json.loads(log.get("detail") or "{}")
assert detail["after"]["name"] == "2027 审计测试赛季", detail
PY
http_call GET '/v1/admin-logs?action=admin.season.update&page_size=10'
assert_status 200 "按动作筛选赛季更新日志"
python3 - "$BODY_FILE" "$SEASON_ID" <<'PY' || fail "赛季更新日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
detail = json.loads(logs[0].get("detail") or "{}")
assert detail["before"]["name"] == "2027 审计测试赛季", detail
assert detail["after"]["name"] == "2027 审计更新赛季", detail
assert logs[0].get("targetId") == sys.argv[2], logs[0]
PY
http_call GET "/v1/admin-logs?target_type=player&target_id=${PLAYER_ID}"
assert_status 200 "按目标筛选选手日志"
python3 - "$BODY_FILE" "$PLAYER_ID" <<'PY' || fail "选手创建日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1 and logs[0].get("action") == "admin.player.create", logs
raw = logs[0].get("detail") or ""
assert "110101201501011234" not in raw, raw
assert '"id_card":' not in raw, raw
detail = json.loads(raw)
assert detail["after"]["has_id_card"] is True, detail
PY
pass "操作日志查询筛选接口正常"

# 9. 管理员登出
http_call POST /v1/admins/logout '{}'
assert_status 200 "管理员登出"
pass "管理员登出正常"

# 10. 数据库落库校验：动作、目标、操作人、detail 脱敏与前后值
python3 - "$DB_FILE" "$SEED_ADMIN_ID" "$SEASON_ID" "$PLAYER_ID" "$ORDER_ID" "$ORDER_PAY_ID" "$PAYMENT_ID" "$TICKET_ID" <<'PY' || fail "admin_logs 数据库校验失败"
import json, sqlite3, sys
db, admin_id, season_id, player_id, order_id, order_pay_id, payment_id, ticket_id = sys.argv[1:9]
con = sqlite3.connect(db)

# 只追加表结构
cols = [c[1] for c in con.execute('pragma table_info("admin_logs")')]
for c in ("id", "admin_id", "action", "target_type", "target_id", "detail", "created_at"):
    assert c in cols, cols
assert "updated_at" not in cols, cols

rows = con.execute("select admin_id, action, target_type, target_id, detail from admin_logs").fetchall()
# 登录成功 + 失败
login_rows = [r for r in rows if r[1] == "admin.auth.login"]
assert len(login_rows) == 2, login_rows
assert sorted(1 if r[0] is None else 0 for r in login_rows) == [0, 1], login_rows
success_login = [r for r in login_rows if r[0] is not None][0]
assert success_login[0] == admin_id and success_login[2] == "admin" and success_login[3] == admin_id, success_login
assert json.loads(success_login[4])["success"] is True and "password" not in success_login[4], success_login
failure_login = [r for r in login_rows if r[0] is None][0]
assert json.loads(failure_login[4])["success"] is False, failure_login

# 登出
logout_rows = [r for r in rows if r[1] == "admin.auth.logout"]
assert len(logout_rows) == 1 and logout_rows[0][0] == admin_id and logout_rows[0][3] == admin_id, logout_rows

# 内容配置更新：保留 key 并含前后值
content_rows = [r for r in rows if r[1] == "admin.content.update"]
assert len(content_rows) == 1, content_rows
c = content_rows[0]
assert c[0] == admin_id and c[2] == "settings" and c[3] == "announcement", c
cd = json.loads(c[4])
assert cd["key"] == "announcement" and cd["before"]["value"] is None, cd
assert json.loads(cd["after"]["value"])["text"] == "审计公告", cd

# 预期写操作必须落库且带有正确 operator/target
expected = {
    "admin.season.create": ("season", season_id),
    "admin.season.update": ("season", season_id),
    "admin.player.create": ("player", player_id),
    "admin.order.pay": ("order", order_pay_id),
    "admin.payment.notify": ("payment", payment_id),
    "admin.refund.create": ("refund", ticket_id),
    "admin.refund.approve": ("refund", ticket_id),
    "admin.refund.complete": ("refund", ticket_id),
}
for action, (target_type, target_id) in expected.items():
    matched = [r for r in rows if r[1] == action]
    assert len(matched) == 1, (action, matched)
    row = matched[0]
    assert row[0] == admin_id, (action, row)
    assert row[2] == target_type and row[3] == target_id, (action, row)
    detail = json.loads(row[4] or "{}")
    assert detail, (action, row)

order_creates = [r for r in rows if r[1] == "admin.order.create"]
assert len(order_creates) == 2, order_creates
assert {r[3] for r in order_creates} == {order_id, order_pay_id}, order_creates
assert all(r[0] == admin_id and r[2] == "order" and json.loads(r[4] or "{}") for r in order_creates), order_creates

# 敏感信息不落审计详情
all_details = "\n".join(str(r[4]) for r in rows)
assert "110101201501011234" not in all_details, all_details
assert "wrong" not in all_details, all_details
PY
pass "admin_logs 落库动作/目标/操作人/detail 校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
