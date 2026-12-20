#!/usr/bin/env bash
# 机构佣金结算与退款冲正（T09）流程测试脚本
# 覆盖：赛事 finished 且过退款窗口后结算（pending_amount→available_amount + settle 流水）与配置化 ->
#       未结算退款重算/全额取消 -> 已结算退款按比例冲正（reversed_amount 累加、available 可为负、部分/全额状态）->
#       后台佣金调整/冲正接口（幂等、审计）与结算触发入口 -> 数据库/审计落库校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18109}"
GRPC_PORT="${GRPC_PORT:-19109}"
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
CS_JAR="$TMP_DIR/cs_cookies.txt"
touch "$JAR" "$CS_JAR"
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
jar_call() {
  local jar="$1" method="$2" path="$3" data="${4:-}"
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    -b "$jar" -c "$jar")
  if [[ -n "$data" ]]; then
    args+=(--data "$data")
  fi
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "请求失败 ${method} ${path}"
}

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

bearer_call() {
  local method="$1" path="$2" token="$3" data="${4:-}"
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    -H "Authorization: Bearer ${token}")
  if [[ -n "$data" ]]; then
    args+=(--data "$data")
  fi
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "请求失败 ${method} ${path}"
}

login_jar() {
  local jar="$1" username="$2" password="$3"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    -b "$jar" -c "$jar" --data "{\"username\":\"${username}\",\"password\":\"${password}\"}" \
    "${BASE}/v1/admins/login")" || fail "登录请求失败 ${username}"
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

# 2. 管理员/客服初始化与鉴权
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "超级管理员登录"
ADMIN_ID="$(json_field id)"
http_call POST /v1/admins/create '{"admin":{"username":"cs09","password":"Init@12345","role":"cs","name":"客服小沈"}}'
assert_status 200 "创建客服账号"
login_jar "$CS_JAR" cs09 "Init@12345"
assert_status 200 "客服登录"

http_call POST /v1/institution-commissions/settle '{}' 0
assert_status 401 "未登录触发结算"
assert_reason UNAUTHENTICATED "未登录触发结算"
jar_call "$CS_JAR" POST /v1/institution-commissions/settle '{}'
assert_status 403 "客服触发结算"
assert_reason PERMISSION_DENIED "客服触发结算"
jar_call "$CS_JAR" POST /v1/institution-commissions/01920000-0000-7000-8000-000000000001/reverse '{"amount":1,"reason":"x"}'
assert_status 403 "客服冲正佣金"
assert_reason PERMISSION_DENIED "客服冲正佣金"
jar_call "$CS_JAR" POST /v1/institution-commissions/01920000-0000-7000-8000-000000000001/adjust '{"commission_amount":1,"reason":"x"}'
assert_status 403 "客服调整佣金"
assert_reason PERMISSION_DENIED "客服调整佣金"
pass "未登录 401 与客服 403 鉴权正常"

SEASON_ID="01920000-0000-7000-8000-00000000c09c"

# 创建一套独立场景：机构 + 赛事 + 选手 + 报名 + 归属 + 已支付订单 + pending 佣金
# 输出 "EVENT_ID INST_ID ORDER_ID COMMISSION_ID"
setup_scenario() {
  local name="$1" code="$2" idcard="$3" txid="$4" amount="$5"
  http_call POST /v1/institutions "{\"name\":\"${name}\",\"referral_code\":\"${code}\",\"commission_rate\":1000}"
  assert_status 200 "创建机构 ${name}" >&2
  local inst
  inst="$(json_field id)"
  http_call POST "/v1/institutions/${inst}/status" '{"status":"active"}'
  assert_status 200 "审核机构 ${name}" >&2
  http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"${name}赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
  assert_status 200 "创建赛事 ${name}" >&2
  local event
  event="$(json_field id)"
  http_call POST "/v1/events/${event}/groups" '{"level":"U11","dance_type":"classical","quota":50}'
  assert_status 200 "创建组别 ${name}" >&2
  local group
  group="$(json_field id)"
  http_call POST "/v1/events/${event}/publish" '{}'
  assert_status 200 "发布赛事 ${name}" >&2
  http_call POST /v1/players "{\"player\":{\"name\":\"${name}选手\",\"id_type\":\"id_card\"},\"id_card\":\"${idcard}\"}"
  assert_status 200 "创建选手 ${name}" >&2
  local player
  player="$(json_field id)"
  http_call POST /v1/registrations "{\"event_id\":\"${event}\",\"group_id\":\"${group}\",\"player_id\":\"${player}\"}"
  assert_status 200 "创建报名 ${name}" >&2
  local reg
  reg="$(json_field id)"
  http_call POST "/v1/events/${event}/players/${player}/institution-attribution" "{\"institution_id\":\"${inst}\"}"
  assert_status 200 "指定归属 ${name}" >&2
  http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${reg}\",\"name_snapshot\":\"报名费\",\"unit_price\":${amount},\"quantity\":1}]}"
  assert_status 200 "创建订单 ${name}" >&2
  local order
  order="$(json_field id)"
  http_call POST /v1/payments/notify "{\"order_id\":\"${order}\",\"transaction_id\":\"${txid}\",\"amount\":${amount},\"status\":\"success\"}"
  assert_status 200 "支付订单 ${name}" >&2
  http_call GET "/v1/institution-commissions?order_id=${order}"
  assert_status 200 "查询佣金 ${name}" >&2
  local commission
  commission="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1, items
print(items[0]["id"])
PY
)"
  echo "${event} ${inst} ${order} ${commission}"
}

sql_run() {
  python3 - "$DB_FILE" "$@" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1], timeout=5)
con.execute(sys.argv[2], tuple(sys.argv[3:]))
con.commit()
con.close()
PY
}

refund_ticket_complete() {
  local order="$1" amount="$2" tag="$3"
  http_call POST /v1/refund-tickets "{\"order_id\":\"${order}\",\"reason\":\"退赛退款\",\"amount\":${amount}}"
  assert_status 200 "登记退款工单 ${tag}"
  local ticket
  ticket="$(json_field id)"
  http_call POST "/v1/refund-tickets/${ticket}/approve" "{\"amount\":${amount}}"
  assert_status 200 "同意退款 ${tag}"
  local refund_id
  refund_id="$(json_field refundId)"
  [[ "$refund_id" == mock-refund-* ]] || fail "同意退款应持久化 mock 退款单号: ${refund_id}"
  echo "${tag} ${refund_id}" >> "$TMP_DIR/refund_ids"
  http_call POST "/v1/refund-tickets/${ticket}/complete" "{\"refund_id\":\"${refund_id}\"}"
  assert_status 200 "完成退款 ${tag}"
}

refund_id_by_tag() {
  awk -v tag="$1" '$1 == tag {print $2}' "$TMP_DIR/refund_ids"
}

# 3. 结算：赛事 finished 且过退款窗口
read -r E1 I1 O1 C1 <<< "$(setup_scenario "结算机构甲" "SET-A1" "110101201601014001" "4200009001" 98000)"
jar_call "$JAR" GET "/v1/institution-balances/${I1}"
assert_status 200 "查询机构甲初始余额"
python3 - "$BODY_FILE" <<'PY' || fail "初始佣金余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 9800 and int(b["availableAmount"]) == 0, b
PY

# 赛事未 finished：不结算
jar_call "$JAR" POST /v1/institution-commissions/settle '{}'
assert_status 200 "未 finished 触发结算"
assert_field settledCount 0 "未 finished 结算数量"
# finished 但在默认 168h 窗口内：不结算
sql_run "update events set status='finished' where id=?" "$E1"
jar_call "$JAR" POST /v1/institution-commissions/settle '{}'
assert_status 200 "退款窗口内触发结算"
assert_field settledCount 0 "退款窗口内结算数量"
jar_call "$JAR" GET "/v1/institution-commissions/${C1}"
assert_field status pending "窗口内佣金保持 pending"

# 赛事 updated_at 回溯超过窗口：结算 pending→settled
sql_run "update events set updated_at=? where id=?" "2020-01-01 00:00:00 +0000 UTC" "$E1"
jar_call "$JAR" POST /v1/institution-commissions/settle '{}'
assert_status 200 "触发佣金结算"
assert_field settledCount 1 "结算数量"
assert_field settledAmount 9800 "结算金额"
jar_call "$JAR" GET "/v1/institution-commissions/${C1}"
assert_status 200 "查询已结算佣金"
assert_field status settled "佣金结算状态"
python3 - "$BODY_FILE" <<'PY' || fail "结算后佣金字段异常"
import json, sys
c = json.load(open(sys.argv[1], encoding="utf-8"))
assert c.get("settledAt") and int(c["baseAmount"]) == 98000 and int(c["commissionAmount"]) == 9800, c
PY
jar_call "$JAR" GET "/v1/institution-balances/${I1}"
python3 - "$BODY_FILE" <<'PY' || fail "结算后余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 0 and int(b["availableAmount"]) == 9800, b
assert int(b["totalEarned"]) == 9800 and int(b["withdrawingAmount"]) == 0, b
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=settle"
assert_status 200 "查询 settle 流水"
python3 - "$BODY_FILE" "$C1" <<'PY' || fail "settle 流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
l = logs[0]
assert l["type"] == "settle" and int(l["amount"]) == 9800, l
assert int(l["pendingBefore"]) == 9800 and int(l["pendingAfter"]) == 0, l
assert int(l["availableBefore"]) == 0 and int(l["availableAfter"]) == 9800, l
assert l["refType"] == "commission" and l["refId"] == sys.argv[2], l
assert l["idempotencyKey"] == "settle:" + sys.argv[2], l
PY
# 幂等重跑
jar_call "$JAR" POST /v1/institution-commissions/settle '{}'
assert_status 200 "重复触发结算"
assert_field settledCount 0 "重复结算数量"
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=settle"
python3 - "$BODY_FILE" <<'PY' || fail "重复结算不应新增流水"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
PY
pass "赛事 finished 且过退款窗口后结算、幂等与 settle 流水正常"

# 4. 结算事件状态与窗口参数可配置（ongoing + 0 小时，event_id 过滤）
read -r E2 I2 O2 C2 <<< "$(setup_scenario "结算配置机构" "SET-B1" "110101201601014002" "4200009002" 50000)"
sql_run "update events set status='ongoing', updated_at=? where id=?" "2020-01-01 00:00:00 +0000 UTC" "$E2"
sql_run "insert or replace into settings (key, value, created_at, updated_at) values (?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)" "commission_settle_event_status" "ongoing"
sql_run "insert or replace into settings (key, value, created_at, updated_at) values (?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)" "commission_refund_window_hours" "0"
jar_call "$JAR" POST /v1/institution-commissions/settle "{\"event_id\":\"${E2}\"}"
assert_status 200 "按配置触发结算"
assert_field settledCount 1 "配置结算数量"
assert_field settledAmount 5000 "配置结算金额"
jar_call "$JAR" GET "/v1/institution-commissions/${C2}"
assert_field status settled "配置赛事佣金已结算"
jar_call "$JAR" GET "/v1/institution-balances/${I2}"
python3 - "$BODY_FILE" <<'PY' || fail "配置结算余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 0 and int(b["availableAmount"]) == 5000, b
assert int(b["totalEarned"]) == 5000, b
PY
jar_call "$JAR" POST /v1/institution-commissions/settle '{"event_id":"not-a-uuid"}'
assert_status 400 "非法赛事 ID 触发结算"
assert_reason INVALID_EVENT_ID "非法赛事 ID 触发结算"
# 恢复默认配置
sql_run "delete from settings where key in ('commission_settle_event_status','commission_refund_window_hours')"
pass "结算事件状态/窗口参数可配置与 event_id 过滤正常"

# 5. 未结算佣金部分退款：重算 base_amount/commission_amount + commission_cancel 流水
read -r E3 I3 O3 C3 <<< "$(setup_scenario "未结算部分退款机构" "SET-C1" "110101201601014003" "4200009003" 98000)"
refund_ticket_complete "$O3" 49000 "R9003"
REFUND3="$(refund_id_by_tag R9003)"
jar_call "$JAR" GET "/v1/institution-commissions/${C3}"
assert_status 200 "查询部分退款后佣金"
python3 - "$BODY_FILE" <<'PY' || fail "未结算部分退款佣金异常"
import json, sys
c = json.load(open(sys.argv[1], encoding="utf-8"))
assert c["status"] == "pending", c
assert int(c["baseAmount"]) == 49000 and int(c["commissionAmount"]) == 4900, c
assert int(c["reversedAmount"]) == 0, c
PY
jar_call "$JAR" GET "/v1/institution-balances/${I3}"
python3 - "$BODY_FILE" <<'PY' || fail "未结算部分退款余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 4900 and int(b["availableAmount"]) == 0, b
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I3}&type=commission_cancel"
python3 - "$BODY_FILE" "$C3" "$REFUND3" <<'PY' || fail "未结算部分退款流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
l = logs[0]
assert int(l["amount"]) == 4900 and int(l["pendingBefore"]) == 9800 and int(l["pendingAfter"]) == 4900, l
assert l["idempotencyKey"] == "commission_cancel:" + sys.argv[2] + ":refund:" + sys.argv[3], l
assert l["refType"] == "commission" and l["refId"] == sys.argv[2], l
PY
jar_call "$JAR" GET "/v1/orders/${O3}"
assert_field status refunded "部分退款后订单状态"
pass "未结算佣金部分退款重算与流水正常"

# 6. 未结算佣金全额退款：置 canceled、pending 清零
read -r E4 I4 O4 C4 <<< "$(setup_scenario "未结算全额退款机构" "SET-D1" "110101201601014004" "4200009004" 50000)"
refund_ticket_complete "$O4" 50000 "R9004"
REFUND4="$(refund_id_by_tag R9004)"
jar_call "$JAR" GET "/v1/institution-commissions/${C4}"
assert_status 200 "查询全额退款后佣金"
python3 - "$BODY_FILE" <<'PY' || fail "未结算全额退款佣金异常"
import json, sys
c = json.load(open(sys.argv[1], encoding="utf-8"))
assert c["status"] == "canceled", c
assert int(c["baseAmount"]) == 0 and int(c["commissionAmount"]) == 0, c
assert c.get("canceledAt") and c.get("cancelReason") == "full_refund", c
PY
jar_call "$JAR" GET "/v1/institution-balances/${I4}"
python3 - "$BODY_FILE" <<'PY' || fail "未结算全额退款余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 0, b
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I4}&type=commission_cancel"
python3 - "$BODY_FILE" "$C4" "$REFUND4" <<'PY' || fail "未结算全额退款流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
l = logs[0]
assert int(l["amount"]) == 5000 and int(l["pendingBefore"]) == 5000 and int(l["pendingAfter"]) == 0, l
assert l["idempotencyKey"] == "commission_cancel:" + sys.argv[2] + ":refund:" + sys.argv[3], l
PY
pass "未结算佣金全额退款取消与流水正常"

# 7. 已结算佣金退款：按比例冲正、available 允许为负
read -r E5 I5 O5 C5 <<< "$(setup_scenario "已结算冲正机构" "SET-E1" "110101201601014005" "4200009005" 98000)"
sql_run "update events set status='finished', updated_at=? where id=?" "2020-01-01 00:00:00 +0000 UTC" "$E5"
jar_call "$JAR" POST /v1/institution-commissions/settle "{\"event_id\":\"${E5}\"}"
assert_status 200 "结算场景 E 佣金"
assert_field settledCount 1 "场景 E 结算数量"
jar_call "$JAR" POST "/v1/institution-balances/${I5}/adjust" '{"available_delta":-9800,"remark":"资金已使用"}'
assert_status 200 "调减可提现余额为 0"
refund_ticket_complete "$O5" 49000 "R9005"
REFUND5="$(refund_id_by_tag R9005)"
jar_call "$JAR" GET "/v1/institution-commissions/${C5}"
assert_status 200 "查询已结算退款后佣金"
python3 - "$BODY_FILE" <<'PY' || fail "已结算退款冲正佣金异常"
import json, sys
c = json.load(open(sys.argv[1], encoding="utf-8"))
assert c["status"] == "partially_reversed", c
assert int(c["reversedAmount"]) == 4900 and int(c["commissionAmount"]) == 9800, c
assert int(c["baseAmount"]) == 98000, c
PY
jar_call "$JAR" GET "/v1/institution-balances/${I5}"
python3 - "$BODY_FILE" <<'PY' || fail "已结算退款冲正余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["availableAmount"]) == -4900 and int(b["totalEarned"]) == 4900, b
assert int(b["pendingAmount"]) == 0, b
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I5}&type=commission_reverse"
python3 - "$BODY_FILE" "$C5" "$REFUND5" <<'PY' || fail "已结算退款冲正流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
l = logs[0]
assert int(l["amount"]) == 4900 and int(l["availableBefore"]) == 0 and int(l["availableAfter"]) == -4900, l
assert l["idempotencyKey"] == "commission_reverse:" + sys.argv[2] + ":refund:" + sys.argv[3], l
assert l["refType"] == "commission" and l["refId"] == sys.argv[2], l
PY
pass "已结算佣金退款按比例冲正（available 为负）正常"

# 8. 后台佣金调整/冲正接口：幂等、审计、参数与状态校验
read -r E6 I6 O6 C6 <<< "$(setup_scenario "后台调整机构" "SET-F1" "110101201601014006" "4200009006" 98000)"
# 调整 pending 佣金金额 9800 -> 12000
jar_call "$JAR" POST "/v1/institution-commissions/${C6}/adjust" \
  '{"commission_amount":12000,"reason":"人工补差","idempotency_key":"adj-script-1"}'
assert_status 200 "上调佣金金额"
assert_field commissionAmount 12000 "上调后佣金金额"
jar_call "$JAR" GET "/v1/institution-balances/${I6}"
python3 - "$BODY_FILE" <<'PY' || fail "上调佣金后余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 12000, b
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I6}&type=commission"
python3 - "$BODY_FILE" "$C6" "$ADMIN_ID" <<'PY' || fail "上调佣金流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 2, logs
l = logs[-1]
assert int(l["amount"]) == 2200 and l["operatorAdminId"] == sys.argv[3], l
assert l["idempotencyKey"] == "commission_adjust:" + sys.argv[2] + ":manual:adj-script-1", l
assert l["remark"] == "人工补差", l
PY
# 幂等重放
jar_call "$JAR" POST "/v1/institution-commissions/${C6}/adjust" \
  '{"commission_amount":12000,"reason":"人工补差","idempotency_key":"adj-script-1"}'
assert_status 200 "佣金调整幂等重放"
assert_field commissionAmount 12000 "重放后佣金金额"
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I6}&type=commission"
python3 - "$BODY_FILE" <<'PY' || fail "幂等重放不应新增流水"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 2, logs
PY
# 下调 12000 -> 7000
jar_call "$JAR" POST "/v1/institution-commissions/${C6}/adjust" \
  '{"commission_amount":7000,"reason":"人工下调","idempotency_key":"adj-script-2"}'
assert_status 200 "下调佣金金额"
assert_field commissionAmount 7000 "下调后佣金金额"
jar_call "$JAR" GET "/v1/institution-balances/${I6}"
python3 - "$BODY_FILE" <<'PY' || fail "下调佣金后余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 7000, b
PY
# 手工部分冲正 pending 2000
jar_call "$JAR" POST "/v1/institution-commissions/${C6}/reverse" \
  '{"amount":2000,"reason":"人工部分冲正","idempotency_key":"rev-script-1"}'
assert_status 200 "手工部分冲正 pending 佣金"
assert_field status pending "部分冲正后状态"
assert_field commissionAmount 5000 "部分冲正后佣金金额"
assert_field baseAmount 70000 "部分冲正后基数重算"
jar_call "$JAR" GET "/v1/institution-balances/${I6}"
python3 - "$BODY_FILE" <<'PY' || fail "部分冲正后余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 5000, b
PY
jar_call "$JAR" POST "/v1/institution-commissions/${C6}/reverse" \
  '{"amount":2000,"reason":"人工部分冲正","idempotency_key":"rev-script-1"}'
assert_status 200 "冲正幂等重放"
assert_field commissionAmount 5000 "冲正重放后佣金金额"
# 手工全额冲正剩余 5000
jar_call "$JAR" POST "/v1/institution-commissions/${C6}/reverse" \
  '{"amount":5000,"reason":"人工全额冲正","idempotency_key":"rev-script-2"}'
assert_status 200 "手工全额冲正 pending 佣金"
assert_field status canceled "全额冲正后状态"
assert_field commissionAmount 0 "全额冲正后佣金金额"
assert_field cancelReason 人工全额冲正 "全额冲正原因"
jar_call "$JAR" GET "/v1/institution-balances/${I6}"
python3 - "$BODY_FILE" <<'PY' || fail "全额冲正后余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 0, b
PY
# 状态与参数校验
jar_call "$JAR" POST "/v1/institution-commissions/${C6}/reverse" \
  '{"amount":1,"reason":"再次冲正"}'
assert_status 400 "已取消佣金再次冲正"
assert_reason INSTITUTION_COMMISSION_NOT_REVERSIBLE "已取消佣金再次冲正"
jar_call "$JAR" POST "/v1/institution-commissions/${C6}/adjust" \
  '{"commission_amount":100,"reason":"调整"}'
assert_status 400 "已取消佣金调整金额"
assert_reason INSTITUTION_COMMISSION_NOT_ADJUSTABLE "已取消佣金调整金额"
jar_call "$JAR" POST "/v1/institution-commissions/${C6}/reverse" \
  '{"amount":0,"reason":"参数校验"}'
assert_status 400 "冲正金额为 0"
assert_reason INVALID_INSTITUTION_COMMISSION_PARAMETER "冲正金额为 0"
jar_call "$JAR" POST "/v1/institution-commissions/${C6}/reverse" \
  '{"amount":1,"reason":"  "}'
assert_status 400 "冲正原因为空"
assert_reason INVALID_INSTITUTION_COMMISSION_PARAMETER "冲正原因为空"

# 已结算佣金（场景 E 当前 partially_reversed）：不可调整，可部分/全额冲正且幂等
jar_call "$JAR" POST "/v1/institution-commissions/${C5}/adjust" \
  '{"commission_amount":100,"reason":"调整已结算"}'
assert_status 400 "调整已结算佣金"
assert_reason INSTITUTION_COMMISSION_NOT_ADJUSTABLE "调整已结算佣金"
jar_call "$JAR" POST "/v1/institution-commissions/${C5}/reverse" \
  '{"amount":4901,"reason":"超额冲正"}'
assert_status 400 "超过剩余可冲正金额"
assert_reason INVALID_INSTITUTION_COMMISSION_PARAMETER "超过剩余可冲正金额"
jar_call "$JAR" POST "/v1/institution-commissions/${C5}/reverse" \
  '{"amount":4900,"reason":"后台全额冲正","idempotency_key":"rev-script-3"}'
assert_status 200 "已结算佣金手工全额冲正"
assert_field status reversed "已结算全额冲正后状态"
assert_field reversedAmount 9800 "已结算全额冲正累计金额"
jar_call "$JAR" GET "/v1/institution-balances/${I5}"
python3 - "$BODY_FILE" <<'PY' || fail "已结算手工冲正后余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["availableAmount"]) == -9800 and int(b["totalEarned"]) == 0, b
PY
jar_call "$JAR" POST "/v1/institution-commissions/${C5}/reverse" \
  '{"amount":4900,"reason":"后台全额冲正","idempotency_key":"rev-script-3"}'
assert_status 200 "已结算冲正幂等重放"
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I5}&type=commission_reverse"
python3 - "$BODY_FILE" "$C5" "$ADMIN_ID" <<'PY' || fail "已结算手工冲正流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 2, logs
l = logs[-1]
assert int(l["amount"]) == 4900 and int(l["availableBefore"]) == -4900 and int(l["availableAfter"]) == -9800, l
assert l["idempotencyKey"] == "commission_reverse:" + sys.argv[2] + ":manual:rev-script-3", l
assert l["operatorAdminId"] == sys.argv[3] and l["remark"] == "后台全额冲正", l
PY
jar_call "$JAR" POST "/v1/institution-commissions/${C5}/reverse" \
  '{"amount":1,"reason":"再次冲正"}'
assert_status 400 "已全额冲正佣金再次冲正"
assert_reason INSTITUTION_COMMISSION_NOT_REVERSIBLE "已全额冲正佣金再次冲正"
pass "后台佣金调整/冲正接口、幂等、状态与参数校验正常"

# 9. 数据库落库与审计日志校验
python3 - "$DB_FILE" "$C1" "$C2" "$C3" "$C4" "$C5" "$C6" \
  "$I1" "$I2" "$I3" "$I4" "$I5" "$I6" "$ADMIN_ID" "$REFUND3" "$REFUND4" "$REFUND5" <<'PY' || fail "数据库落库/审计校验失败"
import json, sqlite3, sys
(db, c1, c2, c3, c4, c5, c6, i1, i2, i3, i4, i5, i6, admin_id, rf3, rf4, rf5) = sys.argv[1:18]
con = sqlite3.connect(db)

commissions = {r[0]: r for r in con.execute(
    "select id, institution_id, event_id, base_amount, commission_amount, reversed_amount, status, "
    "settled_at, canceled_at, cancel_reason from institution_commissions")}
expected = {
    c1: (i1, 98000, 9800, 0, "settled", True, False, None),
    c2: (i2, 50000, 5000, 0, "settled", True, False, None),
    c3: (i3, 49000, 4900, 0, "pending", False, False, None),
    c4: (i4, 0, 0, 0, "canceled", False, True, "full_refund"),
    c5: (i5, 98000, 9800, 9800, "reversed", True, False, None),
    c6: (i6, 0, 0, 0, "canceled", False, True, "人工全额冲正"),
}
for cid, (inst, base, amount, reversed_amt, status, settled, canceled, reason) in expected.items():
    assert cid in commissions, (cid, list(commissions))
    r = commissions[cid]
    assert r[1] == inst, (cid, r)
    assert (r[3], r[4], r[5]) == (base, amount, reversed_amt), (cid, r)
    assert r[6] == status, (cid, r)
    assert bool(r[7]) == settled and bool(r[8]) == canceled, (cid, r)
    assert r[9] == reason, (cid, r)

bals = {r[0]: r for r in con.execute(
    "select institution_id, pending_amount, available_amount, withdrawing_amount, total_earned, total_withdrawn "
    "from institution_balances")}
expected_bals = {
    i1: (0, 9800, 0, 9800, 0),
    i2: (0, 5000, 0, 5000, 0),
    i3: (4900, 0, 0, 0, 0),
    i4: (0, 0, 0, 0, 0),
    i5: (0, -9800, 0, 0, 0),
    i6: (0, 0, 0, 0, 0),
}
for inst, want in expected_bals.items():
    assert inst in bals, (inst, list(bals))
    assert bals[inst][1:] == want, (inst, bals[inst], want)

# 流水按插入顺序满足前后桶恒等式，并核对关键幂等键
logs = con.execute(
    "select institution_id, type, amount, pending_before, pending_after, available_before, available_after, "
    "withdrawing_before, withdrawing_after, ref_type, ref_id, idempotency_key, operator_admin_id, remark "
    "from institution_balance_logs order by rowid asc").fetchall()
keys = [r[11] for r in logs]
assert len(set(keys)) == len(keys), "存在重复幂等键"
by_key = {r[11]: r for r in logs}
for inst, want in expected_bals.items():
    pb = ab = wb = 0
    for r in [x for x in logs if x[0] == inst]:
        assert r[3] == pb and r[5] == ab and r[7] == wb, (inst, r, pb, ab, wb)
        pb, ab, wb = r[4], r[6], r[8]
    assert (pb, ab, wb) == want[:3], (inst, pb, ab, wb, want)

assert "settle:" + c1 in by_key and "settle:" + c2 in by_key, "缺少 settle 流水"
assert "commission_cancel:" + c3 + ":refund:" + rf3 in by_key
assert "commission_cancel:" + c4 + ":refund:" + rf4 in by_key
assert "commission_reverse:" + c5 + ":refund:" + rf5 in by_key
assert "commission_reverse:" + c5 + ":manual:rev-script-3" in by_key
assert "commission_adjust:" + c6 + ":manual:adj-script-1" in by_key
assert "commission_adjust:" + c6 + ":manual:adj-script-2" in by_key
assert "commission_cancel:" + c6 + ":manual:rev-script-1" in by_key
assert "commission_cancel:" + c6 + ":manual:rev-script-2" in by_key
manual_rev = by_key["commission_reverse:" + c5 + ":manual:rev-script-3"]
assert manual_rev[12] == admin_id and manual_rev[13] == "后台全额冲正", manual_rev

# 退款流水（3 笔）
refund_pays = con.execute(
    "select order_id, amount, refund_id from payments where type='refund' order by amount").fetchall()
assert len(refund_pays) == 3, refund_pays
assert [int(r[1]) for r in refund_pays] == [49000, 49000, 50000], refund_pays
assert sorted(r[2] for r in refund_pays) == sorted([rf3, rf4, rf5]), refund_pays

# 审计日志：结算触发、调整、冲正均记录操作管理员与详情
rows = con.execute(
    "select action, admin_id, target_type, target_id, detail from admin_logs "
    "where action in ('admin.institution_commission.settle','admin.institution_commission.adjust','admin.institution_commission.reverse') "
    "order by rowid asc").fetchall()
by_action = {}
for r in rows:
    by_action.setdefault(r[0], []).append(r)
assert len(by_action.get("admin.institution_commission.adjust", [])) == 2, by_action.get("admin.institution_commission.adjust")
assert len(by_action.get("admin.institution_commission.reverse", [])) == 3, by_action.get("admin.institution_commission.reverse")
assert len(by_action.get("admin.institution_commission.settle", [])) >= 5, len(by_action.get("admin.institution_commission.settle", []))
for action, items in by_action.items():
    for r in items:
        assert r[1] == admin_id, (action, r)
        assert r[2] == "institution_commission", (action, r)
        detail = json.loads(r[4])
        if action.endswith(".adjust"):
            assert r[3] == c6 and detail["reason"] in ("人工补差", "人工下调"), (r, detail)
            assert detail["before"]["commission_amount"] != detail["after"]["commission_amount"], detail
            assert "idempotency_key" in detail, detail
        elif action.endswith(".reverse"):
            assert r[3] in (c6, c5), (r, detail)
            assert detail["reverse_amount"] in (2000, 5000, 4900), detail
            assert "before" in detail and "after" in detail and "reason" in detail, detail
        else:
            assert "settled_count" in detail and "settled_amount" in detail, detail
            assert "event_status" in detail and "window_hours" in detail, detail
settle_details = [json.loads(r[4]) for r in by_action["admin.institution_commission.settle"]]
assert any(d["settled_count"] == 1 and d["settled_amount"] == 9800 for d in settle_details), settle_details
assert any(d["event_status"] == "ongoing" and d["window_hours"] == 0 for d in settle_details), settle_details
PY
pass "数据库落库、流水恒等式与审计日志校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
