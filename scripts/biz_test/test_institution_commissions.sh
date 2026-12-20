#!/usr/bin/env bash
# 返点佣金计提（institution_commissions）流程测试脚本
# 覆盖：支付成功同事务计提（默认仅 registration_fee、比例优先级快照、floor(base×rate/10000)） ->
#       无归属/机构非 active 不生成 -> 增值服务可配置计佣 -> order_item_id 幂等重放 ->
#       认领审批通过同事务补建佣金 -> 后台佣金列表（筛选/分页/排序/详情）与鉴权（401/cs 403）->
#       数据库表结构/唯一索引/CHECK 约束/落库数据与结构化日志校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18107}"
GRPC_PORT="${GRPC_PORT:-19107}"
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

inst_login() {
  local phone="$1" password="$2"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    --data "{\"login_phone\":\"${phone}\",\"password\":\"${password}\"}" \
    "${BASE}/v1/institution/auth/login")" || fail "机构登录请求失败 ${phone}"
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

# 2. 管理员/客服初始化
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "超级管理员登录"
ADMIN_ID="$(json_field id)"
http_call POST /v1/admins/create '{"admin":{"username":"cs07","password":"Init@12345","role":"cs","name":"客服小周"}}'
assert_status 200 "创建客服账号"
login_jar "$CS_JAR" cs07 "Init@12345"
assert_status 200 "客服登录"

# 3. 鉴权：未登录 401、客服后台接口 403
http_call GET /v1/institution-commissions "" 0
assert_status 401 "未登录访问佣金列表"
assert_reason UNAUTHENTICATED "未登录访问佣金列表"
http_call GET /v1/institution-commissions/01920000-0000-7000-8000-000000000001 "" 0
assert_status 401 "未登录访问佣金详情"
assert_reason UNAUTHENTICATED "未登录访问佣金详情"
jar_call "$CS_JAR" GET /v1/institution-commissions
assert_status 403 "客服访问佣金列表"
assert_reason PERMISSION_DENIED "客服访问佣金列表"
jar_call "$CS_JAR" GET /v1/institution-commissions/01920000-0000-7000-8000-000000000001
assert_status 403 "客服访问佣金详情"
assert_reason PERMISSION_DENIED "客服访问佣金详情"
pass "未登录 401 与客服 403 鉴权正常"

# 4. 基础数据：机构、赛事、选手、报名、归属
http_call POST /v1/institutions '{"name":"佣金机构甲","referral_code":"COMM-A1","commission_rate":1000}'
assert_status 200 "创建佣金机构甲"
I1="$(json_field id)"
http_call POST /v1/institutions '{"name":"佣金机构乙","referral_code":"COMM-B1","commission_rate":1500}'
assert_status 200 "创建佣金机构乙"
I2="$(json_field id)"
http_call POST /v1/institutions '{"name":"佣金停用机构","referral_code":"COMM-C1","commission_rate":1000}'
assert_status 200 "创建佣金停用机构"
I3="$(json_field id)"
for inst in "$I1" "$I2" "$I3"; do
  http_call POST "/v1/institutions/${inst}/status" '{"status":"active"}'
  assert_status 200 "审核通过机构 ${inst}"
done

# 机构甲操作员账号用于认领补建
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${I1}\",\"login_phone\":\"13800138107\",\"password\":\"Init@12345\",\"display_name\":\"甲操作员\"}}"
assert_status 200 "创建机构甲账号"
inst_login "13800138107" "Init@12345"
assert_status 200 "机构甲登录"
INST_TOKEN="$(json_field token)"

SEASON_ID="01920000-0000-7000-8000-00000000c07c"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 佣金计提测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事"
E1="$(json_field id)"
http_call POST "/v1/events/${E1}/groups" '{"level":"U11","dance_type":"classical","quota":50}'
assert_status 200 "创建组别"
G1="$(json_field id)"
http_call POST "/v1/events/${E1}/publish" '{}'
assert_status 200 "发布赛事"

# 赛事专属比例优先于机构默认比例：机构甲 1000 -> 赛事 2500
http_call PUT "/v1/events/${E1}/institution-rates/${I1}" '{"commission_rate":2500}'
assert_status 200 "设置赛事甲专属比例 2500"

create_player() {
  local name="$1" id_card="$2"
  http_call POST /v1/players "{\"player\":{\"name\":\"${name}\",\"id_type\":\"id_card\"},\"id_card\":\"${id_card}\"}"
  assert_status 200 "创建选手 ${name}"
  json_field id
}
create_registration() {
  local player="$1"
  http_call POST /v1/registrations "{\"event_id\":\"${E1}\",\"group_id\":\"${G1}\",\"player_id\":\"${player}\"}"
  assert_status 200 "创建报名单 ${player}"
  json_field id
}
assign_attribution() {
  local player="$1" inst="$2"
  http_call POST "/v1/events/${E1}/players/${player}/institution-attribution" "{\"institution_id\":\"${inst}\"}"
  assert_status 200 "指定归属 ${player} -> ${inst}"
  json_field id
}

P1="$(create_player "张小雨" "110101201401011234")"
P2="$(create_player "李明" "110101201402021234")"
P3="$(create_player "王芳" "110101201403031234")"
P4="$(create_player "赵六" "110101201404041234")"
P5="$(create_player "钱七" "110101201405051234")"
P6="$(create_player "孙八" "110101201406061234")"

R1="$(create_registration "$P1")"
R2="$(create_registration "$P2")"
R3="$(create_registration "$P3")"
R4="$(create_registration "$P4")"
R5="$(create_registration "$P5")"
R6="$(create_registration "$P6")"

A1="$(assign_attribution "$P1" "$I1")"
A2="$(assign_attribution "$P2" "$I2")"
A3="$(assign_attribution "$P3" "$I3")"
A6="$(assign_attribution "$P6" "$I1")"
# 停用机构丙（归属仍为 active，但机构非 active 不计佣）
http_call POST "/v1/institutions/${I3}/status" '{"status":"disabled"}'
assert_status 200 "停用机构丙"
pass "基础数据准备完成"

pay_order() {
  local order="$1" amount="$2" tx_id="$3"
  http_call POST /v1/payments/notify "{\"order_id\":\"${order}\",\"transaction_id\":\"${tx_id}\",\"amount\":${amount},\"status\":\"success\"}"
  assert_status 200 "支付成功回调 ${tx_id}"
}

# 5. 支付成功同事务计提：赛事专属比例 2500、floor(12345*2500/10000)=3086、默认仅报名费计佣
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${R1}\",\"name_snapshot\":\"报名费\",\"unit_price\":12345,\"quantity\":1},{\"item_type\":\"add_on\",\"name_snapshot\":\"赛事摄影\",\"unit_price\":5000,\"quantity\":1}]}"
assert_status 200 "创建订单 O1（报名费+增值服务）"
O1="$(json_field id)"
http_call GET "/v1/orders/${O1}"
assert_status 200 "查询订单 O1"
O1_FEE_ITEM="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("items") or []
fee = [x for x in items if x.get("itemType") == "registration_fee"]
assert len(fee) == 1, items
print(fee[0]["id"])
PY
)"
pay_order "$O1" 17345 "4200007001"

http_call GET "/v1/institution-commissions?order_id=${O1}"
assert_status 200 "按订单查询佣金列表"
python3 - "$BODY_FILE" "$I1" "$A1" "$E1" "$R1" "$O1" "$O1_FEE_ITEM" <<'PY' || fail "支付成功佣金响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("commissions") or []
assert len(items) == 1, items
c = items[0]
assert c.get("id"), c
assert c.get("institutionId") == sys.argv[2], c
assert c.get("attributionId") == sys.argv[3], c
assert c.get("eventId") == sys.argv[4], c
assert c.get("registrationId") == sys.argv[5], c
assert c.get("orderId") == sys.argv[6], c
assert c.get("orderItemId") == sys.argv[7], c
assert c.get("playerNameSnapshot") == "张小雨", c
assert int(c.get("baseAmount")) == 12345, c
assert int(c.get("commissionRate")) == 2500, c
assert int(c.get("commissionAmount")) == 3086, c
assert int(c.get("reversedAmount")) == 0, c
assert c.get("status") == "pending", c
assert not c.get("settledAt"), c
assert not c.get("canceledAt"), c
assert not c.get("cancelReason"), c
assert c.get("createdAt") and c.get("updatedAt"), c
print(c["id"])
PY
CID1="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1, items
print(items[0]["id"])
PY
)"

# 幂等重放：同交易号重复回调不重复生成佣金
http_call GET "/v1/orders/${O1}"
O1_FEE_ITEM="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("items") or []
fee = [x for x in items if x.get("itemType") == "registration_fee"]
assert len(fee) == 1, items
print(fee[0]["id"])
PY
)"
pay_order "$O1" 17345 "4200007001"
http_call GET "/v1/institution-commissions?order_id=${O1}"
assert_status 200 "重放后按订单查询佣金"
python3 - "$BODY_FILE" <<'PY' || fail "重放回调不应重复生成佣金"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1, items
PY
pass "支付成功同事务计提、比例优先级快照、floor 与幂等重放正常"

# 6. 机构默认比例回退（机构乙 1500，无赛事专属比例）
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${R2}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建订单 O2"
O2="$(json_field id)"
pay_order "$O2" 98000 "4200007002"
http_call GET "/v1/institution-commissions?order_id=${O2}"
assert_status 200 "查询 O2 佣金"
python3 - "$BODY_FILE" "$I2" "$A2" "$R2" <<'PY' || fail "机构默认比例计提异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1, items
c = items[0]
assert c.get("institutionId") == sys.argv[2], c
assert c.get("attributionId") == sys.argv[3], c
assert c.get("registrationId") == sys.argv[4], c
assert c.get("playerNameSnapshot") == "李明", c
assert int(c.get("baseAmount")) == 98000, c
assert int(c.get("commissionRate")) == 1500, c
assert int(c.get("commissionAmount")) == 14700, c
assert c.get("status") == "pending", c
PY
pass "无赛事专属比例回退机构默认比例正常"

# 7. 无归属不生成；机构非 active 不生成
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${R4}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建订单 O3（无归属）"
O3="$(json_field id)"
pay_order "$O3" 98000 "4200007003"
http_call GET "/v1/institution-commissions?order_id=${O3}"
assert_status 200 "查询 O3 佣金"
python3 - "$BODY_FILE" <<'PY' || fail "无归属不应生成佣金"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 0, items
PY

http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${R3}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建订单 O4（机构停用）"
O4="$(json_field id)"
pay_order "$O4" 98000 "4200007004"
http_call GET "/v1/institution-commissions?order_id=${O4}"
assert_status 200 "查询 O4 佣金"
python3 - "$BODY_FILE" <<'PY' || fail "机构非 active 不应生成佣金"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 0, items
PY
pass "无归属与机构非 active 不生成佣金正常"

# 8. 增值服务可配置计佣：默认仅报名费（O1 已覆盖），配置后 add_on 也计佣
python3 - "$DB_FILE" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1], timeout=5)
con.execute(
    "INSERT OR REPLACE INTO settings (key, value, created_at, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)",
    ("commission_billable_item_types", '["registration_fee","add_on"]'),
)
con.commit()
con.close()
PY
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${R6}\",\"name_snapshot\":\"报名费\",\"unit_price\":10000,\"quantity\":1},{\"item_type\":\"add_on\",\"name_snapshot\":\"赛事化妆\",\"unit_price\":5000,\"quantity\":1}]}"
assert_status 200 "创建订单 O5（报名费+增值服务）"
O5="$(json_field id)"
pay_order "$O5" 15000 "4200007005"
http_call GET "/v1/institution-commissions?order_id=${O5}"
assert_status 200 "查询 O5 佣金"
python3 - "$BODY_FILE" "$I1" "$A6" "$R6" <<'PY' || fail "增值服务计佣配置异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 2, items
by_base = {int(c["baseAmount"]): c for c in items}
assert set(by_base) == {10000, 5000}, items
fee = by_base[10000]
addon = by_base[5000]
assert int(fee["commissionAmount"]) == 2500 and int(fee["commissionRate"]) == 2500, fee
assert int(addon["commissionAmount"]) == 1250 and int(addon["commissionRate"]) == 2500, addon
for c in items:
    assert c["institutionId"] == sys.argv[2], c
    assert c["attributionId"] == sys.argv[3], c
    assert c["registrationId"] == sys.argv[4], c
    assert c["playerNameSnapshot"] == "孙八", c
    assert c["status"] == "pending", c
assert fee["orderItemId"] != addon["orderItemId"], items
PY
pass "可计佣明细默认仅报名费且增值服务规则可配置正常"

# 9. 认领审批通过同事务补建佣金
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${R5}\",\"name_snapshot\":\"报名费\",\"unit_price\":50000,\"quantity\":1}]}"
assert_status 200 "创建订单 O6（待认领补建）"
O6="$(json_field id)"
pay_order "$O6" 50000 "4200007006"
http_call GET "/v1/institution-commissions?order_id=${O6}"
assert_status 200 "支付时无归属查询 O6 佣金"
python3 - "$BODY_FILE" <<'PY' || fail "支付时无归属不应生成佣金"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 0, items
PY

bearer_call POST /v1/institution/claims "$INST_TOKEN" "{\"event_id\":\"${E1}\",\"player_name\":\"钱七\",\"id_card\":\"110101201405051234\",\"id_type\":\"id_card\"}"
assert_status 200 "机构提交认领申请"
CLAIM1="$(json_field id)"
jar_call "$JAR" POST "/v1/institution-claims/${CLAIM1}/approve" '{}'
assert_status 200 "后台审批通过认领"
http_call GET "/v1/events/${E1}/players/${P5}/institution-attribution"
assert_status 200 "审批通过后查询归属"
A5="$(json_field id)"
http_call GET "/v1/institution-commissions?order_id=${O6}"
assert_status 200 "认领通过后查询补建佣金"
python3 - "$BODY_FILE" "$I1" "$A5" "$R5" "$O6" <<'PY' || fail "认领通过补建佣金异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1, items
c = items[0]
assert c["institutionId"] == sys.argv[2], c
assert c["attributionId"] == sys.argv[3], c
assert c["registrationId"] == sys.argv[4], c
assert c["orderId"] == sys.argv[5], c
assert c["playerNameSnapshot"] == "钱七", c
assert int(c["baseAmount"]) == 50000, c
assert int(c["commissionRate"]) == 2500, c
assert int(c["commissionAmount"]) == 12500, c
assert c["status"] == "pending", c
PY
pass "认领审批通过同事务补建佣金正常"

# 10. 后台佣金列表/筛选/分页/排序与详情
jar_call "$JAR" GET "/v1/institution-commissions?page_size=20"
assert_status 200 "后台佣金列表"
python3 - "$BODY_FILE" <<'PY' || fail "佣金总列表数量异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 5, items
PY
jar_call "$JAR" GET "/v1/institution-commissions?institution_id=${I1}&event_id=${E1}&status=pending&order_id=${O1}"
assert_status 200 "后台佣金列表组合筛选"
python3 - "$BODY_FILE" "$CID1" <<'PY' || fail "组合筛选结果异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1 and items[0]["id"] == sys.argv[2], items
PY
jar_call "$JAR" GET "/v1/institution-commissions?institution_id=${I1}"
assert_status 200 "按机构筛选佣金"
python3 - "$BODY_FILE" "$I1" <<'PY' || fail "按机构筛选异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 4, items
for c in items:
    assert c["institutionId"] == sys.argv[2], c
PY
jar_call "$JAR" GET "/v1/institution-commissions?status=settled"
assert_status 200 "按状态筛选佣金"
python3 - "$BODY_FILE" <<'PY' || fail "按状态筛选异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 0, items
PY
jar_call "$JAR" GET "/v1/institution-commissions?filter=institution_id%3D%22${I2}%22"
assert_status 200 "AIP filter 筛选佣金"
python3 - "$BODY_FILE" "$I2" <<'PY' || fail "AIP filter 结果异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1 and items[0]["institutionId"] == sys.argv[2], items
PY
jar_call "$JAR" GET "/v1/institution-commissions?page_size=2&order_by=created_at%20asc"
assert_status 200 "佣金列表分页第一页"
FIRST_IDS="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("commissions") or []
assert len(items) == 2, items
assert d.get("nextPageToken"), d
print(",".join(x["id"] for x in items))
PY
)"
NEXT_TOKEN="$(json_field nextPageToken)"
jar_call "$JAR" GET "/v1/institution-commissions?page_size=2&order_by=created_at%20asc&page_token=${NEXT_TOKEN}"
assert_status 200 "佣金列表分页第二页"
python3 - "$BODY_FILE" "$FIRST_IDS" <<'PY' || fail "佣金分页第二页异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("commissions") or []
assert len(items) == 2, items
first = set(sys.argv[2].split(","))
assert not (first & {x["id"] for x in items}), items
PY
jar_call "$JAR" GET "/v1/institution-commissions/${CID1}"
assert_status 200 "后台佣金详情"
assert_field id "$CID1" "佣金详情 ID"
python3 - "$BODY_FILE" "$O1" "$O1_FEE_ITEM" <<'PY' || fail "佣金详情字段异常"
import json, sys
c = json.load(open(sys.argv[1], encoding="utf-8"))
assert c["id"] and c["orderId"] == sys.argv[2] and c["orderItemId"] == sys.argv[3], c
assert int(c["baseAmount"]) == 12345 and int(c["commissionAmount"]) == 3086, c
PY
jar_call "$JAR" GET "/v1/institution-commissions/not-a-uuid"
assert_status 400 "非法佣金 ID"
assert_reason INVALID_INSTITUTION_COMMISSION_ID "非法佣金 ID"
jar_call "$JAR" GET "/v1/institution-commissions/01920000-0000-7000-8000-000000009999"
assert_status 404 "佣金不存在"
assert_reason INSTITUTION_COMMISSION_NOT_FOUND "佣金不存在"
jar_call "$JAR" GET "/v1/institution-commissions?status=bogus"
assert_status 400 "非法状态筛选"
assert_reason INVALID_INSTITUTION_COMMISSION_PARAMETER "非法状态筛选"
jar_call "$JAR" GET "/v1/institution-commissions?order_id=not-a-uuid"
assert_status 400 "非法订单 ID 筛选"
assert_reason INVALID_ORDER_ID "非法订单 ID 筛选"
# 机构 Bearer 不可访问后台佣金接口
bearer_call GET "/v1/institution-commissions" "$INST_TOKEN"
assert_status 401 "机构 Bearer 访问后台佣金列表"
pass "后台佣金列表筛选/分页/详情/参数校验与鉴权正常"

# 11. 数据库结构、索引、CHECK 约束、落库数据与结构化日志校验
python3 - "$DB_FILE" "$I1" "$I2" "$A1" "$A2" "$A6" "$A5" "$E1" "$O1" "$O2" "$O5" "$O6" "$O1_FEE_ITEM" <<'PY' || fail "数据库结构与数据校验失败"
import json, sqlite3, sys, uuid
(db, i1, i2, a1, a2, a6, a5, e1, o1, o2, o5, o6, o1_fee_item) = sys.argv[1:14]
con = sqlite3.connect(db)

tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "institution_commissions" in tables, tables

cols = [c[1] for c in con.execute('pragma table_info("institution_commissions")')]
for c in (
    "id", "institution_id", "attribution_id", "event_id", "registration_id", "order_id",
    "order_item_id", "player_name_snapshot", "base_amount", "commission_rate",
    "commission_amount", "reversed_amount", "status", "settled_at", "canceled_at",
    "cancel_reason", "created_at", "updated_at",
):
    assert c in cols, cols

idx = {r[0]: (r[1] or "") for r in con.execute(
    "select name, sql from sqlite_master where type='index' and tbl_name='institution_commissions'")}
uq = idx.get("uq_institution_commissions_order_item", "")
assert "UNIQUE" in uq.upper() and "order_item_id" in uq, (uq, idx.keys())
assert "idx_institution_commissions_institution_status" in idx, idx.keys()
assert "idx_institution_commissions_event_status" in idx, idx.keys()
assert "institution_id" in idx["idx_institution_commissions_institution_status"].lower(), idx
assert "event_id" in idx["idx_institution_commissions_event_status"].lower(), idx

table_sql = con.execute(
    "select sql from sqlite_master where type='table' and name='institution_commissions'").fetchone()[0]
upper = table_sql.upper()
assert "CHECK" in upper and "10000" in upper and "BASE_AMOUNT >= 0" in upper and "REVERSED_AMOUNT" in upper, table_sql
for status in ("pending", "settled", "canceled", "partially_reversed", "reversed"):
    assert status in table_sql, table_sql

rows = con.execute(
    "select id, institution_id, attribution_id, event_id, registration_id, order_id, order_item_id, "
    "player_name_snapshot, base_amount, commission_rate, commission_amount, reversed_amount, status, "
    "settled_at, canceled_at, cancel_reason from institution_commissions").fetchall()
assert len(rows) == 5, rows
by_order = {}
for r in rows:
    by_order.setdefault(r[5], []).append(r)

assert len(by_order[o1]) == 1, by_order[o1]
c1 = by_order[o1][0]
assert c1[1] == i1 and c1[2] == a1 and c1[3] == e1, c1
assert c1[6] == o1_fee_item and c1[7] == "张小雨", c1
assert (c1[8], c1[9], c1[10], c1[11], c1[12]) == (12345, 2500, 3086, 0, "pending"), c1
assert c1[13] is None and c1[14] is None and c1[15] is None, c1
assert len(by_order[o2]) == 1 and by_order[o2][0][2] == a2, by_order[o2]
assert (by_order[o2][0][8], by_order[o2][0][9], by_order[o2][0][10]) == (98000, 1500, 14700), by_order[o2]
assert len(by_order[o5]) == 2, by_order[o5]
assert sorted(r[8] for r in by_order[o5]) == [5000, 10000], by_order[o5]
assert len(by_order[o6]) == 1 and by_order[o6][0][2] == a5, by_order[o6]
assert by_order[o6][0][7] == "钱七" and by_order[o6][0][10] == 12500, by_order[o6]

def expect_integrity_error(sql, params=()):
    try:
        con.execute(sql, params)
        con.commit()
    except sqlite3.IntegrityError:
        con.rollback()
        return
    raise AssertionError("期望数据库约束拒绝: " + sql)

insert_sql = (
    "insert into institution_commissions (id, institution_id, attribution_id, event_id, order_id, order_item_id, "
    "base_amount, commission_rate, commission_amount, reversed_amount, status, created_at, updated_at) "
    "values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)"
)
def args(**kw):
    base = {
        "order_item_id": str(uuid.uuid4()),
        "base_amount": 1000, "commission_rate": 1000, "commission_amount": 100,
        "reversed_amount": 0, "status": "pending",
    }
    base.update(kw)
    return (
        str(uuid.uuid4()), i1, a1, e1, str(uuid.uuid4()),
        base["order_item_id"], base["base_amount"], base["commission_rate"],
        base["commission_amount"], base["reversed_amount"], base["status"],
    )

# 唯一 order_item_id
expect_integrity_error(insert_sql, args(order_item_id=o1_fee_item))
# CHECK: rate 范围
expect_integrity_error(insert_sql, args(commission_rate=-1))
expect_integrity_error(insert_sql, args(commission_rate=10001))
# CHECK: base / commission 非负
expect_integrity_error(insert_sql, args(base_amount=-1))
expect_integrity_error(insert_sql, args(commission_amount=-1))
# CHECK: 0 <= reversed <= commission
expect_integrity_error(insert_sql, args(reversed_amount=-1))
expect_integrity_error(insert_sql, args(reversed_amount=101))
# CHECK: 状态枚举
expect_integrity_error(insert_sql, args(status="bogus"))

# 查询接口不写 admin_logs
log_count = con.execute(
    "select count(*) from admin_logs where action like '%commission%' or target_type like '%commission%'").fetchone()[0]
assert log_count == 0, log_count
PY
pass "数据库表结构、唯一索引、CHECK 约束与落库数据校验通过"

grep -q "commission.accrued" "$TMP_DIR/server.log" || fail "服务日志应包含结构化业务日志 commission.accrued"
pass "结构化业务日志 commission.accrued 已输出"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
