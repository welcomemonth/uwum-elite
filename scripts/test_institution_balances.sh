#!/usr/bin/env bash
# 机构余额与余额流水（institution_balances / institution_balance_logs）流程测试脚本
# 覆盖：佣金计提同事务写 pending 余额与 commission 流水 -> 后台余额列表/详情/流水筛选分页 ->
#       手工调账 adjust（幂等键重放、审计日志、负向调整透支保护与参数校验）->
#       CHECK 约束/索引/唯一幂等键/前后桶恒等式与落库数据校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18108}"
GRPC_PORT="${GRPC_PORT:-19108}"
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
http_call POST /v1/admins/create '{"admin":{"username":"cs08","password":"Init@12345","role":"cs","name":"客服小顾"}}'
assert_status 200 "创建客服账号"
login_jar "$CS_JAR" cs08 "Init@12345"
assert_status 200 "客服登录"

# 3. 鉴权：未登录 401、客服 403、机构 Bearer 401
for path in "/v1/institution-balances" "/v1/institution-balance-logs" \
  "/v1/institution-balances/01920000-0000-7000-8000-000000000001"; do
  http_call GET "$path" "" 0
  assert_status 401 "未登录访问 ${path}"
  assert_reason UNAUTHENTICATED "未登录访问 ${path}"
  jar_call "$CS_JAR" GET "$path"
  assert_status 403 "客服访问 ${path}"
  assert_reason PERMISSION_DENIED "客服访问 ${path}"
done
jar_call "$CS_JAR" POST "/v1/institution-balances/01920000-0000-7000-8000-000000000001/adjust" \
  '{"available_delta":100,"remark":"越权"}'
assert_status 403 "客服调账"
assert_reason PERMISSION_DENIED "客服调账"
pass "未登录 401 与客服 403 鉴权正常"

# 4. 基础数据：机构、账号、赛事、选手、报名、归属
http_call POST /v1/institutions '{"name":"余额机构甲","referral_code":"BAL-A1","commission_rate":1000}'
assert_status 200 "创建余额机构甲"
I1="$(json_field id)"
http_call POST /v1/institutions '{"name":"余额机构乙","referral_code":"BAL-B1","commission_rate":1000}'
assert_status 200 "创建余额机构乙"
I2="$(json_field id)"
http_call POST /v1/institutions '{"name":"余额机构丙","referral_code":"BAL-C1","commission_rate":1000}'
assert_status 200 "创建余额机构丙（无余额）"
I3="$(json_field id)"
for inst in "$I1" "$I2" "$I3"; do
  http_call POST "/v1/institutions/${inst}/status" '{"status":"active"}'
  assert_status 200 "审核通过机构 ${inst}"
done
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${I1}\",\"login_phone\":\"13800138108\",\"password\":\"Init@12345\",\"display_name\":\"甲操作员\"}}"
assert_status 200 "创建机构甲账号"
inst_login "13800138108" "Init@12345"
assert_status 200 "机构甲登录"
INST_TOKEN="$(json_field token)"
bearer_call GET "/v1/institution-balances" "$INST_TOKEN"
assert_status 401 "机构 Bearer 访问后台余额列表"
bearer_call GET "/v1/institution-balance-logs" "$INST_TOKEN"
assert_status 401 "机构 Bearer 访问后台流水列表"

SEASON_ID="01920000-0000-7000-8000-00000000c08c"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 余额测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事"
E1="$(json_field id)"
http_call POST "/v1/events/${E1}/groups" '{"level":"U11","dance_type":"classical","quota":50}'
assert_status 200 "创建组别"
G1="$(json_field id)"
http_call POST "/v1/events/${E1}/publish" '{}'
assert_status 200 "发布赛事"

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
pay_order() {
  local order="$1" amount="$2" tx_id="$3"
  http_call POST /v1/payments/notify "{\"order_id\":\"${order}\",\"transaction_id\":\"${tx_id}\",\"amount\":${amount},\"status\":\"success\"}"
  assert_status 200 "支付成功回调 ${tx_id}"
}

P1="$(create_player "张小雨" "110101201401011238")"
P2="$(create_player "李明" "110101201402021238")"
R1="$(create_registration "$P1")"
R2="$(create_registration "$P2")"
assign_attribution "$P1" "$I1" >/dev/null
assign_attribution "$P2" "$I2" >/dev/null

http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${R1}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建订单 O1"
O1="$(json_field id)"
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${R2}\",\"name_snapshot\":\"报名费\",\"unit_price\":50000,\"quantity\":1}]}"
assert_status 200 "创建订单 O2"
O2="$(json_field id)"
pay_order "$O1" 98000 "4200008001"
pay_order "$O2" 50000 "4200008002"

jar_call "$JAR" GET "/v1/institution-commissions?order_id=${O1}"
assert_status 200 "查询 O1 佣金"
CID1="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1, items
assert int(items[0]["commissionAmount"]) == 9800, items[0]
print(items[0]["id"])
PY
)"

# 5. 后台余额列表/详情：支付计佣同事务写入 pending 余额与 commission 流水
jar_call "$JAR" GET "/v1/institution-balances?order_by=created_at%20asc"
assert_status 200 "后台余额列表"
python3 - "$BODY_FILE" "$I1" "$I2" "$I3" <<'PY' || fail "后台余额列表内容异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("balances") or []
assert len(items) == 2, items
by_inst = {x["institutionId"]: x for x in items}
assert sys.argv[2] in by_inst and sys.argv[3] in by_inst and sys.argv[4] not in by_inst, by_inst.keys()
a = by_inst[sys.argv[2]]
b = by_inst[sys.argv[3]]
assert int(a["pendingAmount"]) == 9800 and int(a["availableAmount"]) == 0, a
assert int(a["withdrawingAmount"]) == 0 and int(a["totalEarned"]) == 0 and int(a["totalWithdrawn"]) == 0, a
assert int(b["pendingAmount"]) == 5000 and int(b["availableAmount"]) == 0, b
assert a.get("createdAt") and a.get("updatedAt"), a
PY

jar_call "$JAR" GET "/v1/institution-balances/${I1}"
assert_status 200 "查询机构甲余额详情"
python3 - "$BODY_FILE" "$I1" <<'PY' || fail "余额详情字段异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert b["institutionId"] == sys.argv[2], b
assert int(b["pendingAmount"]) == 9800 and int(b["availableAmount"]) == 0, b
assert int(b["withdrawingAmount"]) == 0 and int(b["totalEarned"]) == 0 and int(b["totalWithdrawn"]) == 0, b
PY
jar_call "$JAR" GET "/v1/institution-balances/${I3}"
assert_status 404 "无余额机构详情"
assert_reason INSTITUTION_BALANCE_NOT_FOUND "无余额机构详情"
jar_call "$JAR" GET "/v1/institution-balances/not-a-uuid"
assert_status 400 "非法机构 ID 查询余额"
assert_reason INVALID_INSTITUTION_ID "非法机构 ID 查询余额"

jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=commission"
assert_status 200 "按机构与类型查询 commission 流水"
python3 - "$BODY_FILE" "$I1" "$CID1" <<'PY' || fail "commission 流水内容异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
l = logs[0]
assert l["institutionId"] == sys.argv[2] and l["type"] == "commission", l
assert int(l["amount"]) == 9800, l
assert int(l["pendingBefore"]) == 0 and int(l["pendingAfter"]) == 9800, l
assert int(l["availableBefore"]) == 0 and int(l["availableAfter"]) == 0, l
assert int(l["withdrawingBefore"]) == 0 and int(l["withdrawingAfter"]) == 0, l
assert l["refType"] == "commission" and l["refId"] == sys.argv[3], l
assert l["idempotencyKey"] == "commission:" + sys.argv[3], l
assert not l.get("operatorAdminId") and not l.get("remark"), l
assert l.get("createdAt"), l
PY
pass "支付计佣同事务写入 pending 余额与 commission 流水正常"

# 6. 后台手工调账 adjust：正向、幂等重放、审计、负向防透支与校验
ADJ_BODY="{\"available_delta\":5000,\"remark\":\"线下补录\",\"idempotency_key\":\"adj-test-1\"}"
jar_call "$JAR" POST "/v1/institution-balances/${I1}/adjust" "$ADJ_BODY"
assert_status 200 "机构甲手工调账 +5000 可提现"
FIRST_ADJ_LOG_ID="$(python3 - "$BODY_FILE" "$I1" "$ADMIN_ID" <<'PY' || fail "调账响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("balance") and d.get("log"), d
assert d.get("idempotentReplay") in (False, None), d
b = d["balance"]
l = d["log"]
assert b["institutionId"] == sys.argv[2], b
assert int(b["pendingAmount"]) == 9800 and int(b["availableAmount"]) == 5000, b
assert int(b["withdrawingAmount"]) == 0, b
assert l["type"] == "adjust" and int(l["amount"]) == 5000, l
assert int(l["pendingBefore"]) == 9800 and int(l["pendingAfter"]) == 9800, l
assert int(l["availableBefore"]) == 0 and int(l["availableAfter"]) == 5000, l
assert l["refType"] == "admin" and not l.get("refId"), l
assert l["idempotencyKey"] == "adj-test-1", l
assert l["operatorAdminId"] == sys.argv[3], l
assert l["remark"] == "线下补录", l
print(l["id"])
PY
)"

# 幂等重放：不重复动账、不写审计，返回已有流水
jar_call "$JAR" POST "/v1/institution-balances/${I1}/adjust" "$ADJ_BODY"
assert_status 200 "调账幂等重放"
python3 - "$BODY_FILE" "$FIRST_ADJ_LOG_ID" <<'PY' || fail "调账幂等重放异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("idempotentReplay") is True, d
assert d["log"]["id"] == sys.argv[2], d
assert int(d["balance"]["availableAmount"]) == 5000, d
PY

# 负向调账透支保护
jar_call "$JAR" POST "/v1/institution-balances/${I1}/adjust" \
  '{"available_delta":-5001,"remark":"超额扣减"}'
assert_status 400 "可提现超额扣减"
assert_reason INSTITUTION_BALANCE_INSUFFICIENT "可提现超额扣减"
jar_call "$JAR" POST "/v1/institution-balances/${I1}/adjust" \
  '{"pending_delta":-9801,"remark":"超额扣待结算"}'
assert_status 400 "未结算超额扣减"
assert_reason INSTITUTION_BALANCE_INSUFFICIENT "未结算超额扣减"
jar_call "$JAR" POST "/v1/institution-balances/${I1}/adjust" \
  '{"withdrawing_delta":-1,"remark":"超额扣提现中"}'
assert_status 400 "提现中超额扣减"
assert_reason INSTITUTION_BALANCE_INSUFFICIENT "提现中超额扣减"

# 合法负向调账
jar_call "$JAR" POST "/v1/institution-balances/${I1}/adjust" \
  '{"pending_delta":-800,"remark":"冲减历史佣金"}'
assert_status 200 "合法扣减 pending 800"
python3 - "$BODY_FILE" <<'PY' || fail "负向调账响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(d["balance"]["pendingAmount"]) == 9000 and int(d["balance"]["availableAmount"]) == 5000, d
l = d["log"]
assert int(l["amount"]) == 800 and int(l["pendingBefore"]) == 9800 and int(l["pendingAfter"]) == 9000, l
assert l["idempotencyKey"].startswith("adjust:"), l
assert l["remark"] == "冲减历史佣金", l
PY

# 参数校验
jar_call "$JAR" POST "/v1/institution-balances/${I1}/adjust" '{"available_delta":100}'
assert_status 400 "调账缺少备注"
assert_reason INVALID_INSTITUTION_BALANCE_PARAMETER "调账缺少备注"
jar_call "$JAR" POST "/v1/institution-balances/${I1}/adjust" '{"remark":"无增量"}'
assert_status 400 "调账无增量"
assert_reason INVALID_INSTITUTION_BALANCE_PARAMETER "调账无增量"
jar_call "$JAR" GET "/v1/institution-balance-logs?type=bogus"
assert_status 400 "非法流水类型筛选"
assert_reason INVALID_INSTITUTION_BALANCE_PARAMETER "非法流水类型筛选"
jar_call "$JAR" GET "/v1/institution-balance-logs?ref_type=bogus"
assert_status 400 "非法关联类型筛选"
assert_reason INVALID_INSTITUTION_BALANCE_PARAMETER "非法关联类型筛选"
jar_call "$JAR" GET "/v1/institution-balance-logs?ref_id=not-a-uuid"
assert_status 400 "非法关联 ID 筛选"
assert_reason INVALID_INSTITUTION_BALANCE_PARAMETER "非法关联 ID 筛选"
pass "调账、幂等重放、审计、透支保护与参数校验正常"

# 7. 流水筛选/排序/分页与 AIP filter
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=adjust&order_by=created_at%20asc"
assert_status 200 "按机构与类型查询 adjust 流水"
python3 - "$BODY_FILE" <<'PY' || fail "adjust 流水筛选异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 2, logs
assert [int(l["amount"]) for l in logs] == [5000, 800], logs
assert all(l["type"] == "adjust" and l["refType"] == "admin" for l in logs), logs
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&ref_type=commission"
assert_status 200 "按关联类型查询 commission 流水"
python3 - "$BODY_FILE" <<'PY' || fail "ref_type 筛选异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1 and logs[0]["type"] == "commission", logs
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?ref_id=${CID1}"
assert_status 200 "按关联佣金 ID 查询流水"
python3 - "$BODY_FILE" "$CID1" <<'PY' || fail "ref_id 筛选异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1 and logs[0]["refId"] == sys.argv[2], logs
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I2}"
assert_status 200 "按机构乙查询流水"
python3 - "$BODY_FILE" "$I2" <<'PY' || fail "机构乙流水筛选异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1 and logs[0]["institutionId"] == sys.argv[2], logs
assert int(logs[0]["amount"]) == 5000 and logs[0]["type"] == "commission", logs
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?filter=type%3D%22adjust%22%20AND%20institution_id%3D%22${I1}%22"
assert_status 200 "AIP filter 查询 adjust 流水"
python3 - "$BODY_FILE" <<'PY' || fail "AIP filter 查询异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 2, logs
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&page_size=1&order_by=created_at%20asc"
assert_status 200 "流水分页第一页"
FIRST_LOG_ID="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
logs = d.get("logs") or []
assert len(logs) == 1, logs
assert d.get("nextPageToken"), d
print(logs[0]["id"])
PY
)"
NEXT_TOKEN="$(json_field nextPageToken)"
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&page_size=1&order_by=created_at%20asc&page_token=${NEXT_TOKEN}"
assert_status 200 "流水分页第二页"
python3 - "$BODY_FILE" "$FIRST_LOG_ID" <<'PY' || fail "流水分页第二页异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
logs = d.get("logs") or []
assert len(logs) == 1, logs
assert logs[0]["id"] != sys.argv[2], logs
PY
jar_call "$JAR" GET "/v1/institution-balances?filter=institution_id%3D%22${I2}%22"
assert_status 200 "余额 AIP filter 查询"
python3 - "$BODY_FILE" "$I2" <<'PY' || fail "余额 AIP filter 查询异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("balances") or []
assert len(items) == 1 and items[0]["institutionId"] == sys.argv[2], items
PY
jar_call "$JAR" GET "/v1/institution-balances?page_size=1&order_by=created_at%20asc"
assert_status 200 "余额分页第一页"
python3 - "$BODY_FILE" <<'PY' || fail "余额分页第一页异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("balances") or []) == 1 and d.get("nextPageToken"), d
PY
wallet_next="$(json_field nextPageToken)"
jar_call "$JAR" GET "/v1/institution-balances?page_size=1&order_by=created_at%20asc&page_token=${wallet_next}"
assert_status 200 "余额分页第二页"
python3 - "$BODY_FILE" <<'PY' || fail "余额分页第二页异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("balances") or []) == 1, d
PY
pass "后台余额与流水筛选/排序/分页与 AIP filter 正常"

# 8. 数据库表结构、CHECK/唯一约束、落库数据与审计日志校验
python3 - "$DB_FILE" "$I1" "$I2" "$CID1" "$ADMIN_ID" "$FIRST_ADJ_LOG_ID" <<'PY' || fail "数据库结构与数据校验失败"
import json, sqlite3, sys, uuid
(db, i1, i2, cid1, admin_id, first_adj_log_id) = sys.argv[1:7]
con = sqlite3.connect(db)

tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "institution_balances" in tables and "institution_balance_logs" in tables, tables

bal_cols = [c[1] for c in con.execute('pragma table_info("institution_balances")')]
for c in (
    "institution_id", "pending_amount", "available_amount", "withdrawing_amount",
    "total_earned", "total_withdrawn", "created_at", "updated_at",
):
    assert c in bal_cols, bal_cols
assert "id" not in bal_cols, bal_cols
bal_sql = con.execute("select sql from sqlite_master where type='table' and name='institution_balances'").fetchone()[0]
upper_bal = bal_sql.upper()
assert "CHECK" in upper_bal and "PENDING_AMOUNT >= 0" in upper_bal and "WITHDRAWING_AMOUNT >= 0" in upper_bal, bal_sql
assert "PRIMARY KEY" in upper_bal and "INSTITUTION_ID" in upper_bal, bal_sql

log_cols = [c[1] for c in con.execute('pragma table_info("institution_balance_logs")')]
for c in (
    "id", "institution_id", "type", "amount", "pending_before", "pending_after",
    "available_before", "available_after", "withdrawing_before", "withdrawing_after",
    "ref_type", "ref_id", "idempotency_key", "operator_admin_id", "remark", "created_at",
):
    assert c in log_cols, log_cols
assert "updated_at" not in log_cols, log_cols
log_sql = con.execute("select sql from sqlite_master where type='table' and name='institution_balance_logs'").fetchone()[0]
upper_log = log_sql.upper()
assert "CHECK" in upper_log and "AMOUNT > 0" in upper_log, log_sql
for typ in ("commission", "settle", "commission_cancel", "commission_reverse",
            "withdraw_freeze", "withdraw_success", "withdraw_unfreeze", "adjust"):
    assert typ in log_sql, log_sql
for ref_type in ("commission", "withdrawal", "admin"):
    assert ref_type in log_sql, log_sql

idx = {r[0]: (r[1] or "") for r in con.execute(
    "select name, sql from sqlite_master where type='index' and tbl_name='institution_balance_logs'")}
uq_exists = any("UNIQUE" in sql.upper() and "IDEMPOTENCY_KEY" in sql.upper() for sql in idx.values())
assert uq_exists, idx
assert "idx_institution_balance_logs_institution_created" in idx, idx.keys()
assert "idx_institution_balance_logs_ref" in idx, idx.keys()
assert "institution_id" in idx["idx_institution_balance_logs_institution_created"].lower(), idx
assert "ref_type" in idx["idx_institution_balance_logs_ref"].lower(), idx

bals = {r[0]: r for r in con.execute(
    "select institution_id, pending_amount, available_amount, withdrawing_amount, total_earned, total_withdrawn from institution_balances")}
assert set(bals) == {i1, i2}, bals
assert bals[i1][1:] == (9000, 5000, 0, 0, 0), bals[i1]
assert bals[i2][1:] == (5000, 0, 0, 0, 0), bals[i2]

logs = con.execute(
    "select id, institution_id, type, amount, pending_before, pending_after, available_before, "
    "available_after, withdrawing_before, withdrawing_after, ref_type, ref_id, idempotency_key, "
    "operator_admin_id, remark from institution_balance_logs order by created_at asc, id asc").fetchall()
assert len(logs) == 4, logs
keys = [r[12] for r in logs]
assert len(set(keys)) == len(keys), keys
assert "commission:" + cid1 in keys, keys
assert "adj-test-1" in keys, keys
by_key = {r[12]: r for r in logs}

c1 = by_key["commission:" + cid1]
assert c1[1] == i1 and c1[2] == "commission" and c1[3] == 9800, c1
assert c1[4:10] == (0, 9800, 0, 0, 0, 0), c1
assert c1[10] == "commission" and c1[11] == cid1 and c1[13] is None and c1[14] is None, c1

a1 = by_key["adj-test-1"]
assert a1[0] == first_adj_log_id and a1[1] == i1 and a1[2] == "adjust" and a1[3] == 5000, a1
assert a1[4:10] == (9800, 9800, 0, 5000, 0, 0), a1
assert a1[10] == "admin" and a1[11] is None and a1[13] == admin_id and a1[14] == "线下补录", a1

# 负向调账（自动生成幂等键）
rest = [r for r in logs if r[12] not in ("commission:" + cid1, "adj-test-1")]
assert len(rest) == 2, rest
neg = [r for r in rest if r[1] == i1][0]
assert neg[2] == "adjust" and neg[3] == 800 and neg[12].startswith("adjust:"), neg
assert neg[4:10] == (9800, 9000, 5000, 5000, 0, 0), neg
assert neg[13] == admin_id and neg[14] == "冲减历史佣金", neg
other = [r for r in rest if r[1] == i2][0]
assert other[2] == "commission" and other[3] == 5000 and other[12].startswith("commission:"), other
assert other[4:10] == (0, 5000, 0, 0, 0, 0), other

# 每条流水满足 before 与上一条 after 连续、after 与最终余额一致
for inst in (i1, i2):
    inst_logs = [r for r in logs if r[1] == inst]
    pb = ab = wb = 0
    for r in inst_logs:
        assert r[4] == pb and r[6] == ab and r[8] == wb, (r, pb, ab, wb)
        pb, ab, wb = r[5], r[7], r[9]
    assert (pb, ab, wb) == bals[inst][1:4], (inst, pb, ab, wb, bals[inst])

def expect_integrity_error(sql, params=()):
    try:
        con.execute(sql, params)
        con.commit()
    except sqlite3.IntegrityError:
        con.rollback()
        return
    raise AssertionError("期望数据库约束拒绝: " + sql)

# 幂等键唯一
expect_integrity_error(
    "insert into institution_balance_logs (id, institution_id, type, amount, pending_before, pending_after, "
    "available_before, available_after, withdrawing_before, withdrawing_after, idempotency_key, created_at) "
    "values (?, ?, 'commission', 100, 0, 0, 0, 0, 0, 0, ?, CURRENT_TIMESTAMP)",
    (str(uuid.uuid4()), i1, "adj-test-1"))
# CHECK：余额桶非负（available 允许为负）
expect_integrity_error(
    "insert into institution_balances (institution_id, pending_amount, available_amount, withdrawing_amount, "
    "total_earned, total_withdrawn, created_at, updated_at) values (?, -1, 0, 0, 0, 0, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)",
    (str(uuid.uuid4()),))
expect_integrity_error(
    "insert into institution_balances (institution_id, pending_amount, available_amount, withdrawing_amount, "
    "total_earned, total_withdrawn, created_at, updated_at) values (?, 0, 0, -1, 0, 0, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)",
    (str(uuid.uuid4()),))
# CHECK：流水 amount > 0、类型枚举、ref_type 枚举
expect_integrity_error(
    "insert into institution_balance_logs (id, institution_id, type, amount, pending_before, pending_after, "
    "available_before, available_after, withdrawing_before, withdrawing_after, idempotency_key, created_at) "
    "values (?, ?, 'commission', 0, 0, 0, 0, 0, 0, 0, ?, CURRENT_TIMESTAMP)",
    (str(uuid.uuid4()), i1, "k-zero"))
expect_integrity_error(
    "insert into institution_balance_logs (id, institution_id, type, amount, pending_before, pending_after, "
    "available_before, available_after, withdrawing_before, withdrawing_after, idempotency_key, created_at) "
    "values (?, ?, 'bogus', 100, 0, 0, 0, 0, 0, 0, ?, CURRENT_TIMESTAMP)",
    (str(uuid.uuid4()), i1, "k-bogus-type"))
expect_integrity_error(
    "insert into institution_balance_logs (id, institution_id, type, amount, pending_before, pending_after, "
    "available_before, available_after, withdrawing_before, withdrawing_after, ref_type, idempotency_key, created_at) "
    "values (?, ?, 'adjust', 100, 0, 0, 0, 0, 0, 0, 'bogus', ?, CURRENT_TIMESTAMP)",
    (str(uuid.uuid4()), i1, "k-bogus-ref"))

# 调账审计日志：仅 2 次成功新建调账写审计（重放与失败均不写），且包含操作人/目标/详情
rows = con.execute(
    "select admin_id, action, target_type, target_id, detail from admin_logs "
    "where action = 'admin.institution_balance.adjust'").fetchall()
assert len(rows) == 2, rows
for r in rows:
    assert r[0] == admin_id and r[2] == "institution_balance" and r[3] == i1, r
detail = json.loads(rows[0][4])
assert detail["institution_id"] == i1 and detail["type"] == "adjust", detail
assert detail["amount"] in (5000, 800), detail
assert "idempotency_key" in detail and "pending_before" in detail and "available_after" in detail, detail
assert con.execute("select count(*) from admin_logs where action like '%balance%' and action != 'admin.institution_balance.adjust'").fetchone()[0] == 0
PY
pass "数据库表结构、CHECK/唯一约束、流水恒等式与落库数据校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
