#!/usr/bin/env bash
# 机构提现（T10）流程测试脚本
# 覆盖：提交（余额不足拒绝、request_id 幂等、冻结 + withdraw_freeze 流水、未核验账户拒绝）->
#       机构端列表/详情与越权隔离 -> 后台同意/驳回（解冻）-> 打款成功/失败（手续费 actual_amount=amount-fee）->
#       失败重试复用 wx_transfer_no 并重新冻结 -> 对公渠道打款 -> 审计日志与数据库约束/流水校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18110}"
GRPC_PORT="${GRPC_PORT:-19110}"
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

sql_run() {
  python3 - "$DB_FILE" "$@" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1], timeout=5)
con.execute(sys.argv[2], tuple(sys.argv[3:]))
con.commit()
con.close()
PY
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
http_call POST /v1/admins/create '{"admin":{"username":"cs10","password":"Init@12345","role":"cs","name":"客服小许"}}'
assert_status 200 "创建客服账号"
login_jar "$CS_JAR" cs10 "Init@12345"
assert_status 200 "客服登录"

# 机构端未登录 401
http_call POST /v1/institution/withdrawals '{"amount":100}' 0
assert_status 401 "未登录提交提现"
assert_reason UNAUTHENTICATED "未登录提交提现"
# 后台接口未登录 401 / 客服 403
http_call GET /v1/institution-withdrawals "" 0
assert_status 401 "未登录查询后台提现列表"
jar_call "$CS_JAR" GET /v1/institution-withdrawals
assert_status 403 "客服查询后台提现列表"
assert_reason PERMISSION_DENIED "客服查询后台提现列表"
jar_call "$CS_JAR" POST "/v1/institution-withdrawals/01920000-0000-7000-8000-000000000001/approve" '{}'
assert_status 403 "客服同意提现"
assert_reason PERMISSION_DENIED "客服同意提现"
pass "未登录 401 与客服 403 鉴权正常"

# 3. 基础数据：机构 + 账号 + 收款账户（未核验）+ 余额 + 手续费配置
http_call POST /v1/institutions '{"name":"提现测试机构甲","referral_code":"WD-A1","commission_rate":1000}'
assert_status 200 "创建机构甲"
I1="$(json_field id)"
http_call POST "/v1/institutions/${I1}/status" '{"status":"active"}'
assert_status 200 "审核机构甲"
http_call POST /v1/institutions '{"name":"提现测试机构乙","referral_code":"WD-B1","commission_rate":1000}'
assert_status 200 "创建机构乙"
I2="$(json_field id)"
http_call POST "/v1/institutions/${I2}/status" '{"status":"active"}'
assert_status 200 "审核机构乙"

http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${I1}\",\"login_phone\":\"13800138110\",\"password\":\"Init@12345\",\"display_name\":\"甲操作员\"}}"
assert_status 200 "创建机构甲账号"
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${I2}\",\"login_phone\":\"13800138111\",\"password\":\"Init@12345\",\"display_name\":\"乙操作员\"}}"
assert_status 200 "创建机构乙账号"
inst_login "13800138110" "Init@12345"
assert_status 200 "机构甲登录"
TOKEN1="$(json_field token)"
inst_login "13800138111" "Init@12345"
assert_status 200 "机构乙登录"
TOKEN2="$(json_field token)"

# 机构甲创建默认微信收款账户（未核验）
bearer_call POST /v1/institution/payout-accounts "$TOKEN1" \
  '{"account":{"channel":"wx_transfer","wx_app_id":"wx-app-110","wx_openid":"oUpF8uMuAJO_M2pxb1Q9zNjWeS6o","payee_name":"张三","is_default":true}}'
assert_status 200 "创建微信收款账户"
PAYOUT1="$(json_field id)"
# 初始化可提现余额 100000 分
jar_call "$JAR" POST "/v1/institution-balances/${I1}/adjust" \
  '{"available_delta":100000,"remark":"测试初始化余额"}'
assert_status 200 "初始化机构甲可提现余额"
# 配置提现手续费 200 分
sql_run "insert or replace into settings (key, value, created_at, updated_at) values (?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)" "withdrawal_fee" "200"

# 未核验收款账户不允许提现
bearer_call POST /v1/institution/withdrawals "$TOKEN1" '{"amount":5000,"request_id":"script-req-1"}'
assert_status 400 "未核验账户提交提现"
assert_reason INSTITUTION_PAYOUT_ACCOUNT_NOT_VERIFIED "未核验账户提交提现"
# 后台核验收款账户
jar_call "$JAR" POST "/v1/payout-accounts/${PAYOUT1}/verify" '{"verified":true}'
assert_status 200 "核验收款账户"
pass "基础数据与收款账户核验校验正常"

# 4. 提交提现：冻结 + 流水 + request_id 幂等 + 余额不足拒绝
bearer_call POST /v1/institution/withdrawals "$TOKEN1" \
  '{"amount":5000,"request_id":"script-req-1","remark":"首次提现"}'
assert_status 200 "提交提现 W1"
W1="$(json_field id)"
W1_NO="$(json_field withdrawalNo)"
W1_WX_NO="$(json_field wxTransferNo)"
python3 - "$BODY_FILE" "$I1" <<'PY' || fail "提现 W1 响应字段异常"
import json, sys
w = json.load(open(sys.argv[1], encoding="utf-8"))
assert w["id"] and w["institutionId"] == sys.argv[2], w
assert w["status"] == "pending", w
assert int(w["amount"]) == 5000 and int(w["fee"]) == 200 and int(w["actualAmount"]) == 4800, w
assert w["payoutChannel"] == "wx_transfer", w
assert w["payoutOpenidMasked"] and w["payoutOpenidMasked"] != "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o", w
assert w["payoutNameMasked"] and w["payoutNameMasked"] != "张三", w
assert "wx-app-110" in w.get("payoutInfo", ""), w
assert w["withdrawalNo"].startswith("WD") and w["wxTransferNo"].startswith("WX"), w
assert w["requestId"] == "script-req-1" and w["remark"] == "首次提现", w
assert int(w.get("attempts", 0)) == 0, w
PY
jar_call "$JAR" GET "/v1/institution-balances/${I1}"
python3 - "$BODY_FILE" <<'PY' || fail "提现冻结后余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["availableAmount"]) == 95000 and int(b["withdrawingAmount"]) == 5000, b
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=withdraw_freeze"
python3 - "$BODY_FILE" "$W1" <<'PY' || fail "withdraw_freeze 流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
l = logs[0]
assert int(l["amount"]) == 5000 and int(l["availableBefore"]) == 100000 and int(l["availableAfter"]) == 95000, l
assert int(l["withdrawingBefore"]) == 0 and int(l["withdrawingAfter"]) == 5000, l
assert l["refType"] == "withdrawal" and l["refId"] == sys.argv[2], l
assert l["idempotencyKey"] == "withdraw_freeze:" + sys.argv[2], l
PY

# request_id 幂等重放
bearer_call POST /v1/institution/withdrawals "$TOKEN1" '{"amount":5000,"request_id":"script-req-1"}'
assert_status 200 "request_id 幂等重放"
assert_field id "$W1" "幂等重放返回同一提现单"
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=withdraw_freeze"
python3 - "$BODY_FILE" <<'PY' || fail "幂等重放不应重复冻结"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
PY

# 余额不足拒绝且不残留提现单
bearer_call POST /v1/institution/withdrawals "$TOKEN1" '{"amount":200000,"request_id":"script-req-over"}'
assert_status 400 "余额不足提交提现"
assert_reason INSTITUTION_BALANCE_INSUFFICIENT "余额不足提交提现"
bearer_call GET "/v1/institution/withdrawals?filter=request_id%3D%22script-req-over%22" "$TOKEN1"
assert_status 200 "查询余额不足请求是否残留"
python3 - "$BODY_FILE" <<'PY' || fail "余额不足失败不应残留提现单"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("withdrawals") or []
assert len(items) == 0, items
PY
pass "提现提交、冻结流水、request_id 幂等与余额不足拒绝正常"

# 5. 机构端列表/详情与越权隔离
bearer_call GET /v1/institution/withdrawals "$TOKEN1"
assert_status 200 "机构甲查询本机构提现列表"
python3 - "$BODY_FILE" "$I1" <<'PY' || fail "机构端提现列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("withdrawals") or []
assert len(items) == 1 and items[0]["institutionId"] == sys.argv[2], items
PY
bearer_call GET "/v1/institution/withdrawals/${W1}" "$TOKEN1"
assert_status 200 "机构甲查询提现详情"
assert_field id "$W1" "机构端详情 ID"
# 机构乙不能查看机构甲的提现单
bearer_call GET "/v1/institution/withdrawals/${W1}" "$TOKEN2"
assert_status 404 "跨机构查询提现详情"
assert_reason INSTITUTION_WITHDRAWAL_NOT_FOUND "跨机构查询提现详情"
bearer_call GET /v1/institution/withdrawals "$TOKEN2"
assert_status 200 "机构乙查询本机构提现列表"
python3 - "$BODY_FILE" <<'PY' || fail "机构乙不应看到其他机构提现单"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("withdrawals") or []
assert len(items) == 0, items
PY
# 机构 Bearer 访问后台接口 401
bearer_call GET /v1/institution-withdrawals "$TOKEN1"
assert_status 401 "机构 Bearer 访问后台提现列表"
pass "机构端列表/详情与跨机构隔离正常"

# 6. 后台同意与打款成功（微信渠道）
jar_call "$JAR" POST "/v1/institution-withdrawals/${W1}/approve" '{}'
assert_status 200 "同意提现 W1"
python3 - "$BODY_FILE" "$ADMIN_ID" <<'PY' || fail "同意提现响应异常"
import json, sys
w = json.load(open(sys.argv[1], encoding="utf-8"))
assert w["status"] == "approved", w
assert w["approvedByAdminId"] == sys.argv[2] and w.get("approvedAt"), w
PY
jar_call "$JAR" POST "/v1/institution-withdrawals/${W1}/pay" '{}'
assert_status 200 "打款 W1 成功"
python3 - "$BODY_FILE" "$W1_WX_NO" <<'PY' || fail "打款成功响应异常"
import json, sys
w = json.load(open(sys.argv[1], encoding="utf-8"))
assert w["status"] == "paid", w
assert int(w["attempts"]) == 1 and w.get("paidAt"), w
assert w["wxTransferId"].startswith("mock-transfer-") and len(w["wxTransferId"]) > len("mock-transfer-"), w
assert not w.get("failReason"), w
PY
jar_call "$JAR" GET "/v1/institution-balances/${I1}"
python3 - "$BODY_FILE" <<'PY' || fail "W1 打款成功后余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["availableAmount"]) == 95000 and int(b["withdrawingAmount"]) == 0, b
assert int(b["totalWithdrawn"]) == 4800, b
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=withdraw_success"
python3 - "$BODY_FILE" "$W1" <<'PY' || fail "W1 withdraw_success 流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
l = logs[0]
assert int(l["amount"]) == 5000 and int(l["withdrawingBefore"]) == 5000 and int(l["withdrawingAfter"]) == 0, l
assert l["idempotencyKey"] == "withdraw_success:" + sys.argv[2], l
PY
jar_call "$JAR" POST "/v1/institution-withdrawals/${W1}/pay" '{}'
assert_status 400 "已支付提现单再次打款"
assert_reason INVALID_INSTITUTION_WITHDRAWAL_STATUS "已支付提现单再次打款"
pass "后台同意与微信渠道打款成功（actual_amount=amount-fee）正常"

# 7. 后台驳回解冻
bearer_call POST /v1/institution/withdrawals "$TOKEN1" '{"amount":3000,"request_id":"script-req-2"}'
assert_status 200 "提交提现 W2"
W2="$(json_field id)"
jar_call "$JAR" POST "/v1/institution-withdrawals/${W2}/reject" '{"reject_reason":"  "}'
assert_status 400 "驳回原因为空"
assert_reason INVALID_INSTITUTION_WITHDRAWAL_PARAMETER "驳回原因为空"
jar_call "$JAR" POST "/v1/institution-withdrawals/${W2}/reject" '{"reject_reason":"账户信息有误"}'
assert_status 200 "驳回提现 W2"
python3 - "$BODY_FILE" <<'PY' || fail "驳回响应异常"
import json, sys
w = json.load(open(sys.argv[1], encoding="utf-8"))
assert w["status"] == "rejected" and w["rejectReason"] == "账户信息有误", w
PY
jar_call "$JAR" GET "/v1/institution-balances/${I1}"
python3 - "$BODY_FILE" <<'PY' || fail "驳回后余额未解冻"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["availableAmount"]) == 95000 and int(b["withdrawingAmount"]) == 0, b
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=withdraw_unfreeze"
python3 - "$BODY_FILE" "$W2" <<'PY' || fail "驳回解冻流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
l = logs[0]
assert int(l["amount"]) == 3000 and int(l["availableBefore"]) == 92000 and int(l["availableAfter"]) == 95000, l
assert l["idempotencyKey"] == "withdraw_unfreeze:" + sys.argv[2], l
PY
jar_call "$JAR" POST "/v1/institution-withdrawals/${W2}/pay" '{}'
assert_status 400 "已驳回提现单不可打款"
assert_reason INVALID_INSTITUTION_WITHDRAWAL_STATUS "已驳回提现单不可打款"
pass "后台驳回提现与资金解冻正常"

# 8. 打款失败解冻 -> 重试复用同一 wx_transfer_no 成功
# 新增默认微信收款账户（openid 以 fail_once 开头：同一单号首次 FAIL、重试 SUCCESS）
bearer_call POST /v1/institution/payout-accounts "$TOKEN1" \
  '{"account":{"channel":"wx_transfer","wx_app_id":"wx-app-110","wx_openid":"fail_once_openid_123456","payee_name":"李四","is_default":true}}'
assert_status 200 "创建失败重试收款账户"
PAYOUT2="$(json_field id)"
jar_call "$JAR" POST "/v1/payout-accounts/${PAYOUT2}/verify" '{"verified":true}'
assert_status 200 "核验失败重试收款账户"

bearer_call POST /v1/institution/withdrawals "$TOKEN1" '{"amount":10000,"request_id":"script-req-3"}'
assert_status 200 "提交提现 W3"
W3="$(json_field id)"
W3_WX_NO="$(json_field wxTransferNo)"
jar_call "$JAR" POST "/v1/institution-withdrawals/${W3}/approve" '{}'
assert_status 200 "同意提现 W3"
jar_call "$JAR" POST "/v1/institution-withdrawals/${W3}/pay" '{}'
assert_status 200 "打款 W3 首次失败"
python3 - "$BODY_FILE" <<'PY' || fail "首次打款失败响应异常"
import json, sys
w = json.load(open(sys.argv[1], encoding="utf-8"))
assert w["status"] == "failed", w
assert int(w["attempts"]) == 1 and w.get("failedAt") and w.get("failReason") and w.get("lastError"), w
PY
jar_call "$JAR" GET "/v1/institution-balances/${I1}"
python3 - "$BODY_FILE" <<'PY' || fail "首次打款失败后余额未解冻"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["availableAmount"]) == 95000 and int(b["withdrawingAmount"]) == 0, b
assert int(b["totalWithdrawn"]) == 4800, b
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=withdraw_unfreeze"
python3 - "$BODY_FILE" "$W3" <<'PY' || fail "打款失败解冻流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
l = [x for x in logs if x["idempotencyKey"] == "withdraw_unfreeze:" + sys.argv[2] + ":fail:1"]
assert len(l) == 1, logs
assert int(l[0]["amount"]) == 10000 and int(l[0]["availableBefore"]) == 85000 and int(l[0]["availableAfter"]) == 95000, l
PY
jar_call "$JAR" POST "/v1/institution-withdrawals/${W3}/retry" '{}'
assert_status 200 "重试打款 W3 成功"
python3 - "$BODY_FILE" "$W3_WX_NO" <<'PY' || fail "重试打款响应异常"
import json, sys
w = json.load(open(sys.argv[1], encoding="utf-8"))
assert w["status"] == "paid" and int(w["attempts"]) == 2 and w.get("paidAt"), w
assert w["wxTransferNo"] == sys.argv[2], w
assert w["wxTransferId"].startswith("mock-transfer-") and len(w["wxTransferId"]) > len("mock-transfer-"), w
assert not w.get("failReason") and not w.get("lastError"), w
PY
jar_call "$JAR" GET "/v1/institution-balances/${I1}"
python3 - "$BODY_FILE" <<'PY' || fail "重试成功后余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["availableAmount"]) == 85000 and int(b["withdrawingAmount"]) == 0, b
assert int(b["totalWithdrawn"]) == 14600, b
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=withdraw_freeze"
python3 - "$BODY_FILE" "$W3" <<'PY' || fail "重试重新冻结流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
l = [x for x in logs if x["idempotencyKey"] == "withdraw_freeze:" + sys.argv[2] + ":retry:2"]
assert len(l) == 1, logs
assert int(l[0]["amount"]) == 10000 and int(l[0]["availableBefore"]) == 95000 and int(l[0]["availableAfter"]) == 85000, l
PY
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=withdraw_success"
python3 - "$BODY_FILE" "$W3" <<'PY' || fail "重试成功流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
l = [x for x in logs if x["idempotencyKey"] == "withdraw_success:" + sys.argv[2]]
assert len(l) == 1, logs
assert int(l[0]["amount"]) == 10000, l
PY
jar_call "$JAR" POST "/v1/institution-withdrawals/${W3}/pay" '{}'
assert_status 400 "已支付重试提现单再次打款"
assert_reason INVALID_INSTITUTION_WITHDRAWAL_STATUS "已支付重试提现单再次打款"
pass "打款失败解冻、复用 wx_transfer_no 重试成功与流水正常"

# 9. 对公渠道提现：后台确认打款直接成功，payout_info 脱敏
bearer_call POST /v1/institution/payout-accounts "$TOKEN1" \
  '{"account":{"channel":"bank_transfer","payee_name":"王五","bank_name":"招商银行北京分行","bank_account":"6222021234567890123","bank_holder":"王五","is_default":true}}'
assert_status 200 "创建对公收款账户"
PAYOUT3="$(json_field id)"
jar_call "$JAR" POST "/v1/payout-accounts/${PAYOUT3}/verify" '{"verified":true}'
assert_status 200 "核验对公收款账户"
bearer_call POST /v1/institution/withdrawals "$TOKEN1" '{"amount":2000,"request_id":"script-req-4"}'
assert_status 200 "提交对公提现 W4"
W4="$(json_field id)"
python3 - "$BODY_FILE" <<'PY' || fail "对公提现快照/脱敏异常"
import json, sys
w = json.load(open(sys.argv[1], encoding="utf-8"))
assert w["payoutChannel"] == "bank_transfer", w
info = w.get("payoutInfo", "")
assert "6222021234567890123" not in info and "0123" in info, info
assert w["payoutNameMasked"] and w["payoutNameMasked"] != "王五", w
PY
jar_call "$JAR" POST "/v1/institution-withdrawals/${W4}/approve" '{}'
assert_status 200 "同意对公提现 W4"
jar_call "$JAR" POST "/v1/institution-withdrawals/${W4}/pay" '{}'
assert_status 200 "对公提现确认打款 W4"
assert_field status paid "对公提现打款状态"
jar_call "$JAR" GET "/v1/institution-balances/${I1}"
python3 - "$BODY_FILE" <<'PY' || fail "对公打款后余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["availableAmount"]) == 83000 and int(b["withdrawingAmount"]) == 0, b
assert int(b["totalWithdrawn"]) == 16400, b
PY
pass "对公渠道提现与快照脱敏正常"

# 10. 后台列表筛选/分页与详情
jar_call "$JAR" GET "/v1/institution-withdrawals?institution_id=${I1}&status=paid"
assert_status 200 "后台按机构与状态筛选提现列表"
python3 - "$BODY_FILE" <<'PY' || fail "按状态筛选提现列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("withdrawals") or []
assert len(items) == 3, items
assert {x["id"] for x in items} and all(x["status"] == "paid" for x in items), items
PY
jar_call "$JAR" GET "/v1/institution-withdrawals?status=rejected"
assert_status 200 "后台按 rejected 筛选"
python3 - "$BODY_FILE" "$W2" <<'PY' || fail "rejected 筛选异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("withdrawals") or []
assert len(items) == 1 and items[0]["id"] == sys.argv[2], items
PY
jar_call "$JAR" GET "/v1/institution-withdrawals?page_size=1&order_by=created_at%20asc"
assert_status 200 "后台提现列表分页第一页"
python3 - "$BODY_FILE" <<'PY' || fail "提现分页第一页异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("withdrawals") or []
assert len(items) == 1 and d.get("nextPageToken"), d
PY
NEXT_TOKEN="$(json_field nextPageToken)"
jar_call "$JAR" GET "/v1/institution-withdrawals?page_size=1&order_by=created_at%20asc&page_token=${NEXT_TOKEN}"
assert_status 200 "后台提现列表分页第二页"
python3 - "$BODY_FILE" <<'PY' || fail "提现分页第二页异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("withdrawals") or []
assert len(items) == 1, items
PY
jar_call "$JAR" GET "/v1/institution-withdrawals/${W3}"
assert_status 200 "后台提现详情"
assert_field id "$W3" "后台提现详情 ID"
assert_field status paid "后台提现详情状态"
jar_call "$JAR" GET "/v1/institution-withdrawals/not-a-uuid"
assert_status 400 "非法提现单 ID"
assert_reason INVALID_INSTITUTION_WITHDRAWAL_ID "非法提现单 ID"
jar_call "$JAR" GET "/v1/institution-withdrawals/01920000-0000-7000-8000-000000009999"
assert_status 404 "提现单不存在"
assert_reason INSTITUTION_WITHDRAWAL_NOT_FOUND "提现单不存在"
jar_call "$JAR" GET "/v1/institution-withdrawals?status=bogus"
assert_status 400 "非法提现状态筛选"
assert_reason INVALID_INSTITUTION_WITHDRAWAL_PARAMETER "非法提现状态筛选"
pass "后台提现列表筛选/分页/详情与参数校验正常"

# 11. 数据库结构、唯一/CHECK 约束、落库数据、流水恒等式与审计日志校验
python3 - "$DB_FILE" "$I1" "$W1" "$W2" "$W3" "$W4" "$ADMIN_ID" "$W1_WX_NO" "$W3_WX_NO" <<'PY' || fail "数据库落库/审计校验失败"
import json, sqlite3, sys, uuid
(db, i1, w1, w2, w3, w4, admin_id, w1_wx_no, w3_wx_no) = sys.argv[1:10]
con = sqlite3.connect(db)

tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "institution_withdrawals" in tables, tables
cols = [c[1] for c in con.execute('pragma table_info("institution_withdrawals")')]
for c in (
    "id", "withdrawal_no", "institution_id", "account_id", "request_id", "amount", "fee",
    "actual_amount", "payout_channel", "payout_openid", "payout_name", "payout_info", "status",
    "wx_transfer_no", "wx_transfer_id", "attempts", "last_error", "approved_by_admin_id",
    "approved_at", "paid_at", "failed_at", "reject_reason", "fail_reason", "remark",
    "created_at", "updated_at",
):
    assert c in cols, cols
table_sql = con.execute("select sql from sqlite_master where type='table' and name='institution_withdrawals'").fetchone()[0]
upper = table_sql.upper()
for frag in ("CHECK", "AMOUNT > 0", "FEE >= 0", "ACTUAL_AMOUNT >= 0", "ACTUAL_AMOUNT = AMOUNT - FEE", "ATTEMPTS >= 0"):
    assert frag in upper, (frag, table_sql)
for v in ("wx_transfer", "bank_transfer", "pending", "approved", "paying", "paid", "failed", "rejected"):
    assert v in table_sql, table_sql

idx = {r[0]: (r[1] or "") for r in con.execute(
    "select name, sql from sqlite_master where type='index' and tbl_name='institution_withdrawals'")}
for name in (
    "uq_institution_withdrawals_withdrawal_no",
    "uq_institution_withdrawals_wx_transfer_no",
    "uq_institution_withdrawals_wx_transfer_id",
    "uq_institution_withdrawals_request",
    "idx_institution_withdrawals_institution_status",
    "idx_institution_withdrawals_status_created",
):
    assert name in idx, idx.keys()
assert "where request_id is not null" in idx["uq_institution_withdrawals_request"].lower(), idx
assert "where wx_transfer_id is not null" in idx["uq_institution_withdrawals_wx_transfer_id"].lower(), idx

rows = {r[0]: r for r in con.execute(
    "select id, institution_id, account_id, request_id, amount, fee, actual_amount, payout_channel, "
    "payout_openid, payout_name, payout_info, status, wx_transfer_no, wx_transfer_id, attempts, "
    "last_error, approved_by_admin_id, approved_at, paid_at, failed_at, reject_reason, fail_reason "
    "from institution_withdrawals")}
assert set(rows) == {w1, w2, w3, w4}, rows.keys()
r1, r2, r3, r4 = rows[w1], rows[w2], rows[w3], rows[w4]
assert r1[1] == i1 and r1[3] == "script-req-1" and r1[4:7] == (5000, 200, 4800), r1
assert r1[7] == "wx_transfer" and r1[8] == "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o" and r1[9] == "张三", r1
assert "wx-app-110" in r1[10] and r1[11] == "paid" and r1[12] == w1_wx_no and r1[13].startswith("mock-transfer-"), r1
assert r1[14] == 1 and r1[15] is None and r1[16] == admin_id and r1[17] and r1[18], r1
assert r2[3] == "script-req-2" and r2[4:7] == (3000, 200, 2800) and r2[11] == "rejected", r2
assert r2[20] == "账户信息有误" and r2[16] is None, r2
assert r3[3] == "script-req-3" and r3[4:7] == (10000, 200, 9800) and r3[11] == "paid", r3
assert r3[8] == "fail_once_openid_123456" and r3[12] == w3_wx_no and r3[14] == 2, r3
assert r3[13].startswith("mock-transfer-") and len(r3[13]) > len("mock-transfer-") and r3[15] is None and r3[21] is None, r3
assert r4[4:7] == (2000, 200, 1800) and r4[7] == "bank_transfer" and r4[8] is None, r4
assert "6222021234567890123" in r4[10] and r4[11] == "paid" and r4[13] is None, r4
keys = {r[3] for r in rows.values()}
assert len(keys) == 4, keys
assert len({r[12] for r in rows.values()}) == 4

bal = con.execute(
    "select pending_amount, available_amount, withdrawing_amount, total_earned, total_withdrawn "
    "from institution_balances where institution_id=?", (i1,)).fetchone()
assert bal == (0, 83000, 0, 0, 16400), bal

logs = con.execute(
    "select id, type, amount, pending_before, pending_after, available_before, available_after, "
    "withdrawing_before, withdrawing_after, ref_type, ref_id, idempotency_key, operator_admin_id, remark "
    "from institution_balance_logs where institution_id=? order by rowid asc", (i1,)).fetchall()
by_key = {r[11]: r for r in logs}
assert len(logs) == 11, len(logs)
for k in [
    "withdraw_freeze:" + w1, "withdraw_success:" + w1,
    "withdraw_freeze:" + w2, "withdraw_unfreeze:" + w2,
    "withdraw_freeze:" + w3, "withdraw_unfreeze:" + w3 + ":fail:1",
    "withdraw_freeze:" + w3 + ":retry:2", "withdraw_success:" + w3,
    "withdraw_freeze:" + w4, "withdraw_success:" + w4,
]:
    assert k in by_key, (k, list(by_key))
pb = ab = wb = 0
for r in logs:
    assert r[3] == pb and r[5] == ab and r[7] == wb, (r, pb, ab, wb)
    pb, ab, wb = r[4], r[6], r[8]
assert (pb, ab, wb) == (0, 83000, 0), (pb, ab, wb)
assert by_key["withdraw_success:" + w1][2] == 5000 and by_key["withdraw_success:" + w1][9] == "withdrawal", by_key
assert by_key["withdraw_freeze:" + w3 + ":retry:2"][2] == 10000, by_key
assert by_key["withdraw_success:" + w4][2] == 2000, by_key

def expect_integrity_error(sql, params=()):
    try:
        con.execute(sql, params)
        con.commit()
    except sqlite3.IntegrityError:
        con.rollback()
        return
    raise AssertionError("期望数据库约束拒绝: " + sql)

insert_sql = (
    "insert into institution_withdrawals (id, withdrawal_no, institution_id, account_id, request_id, amount, fee, "
    "actual_amount, payout_channel, payout_openid, payout_name, payout_info, status, wx_transfer_no, wx_transfer_id, "
    "attempts, created_at, updated_at) values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)"
)
def args(**kw):
    base = {
        "id": str(uuid.uuid4()), "withdrawal_no": "WD" + uuid.uuid4().hex[:8], "institution_id": i1,
        "account_id": str(uuid.uuid4()), "request_id": "req-" + uuid.uuid4().hex[:8],
        "amount": 1000, "fee": 100, "actual_amount": 900, "payout_channel": "wx_transfer",
        "payout_openid": "openid-x", "payout_name": "测试", "payout_info": '{"wx_app_id":"wx"}',
        "status": "pending", "wx_transfer_no": "WX" + uuid.uuid4().hex[:8], "wx_transfer_id": None, "attempts": 0,
    }
    base.update(kw)
    return (
        base["id"], base["withdrawal_no"], base["institution_id"], base["account_id"], base["request_id"],
        base["amount"], base["fee"], base["actual_amount"], base["payout_channel"], base["payout_openid"],
        base["payout_name"], base["payout_info"], base["status"], base["wx_transfer_no"], base["wx_transfer_id"],
        base["attempts"],
    )
# 唯一约束
def current_withdrawal_no(wid):
    return con.execute("select withdrawal_no from institution_withdrawals where id=?", (wid,)).fetchone()[0]
def current_wx_no(wid):
    return con.execute("select wx_transfer_no from institution_withdrawals where id=?", (wid,)).fetchone()[0]

expect_integrity_error(insert_sql, args(withdrawal_no=current_withdrawal_no(w1)))
expect_integrity_error(insert_sql, args(wx_transfer_no=current_wx_no(w1)))
expect_integrity_error(insert_sql, args(wx_transfer_id=r1[13]))
expect_integrity_error(insert_sql, args(request_id="script-req-1"))
# CHECK 约束
expect_integrity_error(insert_sql, args(amount=0, actual_amount=0))
expect_integrity_error(insert_sql, args(fee=-1, actual_amount=1001))
expect_integrity_error(insert_sql, args(actual_amount=1000))
expect_integrity_error(insert_sql, args(payout_channel="alipay"))
expect_integrity_error(insert_sql, args(status="bogus"))
expect_integrity_error(insert_sql, args(payout_openid=""))
expect_integrity_error(insert_sql, args(payout_name=""))
expect_integrity_error(insert_sql, args(payout_channel="bank_transfer", payout_openid=None, payout_info=None))
expect_integrity_error(insert_sql, args(attempts=-1))
# 合法对公提现单插入成功
con.execute(insert_sql, args(payout_channel="bank_transfer", payout_openid=None, payout_info='{"bank_name":"招商银行"}'))
con.commit()

# 审计日志
rows_audit = con.execute(
    "select action, admin_id, target_type, target_id, detail from admin_logs "
    "where action like '%institution_withdrawal%' order by rowid asc").fetchall()
by_action = {}
for r in rows_audit:
    by_action.setdefault(r[0], []).append(r)
assert len(by_action.get("institution.withdrawal.create", [])) == 4, by_action.get("institution.withdrawal.create")
assert len(by_action.get("admin.institution_withdrawal.approve", [])) == 3
assert len(by_action.get("admin.institution_withdrawal.reject", [])) == 1
assert len(by_action.get("admin.institution_withdrawal.pay", [])) == 3
assert len(by_action.get("admin.institution_withdrawal.retry", [])) == 1
for action, items in by_action.items():
    for r in items:
        assert r[2] == "institution_withdrawal", (action, r)
        detail = json.loads(r[4])
        text = r[4]
        assert "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o" not in text, text
        assert "6222021234567890123" not in text, text
        if action.startswith("admin."):
            assert r[1] == admin_id, (action, r)
        else:
            assert r[1] is None and detail.get("operator_account_id"), (action, r)
        if action.endswith(".reject"):
            assert detail.get("reject_reason") == "账户信息有误", detail
        if action.endswith(".pay") or action.endswith(".retry"):
            assert "after" in detail and "attempt" in detail, detail
PY
pass "数据库结构、唯一/CHECK 约束、流水恒等式与审计日志校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
