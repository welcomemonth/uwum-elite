#!/usr/bin/env bash
# 机构收款账户（institution_payout_accounts）流程测试脚本
# 覆盖：渠道字段必填校验 -> 创建/列表/详情/更新/停用/设默认（默认切换事务） ->
#       机构端越权隔离与 pending/停用账号拦截 -> 后台查询与核验（admin/super_admin，cs 403）->
#       收款字段脱敏返回与审计脱敏 -> 部分唯一索引与 CHECK 约束 -> admin_logs 落库校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18103}"
GRPC_PORT="${GRPC_PORT:-19103}"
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
    tail -30 "$TMP_DIR/server.log" >&2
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

inst_login_token() {
  local phone="$1" password="$2"
  local status
  status="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    --data "{\"login_phone\":\"${phone}\",\"password\":\"${password}\"}" \
    "${BASE}/v1/institution/auth/login")" || fail "机构登录请求失败 ${phone}"
  if [[ "$status" != "200" ]]; then
    fail "机构登录 ${phone} 失败: HTTP ${status}"
  fi
  python3 -c 'import json,sys; print(json.load(open(sys.argv[1], encoding="utf-8")).get("token", ""))' "$BODY_FILE"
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
  if curl -s -o /dev/null "${BASE}/v1/institutions"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/institutions" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 管理员/客服登录，准备机构与账号
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
login_jar "$JAR" admin admin
assert_status 200 "超级管理员登录"
ADMIN_ID="$(json_field id)"
http_call POST /v1/admins/create '{"admin":{"username":"cs03","password":"Init@12345","role":"cs","name":"客服收款"}}'
assert_status 200 "创建客服账号"
login_jar "$CS_JAR" cs03 "Init@12345"
assert_status 200 "客服登录"

create_institution() {
  local name="$1" code="$2"
  http_call POST /v1/institutions "{\"name\":\"${name}\",\"referral_code\":\"${code}\"}"
  assert_status 200 "创建机构 ${name}"
  json_field id
}
IA="$(create_institution "收款正常机构A" "PAY-A")"
http_call POST "/v1/institutions/${IA}/status" '{"status":"active"}'
assert_status 200 "审核通过机构A"
IB="$(create_institution "收款正常机构B" "PAY-B")"
http_call POST "/v1/institutions/${IB}/status" '{"status":"active"}'
assert_status 200 "审核通过机构B"
IP="$(create_institution "收款待审核机构" "PAY-P")"
IDIS="$(create_institution "收款停用机构" "PAY-D")"
http_call POST "/v1/institutions/${IDIS}/status" '{"status":"disabled"}'
assert_status 200 "停用机构D"

create_inst_account() {
  local inst="$1" phone="$2"
  http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${inst}\",\"login_phone\":\"${phone}\",\"password\":\"Init@12345\",\"display_name\":\"操作员\"}}"
  assert_status 200 "创建机构账号 ${phone}"
  json_field id
}
ACC_A="$(create_inst_account "$IA" "13800138010")"
ACC_B="$(create_inst_account "$IB" "13800138011")"
ACC_P="$(create_inst_account "$IP" "13800138012")"
create_inst_account "$IDIS" "13800138013" >/dev/null
ACC_A_DIS="$(create_inst_account "$IA" "13800138014")"

TOKEN_A="$(inst_login_token "13800138010" "Init@12345")"
TOKEN_B="$(inst_login_token "13800138011" "Init@12345")"
TOKEN_P="$(inst_login_token "13800138012" "Init@12345")"
TOKEN_A_DIS="$(inst_login_token "13800138014" "Init@12345")"
[[ -n "$TOKEN_A" && -n "$TOKEN_B" && -n "$TOKEN_P" && -n "$TOKEN_A_DIS" ]] || fail "机构 token 获取失败"
# 停用机构A的第二个账号，用于验证停用账号不可写
http_call POST "/v1/institution-accounts/${ACC_A_DIS}/disable" '{}'
assert_status 200 "停用机构账号"
pass "准备管理员/客服、active/pending/disabled 机构与机构账号正常"

# 3. 鉴权矩阵
http_call GET /v1/payout-accounts "" 0
assert_status 401 "未登录查询后台收款账户"
assert_reason UNAUTHENTICATED "未登录查询后台收款账户"
jar_call "$CS_JAR" GET /v1/payout-accounts
assert_status 403 "客服查询后台收款账户"
assert_reason PERMISSION_DENIED "客服查询后台收款账户"
jar_call "$CS_JAR" POST /v1/payout-accounts/01920000-0000-7000-8000-000000000001/verify '{"verified":true}'
assert_status 403 "客服核验收款账户"
assert_reason PERMISSION_DENIED "客服核验收款账户"

http_call GET /v1/institution/payout-accounts "" 0
assert_status 401 "无 token 访问机构收款账户"
assert_reason UNAUTHENTICATED "无 token 访问机构收款账户"
curl -sS -o "$BODY_FILE" -w '%{http_code}' -X GET \
  -H 'Accept: application/protojson' -b "$JAR" \
  "${BASE}/v1/institution/payout-accounts" > "$TMP_DIR/status.txt"
HTTP_STATUS="$(cat "$TMP_DIR/status.txt")"
assert_status 401 "管理员 cookie 访问机构收款账户"
bearer_call GET /v1/payout-accounts "$TOKEN_A"
assert_status 401 "机构 token 访问后台收款账户"
pass "鉴权矩阵（未登录 401、客服 403、交叉身份隔离）正常"

# 4. pending 机构 / 停用账号拦截与字段校验
bearer_call POST /v1/institution/payout-accounts "$TOKEN_P" '{"account":{"channel":"wx_transfer","wx_app_id":"wxapp","wx_openid":"oUpF8uMuAJO_M2pxb1Q9zNjWeS6o","payee_name":"张三"}}'
assert_status 400 "pending 机构创建收款账户"
assert_reason INSTITUTION_NOT_ACTIVE "pending 机构创建收款账户"
bearer_call GET /v1/institution/payout-accounts "$TOKEN_P"
assert_status 200 "pending 机构可读取收款账户列表"
bearer_call POST /v1/institution/payout-accounts "$TOKEN_A_DIS" '{"account":{"channel":"wx_transfer","wx_app_id":"wxapp","wx_openid":"oUpF8uMuAJO_M2pxb1Q9zNjWeS6o","payee_name":"张三"}}'
assert_status 403 "停用账号创建收款账户"
assert_reason INSTITUTION_ACCOUNT_DISABLED "停用账号创建收款账户"

bearer_call POST /v1/institution/payout-accounts "$TOKEN_A" '{"account":{"payee_name":"张三"}}'
assert_status 400 "缺少 channel"
assert_reason INVALID_INSTITUTION_PAYOUT_ACCOUNT_PARAMETER "缺少 channel"
bearer_call POST /v1/institution/payout-accounts "$TOKEN_A" '{"account":{"channel":"alipay","payee_name":"张三"}}'
assert_status 400 "非法 channel"
assert_reason INVALID_INSTITUTION_PAYOUT_ACCOUNT_PARAMETER "非法 channel"
bearer_call POST /v1/institution/payout-accounts "$TOKEN_A" '{"account":{"channel":"wx_transfer","wx_app_id":"wxapp","payee_name":"张三"}}'
assert_status 400 "wx_transfer 缺 wx_openid"
assert_reason INVALID_INSTITUTION_PAYOUT_ACCOUNT_PARAMETER "wx_transfer 缺 wx_openid"
bearer_call POST /v1/institution/payout-accounts "$TOKEN_A" '{"account":{"channel":"wx_transfer","wx_app_id":"wxapp","wx_openid":"oUpF8uMuAJO_M2pxb1Q9zNjWeS6o"}}'
assert_status 400 "wx_transfer 缺 payee_name"
assert_reason INVALID_INSTITUTION_PAYOUT_ACCOUNT_PARAMETER "wx_transfer 缺 payee_name"
bearer_call POST /v1/institution/payout-accounts "$TOKEN_A" '{"account":{"channel":"bank_transfer","payee_name":"李四","bank_name":"招商银行","bank_holder":"李四"}}'
assert_status 400 "bank_transfer 缺 bank_account"
assert_reason INVALID_INSTITUTION_PAYOUT_ACCOUNT_PARAMETER "bank_transfer 缺 bank_account"
bearer_call POST /v1/institution/payout-accounts "$TOKEN_A" '{"account":{"channel":"bank_transfer","payee_name":"李四","bank_name":"招商银行","bank_account":"6222021234567890123"}}'
assert_status 400 "bank_transfer 缺 bank_holder"
assert_reason INVALID_INSTITUTION_PAYOUT_ACCOUNT_PARAMETER "bank_transfer 缺 bank_holder"
pass "待审核机构/停用账号拦截与渠道字段必填校验正常"

# 5. 创建收款账户与脱敏返回
bearer_call POST /v1/institution/payout-accounts "$TOKEN_A" '{"account":{"channel":" wx_transfer ","wx_app_id":" wxapp-123 ","wx_openid":" oUpF8uMuAJO_M2pxb1Q9zNjWeS6o ","payee_name":" 张三丰 ","bank_account":"不应保留"}}'
assert_status 200 "创建机构A微信收款账户"
PA_WX1="$(json_field id)"
python3 - "$BODY_FILE" "$IA" <<'PY' || fail "微信收款账户创建响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("institutionId") == sys.argv[2], d
assert d.get("channel") == "wx_transfer", d
assert d.get("wxAppId") == "wxapp-123", d
assert d.get("wxOpenidMasked") == "oUpF****eS6o", d
assert d.get("payeeNameMasked") == "张**", d
assert d.get("bankName") in (None, "") and d.get("bankAccountMasked") in (None, ""), d
assert d.get("verified") is False, d
assert d.get("isDefault") is False, d
assert d.get("status") == "active", d
assert d.get("createdAt") and d.get("updatedAt"), d
raw = json.dumps(d, ensure_ascii=False)
for secret in ("oUpF8uMuAJO_M2pxb1Q9zNjWeS6o", "张三丰"):
    assert secret not in raw, raw
PY

bearer_call POST /v1/institution/payout-accounts "$TOKEN_A" '{"account":{"channel":"bank_transfer","payee_name":"李四","bank_name":" 招商银行北京分行 ","bank_account":" 6222 0212 3456 7890 123 ","bank_holder":" 李四 ","is_default":true}}'
assert_status 200 "创建机构A对公收款账户（默认）"
PA_BANK="$(json_field id)"
python3 - "$BODY_FILE" "$IA" <<'PY' || fail "对公收款账户创建响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("institutionId") == sys.argv[2], d
assert d.get("channel") == "bank_transfer", d
assert d.get("bankName") == "招商银行北京分行", d
assert d.get("bankAccountMasked") == "****0123", d
assert d.get("bankHolderMasked") == "李**", d
assert d.get("payeeNameMasked") == "李**", d
assert d.get("wxAppId") in (None, ""), d
assert d.get("isDefault") is True, d
assert d.get("verified") is False, d
assert d.get("status") == "active", d
raw = json.dumps(d, ensure_ascii=False)
for secret in ("6222021234567890123", "李四"):
    assert secret not in raw, raw
PY

bearer_call POST /v1/institution/payout-accounts "$TOKEN_A" '{"account":{"channel":"wx_transfer","wx_app_id":"wxapp-123","wx_openid":"oSecondOpenID1234567890","payee_name":"王五"}}'
assert_status 200 "创建机构A第二个微信收款账户"
PA_WX2="$(json_field id)"
bearer_call POST /v1/institution/payout-accounts "$TOKEN_B" '{"account":{"channel":"wx_transfer","wx_app_id":"wxapp-123","wx_openid":"oOtherOpenID1234567890","payee_name":"赵六"}}'
assert_status 200 "创建机构B微信收款账户"
PB_WX="$(json_field id)"
pass "两种渠道收款账户创建与脱敏响应正常"

# 6. 机构端列表/详情与越权隔离
bearer_call GET /v1/institution/payout-accounts "$TOKEN_A"
assert_status 200 "机构A收款账户列表"
python3 - "$BODY_FILE" "$IA" "$PA_WX1" "$PA_BANK" "$PA_WX2" "$PB_WX" <<'PY' || fail "机构A收款账户列表异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
accts = d.get("accounts") or []
assert len(accts) == 3, accts
ids = {a["id"] for a in accts}
assert ids == {sys.argv[3], sys.argv[4], sys.argv[5]}, ids
assert sys.argv[6] not in ids, ids
for a in accts:
    assert a.get("institutionId") == sys.argv[2], a
raw = json.dumps(d, ensure_ascii=False)
for secret in ("oUpF8uMuAJO_M2pxb1Q9zNjWeS6o", "6222021234567890123", "张三丰"):
    assert secret not in raw, raw
PY
bearer_call GET "/v1/institution/payout-accounts?filter=channel%3D%22bank_transfer%22" "$TOKEN_A"
assert_status 200 "机构A按渠道筛选"
python3 - "$BODY_FILE" "$PA_BANK" <<'PY' || fail "渠道筛选异常"
import json, sys
accts = json.load(open(sys.argv[1], encoding="utf-8")).get("accounts") or []
assert len(accts) == 1 and accts[0].get("id") == sys.argv[2], accts
PY
bearer_call GET "/v1/institution/payout-accounts?order_by=created_at%20asc&page_size=2" "$TOKEN_A"
assert_status 200 "机构A列表排序分页"
python3 - "$BODY_FILE" "$PA_WX1" "$PA_BANK" <<'PY' || fail "排序分页异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
accts = d.get("accounts") or []
assert len(accts) == 2, accts
assert accts[0].get("id") == sys.argv[2] and accts[1].get("id") == sys.argv[3], accts
assert d.get("nextPageToken"), d
PY
bearer_call GET "/v1/institution/payout-accounts/${PA_BANK}" "$TOKEN_A"
assert_status 200 "机构A收款账户详情"
assert_field bankAccountMasked "****0123" "详情脱敏账号"
bearer_call GET "/v1/institution/payout-accounts/${PB_WX}" "$TOKEN_A"
assert_status 404 "机构A查看机构B收款账户"
assert_reason INSTITUTION_PAYOUT_ACCOUNT_NOT_FOUND "机构A查看机构B收款账户"
bearer_call GET /v1/institution/payout-accounts/not-a-uuid "$TOKEN_A"
assert_status 400 "非法收款账户 ID"
assert_reason INVALID_INSTITUTION_PAYOUT_ACCOUNT_ID "非法收款账户 ID"
bearer_call GET /v1/institution/payout-accounts/01920000-0000-7000-8000-000000009999 "$TOKEN_A"
assert_status 404 "收款账户不存在"
assert_reason INSTITUTION_PAYOUT_ACCOUNT_NOT_FOUND "收款账户不存在"
bearer_call GET /v1/institution/payout-accounts "$TOKEN_B"
assert_status 200 "机构B收款账户列表"
python3 - "$BODY_FILE" "$PB_WX" <<'PY' || fail "机构B列表异常"
import json, sys
accts = json.load(open(sys.argv[1], encoding="utf-8")).get("accounts") or []
assert len(accts) == 1 and accts[0].get("id") == sys.argv[2], accts
PY
pass "机构端列表/详情、筛选排序分页与跨机构隔离正常"

# 7. 后台查询与核验
http_call GET /v1/payout-accounts
assert_status 200 "后台收款账户列表"
python3 - "$BODY_FILE" "$IA" "$IB" <<'PY' || fail "后台收款账户列表异常"
import json, sys
accts = json.load(open(sys.argv[1], encoding="utf-8")).get("accounts") or []
assert len(accts) == 4, accts
assert {a.get("institutionId") for a in accts} == {sys.argv[2], sys.argv[3]}, accts
PY
http_call GET "/v1/payout-accounts?filter=institution_id%3D%22${IB}%22"
assert_status 200 "后台按机构筛选收款账户"
python3 - "$BODY_FILE" "$PB_WX" <<'PY' || fail "后台按机构筛选异常"
import json, sys
accts = json.load(open(sys.argv[1], encoding="utf-8")).get("accounts") or []
assert len(accts) == 1 and accts[0].get("id") == sys.argv[2], accts
PY
http_call GET "/v1/payout-accounts/${PA_BANK}"
assert_status 200 "后台收款账户详情"
assert_field bankAccountMasked "****0123" "后台详情脱敏账号"
http_call GET /v1/payout-accounts/not-a-uuid
assert_status 400 "后台非法收款账户 ID"
assert_reason INVALID_INSTITUTION_PAYOUT_ACCOUNT_ID "后台非法收款账户 ID"
http_call GET /v1/payout-accounts/01920000-0000-7000-8000-000000009999
assert_status 404 "后台收款账户不存在"
assert_reason INSTITUTION_PAYOUT_ACCOUNT_NOT_FOUND "后台收款账户不存在"

http_call POST "/v1/payout-accounts/${PA_BANK}/verify" '{"verified":true}'
assert_status 200 "后台核验收款账户"
assert_field verified true "核验后 verified"
http_call POST "/v1/payout-accounts/${PA_BANK}/verify" '{"verified":false}'
assert_status 200 "后台取消核验"
assert_field verified false "取消核验后 verified"
http_call POST "/v1/payout-accounts/${PA_BANK}/verify" '{"verified":true}'
assert_status 200 "后台再次核验"
assert_field verified true "再次核验后 verified"
http_call POST /v1/payout-accounts/01920000-0000-7000-8000-000000009999/verify '{"verified":true}'
assert_status 404 "核验不存在收款账户"
assert_reason INSTITUTION_PAYOUT_ACCOUNT_NOT_FOUND "核验不存在收款账户"
http_call POST /v1/payout-accounts/not-a-uuid/verify '{"verified":true}'
assert_status 400 "核验非法收款账户 ID"
assert_reason INVALID_INSTITUTION_PAYOUT_ACCOUNT_ID "核验非法收款账户 ID"
pass "后台收款账户查询与核验正常"

# 8. 更新（fieldmask、核验重置与越权隔离）
bearer_call PUT "/v1/institution/payout-accounts/${PA_BANK}" "$TOKEN_A" '{"account":{"bank_account":"6222029999999998888"},"update_mask":"bankAccount"}'
assert_status 200 "机构A更新对公账号"
python3 - "$BODY_FILE" "$PA_BANK" <<'PY' || fail "更新对公账号响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id") == sys.argv[2], d
assert d.get("channel") == "bank_transfer", d
assert d.get("bankName") == "招商银行北京分行", d
assert d.get("bankAccountMasked") == "****8888", d
assert d.get("bankHolderMasked") == "李**", d
assert d.get("payeeNameMasked") == "李**", d
assert d.get("isDefault") is True, d
assert d.get("verified") is False, d
raw = json.dumps(d, ensure_ascii=False)
assert "6222029999999998888" not in raw and "李四" not in raw, raw
PY
bearer_call PUT "/v1/institution/payout-accounts/${PB_WX}" "$TOKEN_A" '{"account":{"payee_name":"王五"},"update_mask":"payeeName"}'
assert_status 404 "机构A更新机构B收款账户"
assert_reason INSTITUTION_PAYOUT_ACCOUNT_NOT_FOUND "机构A更新机构B收款账户"
bearer_call PUT /v1/institution/payout-accounts/not-a-uuid "$TOKEN_A" '{"account":{"channel":"wx_transfer"}}'
assert_status 400 "更新非法收款账户 ID"
assert_reason INVALID_INSTITUTION_PAYOUT_ACCOUNT_ID "更新非法收款账户 ID"
bearer_call PUT "/v1/institution/payout-accounts/${PA_WX1}" "$TOKEN_A" '{"account":{"channel":"bank_transfer","payee_name":"张三"},"update_mask":"channel,payeeName"}'
assert_status 400 "更新为缺少必填字段的对公渠道"
assert_reason INVALID_INSTITUTION_PAYOUT_ACCOUNT_PARAMETER "更新为缺少必填字段的对公渠道"
# 切换渠道清空旧字段
bearer_call PUT "/v1/institution/payout-accounts/${PA_WX1}" "$TOKEN_A" '{"account":{"channel":"bank_transfer","payee_name":"张三丰","bank_name":"工商银行","bank_account":"6222021111222233334","bank_holder":"张三丰"},"update_mask":"channel,payeeName,bankName,bankAccount,bankHolder"}'
assert_status 200 "微信账户切换为对公渠道"
python3 - "$BODY_FILE" <<'PY' || fail "渠道切换响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("channel") == "bank_transfer", d
assert d.get("wxAppId") in (None, ""), d
assert d.get("wxOpenidMasked") in (None, ""), d
assert d.get("bankAccountMasked") == "****3334", d
assert d.get("bankHolderMasked") == "张**", d
assert d.get("payeeNameMasked") == "张**", d
PY
pass "更新（fieldmask、渠道切换、核验重置、越权隔离）正常"

# 9. 设默认与停用
bearer_call POST "/v1/institution/payout-accounts/${PA_WX2}/set-default" "$TOKEN_A" '{}'
assert_status 200 "机构A设默认收款账户"
assert_field isDefault true "设默认后 isDefault"
bearer_call GET "/v1/institution/payout-accounts/${PA_BANK}" "$TOKEN_A"
assert_status 200 "查询旧默认账户"
assert_field isDefault false "旧默认已取消"
bearer_call GET "/v1/institution/payout-accounts/${PA_WX2}" "$TOKEN_A"
assert_status 200 "查询新默认账户"
assert_field isDefault true "新默认生效"
bearer_call POST "/v1/institution/payout-accounts/${PB_WX}/set-default" "$TOKEN_A" '{}'
assert_status 404 "机构A设置机构B账户为默认"
assert_reason INSTITUTION_PAYOUT_ACCOUNT_NOT_FOUND "机构A设置机构B账户为默认"

bearer_call POST "/v1/institution/payout-accounts/${PA_WX2}/disable" "$TOKEN_A" '{}'
assert_status 200 "停用默认收款账户"
python3 - "$BODY_FILE" <<'PY' || fail "停用响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("status") == "disabled", d
assert d.get("isDefault") is False, d
PY
bearer_call POST "/v1/institution/payout-accounts/${PA_WX2}/disable" "$TOKEN_A" '{}'
assert_status 200 "重复停用收款账户幂等"
assert_field status disabled "重复停用状态"
bearer_call POST "/v1/institution/payout-accounts/${PA_WX2}/set-default" "$TOKEN_A" '{}'
assert_status 400 "停用账户设默认"
assert_reason INSTITUTION_PAYOUT_ACCOUNT_DISABLED "停用账户设默认"
bearer_call PUT "/v1/institution/payout-accounts/${PA_WX2}" "$TOKEN_A" '{"account":{"payee_name":"王五五"},"update_mask":"payeeName"}'
assert_status 400 "更新停用账户"
assert_reason INSTITUTION_PAYOUT_ACCOUNT_DISABLED "更新停用账户"
bearer_call POST "/v1/institution/payout-accounts/${PB_WX}/disable" "$TOKEN_A" '{}'
assert_status 404 "机构A停用机构B收款账户"
assert_reason INSTITUTION_PAYOUT_ACCOUNT_NOT_FOUND "机构A停用机构B收款账户"
bearer_call POST "/v1/institution/payout-accounts/${PB_WX}/disable" "$TOKEN_P" '{}'
assert_status 400 "pending 机构停用收款账户"
assert_reason INSTITUTION_NOT_ACTIVE "pending 机构停用收款账户"
bearer_call POST "/v1/institution/payout-accounts/${PB_WX}/set-default" "$TOKEN_P" '{}'
assert_status 400 "pending 机构设默认"
assert_reason INSTITUTION_NOT_ACTIVE "pending 机构设默认"
bearer_call PUT "/v1/institution/payout-accounts/${PB_WX}" "$TOKEN_P" '{"account":{"payee_name":"赵六"},"update_mask":"payeeName"}'
assert_status 400 "pending 机构更新收款账户"
assert_reason INSTITUTION_NOT_ACTIVE "pending 机构更新收款账户"
bearer_call GET /v1/institution/payout-accounts "$TOKEN_A"
assert_status 200 "停用后列表"
python3 - "$BODY_FILE" <<'PY' || fail "停用后默认账户数量异常"
import json, sys
accts = json.load(open(sys.argv[1], encoding="utf-8")).get("accounts") or []
defaults = [a for a in accts if a.get("isDefault") is True and a.get("status") == "active"]
assert not defaults, defaults
PY
pass "设默认（事务取消旧默认）与停用、幂等及状态校验正常"

# 10. 审计日志校验
for action in institution.payout_account.create institution.payout_account.update institution.payout_account.disable institution.payout_account.set_default; do
  http_call GET "/v1/admin-logs?action=${action}&target_type=institution_payout_account&page_size=30"
  assert_status 200 "查询审计 ${action}"
  python3 - "$BODY_FILE" "$action" <<'PY' || fail "审计异常 ${action}"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert logs, "缺少审计: " + sys.argv[2]
for log in logs:
    assert log.get("action") == sys.argv[2], log
    assert log.get("targetType") == "institution_payout_account", log
    assert log.get("adminId") in (None, ""), log
    raw = log.get("detail") or ""
    for secret in ("oUpF8uMuAJO_M2pxb1Q9zNjWeS6o", "oSecondOpenID1234567890", "oOtherOpenID1234567890",
                   "6222021234567890123", "6222029999999998888", "6222021111222233334",
                   "张三丰", "李四", "王五", "赵六"):
        assert secret not in raw, (sys.argv[2], secret, raw)
PY
done
http_call GET "/v1/admin-logs?action=admin.institution_payout_account.verify&target_type=institution_payout_account&page_size=30"
assert_status 200 "查询核验审计"
python3 - "$BODY_FILE" "$ADMIN_ID" <<'PY' || fail "核验审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 3, logs
verifies = [json.loads(l.get("detail") or "{}").get("after", {}).get("verified") for l in logs]
assert verifies == [True, False, True], verifies
for log in logs:
    assert log.get("action") == "admin.institution_payout_account.verify", log
    assert log.get("targetType") == "institution_payout_account", log
    assert log.get("adminId") == sys.argv[2], log
    raw = log.get("detail") or ""
    assert "6222021234567890123" not in raw and "李四" not in raw, raw
PY
pass "审计日志（机构写操作与后台核验、目标类型、脱敏）正常"

# 11. 数据库结构、CHECK、部分唯一索引与落库数据校验
python3 - "$DB_FILE" "$ADMIN_ID" "$IA" "$IB" "$PA_WX1" "$PA_BANK" "$PA_WX2" "$PB_WX" <<'PY' || fail "数据库校验失败"
import json, sqlite3, sys
db, admin_id, ia, ib, pa_wx1, pa_bank, pa_wx2, pb_wx = sys.argv[1:9]
con = sqlite3.connect(db)

tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "institution_payout_accounts" in tables, tables
cols = [c[1] for c in con.execute('pragma table_info("institution_payout_accounts")')]
for c in ("id", "institution_id", "channel", "wx_app_id", "wx_openid", "payee_name",
          "bank_name", "bank_account", "bank_holder", "verified", "is_default", "status",
          "created_at", "updated_at"):
    assert c in cols, (c, cols)
table_sql = con.execute("select sql from sqlite_master where type='table' and name='institution_payout_accounts'").fetchone()[0]
assert "CHECK" in table_sql.upper(), table_sql

idx = {r[0]: (r[1] or "") for r in con.execute("select name, sql from sqlite_master where type='index'")}
uq = idx.get("uq_payout_account_default", "")
uq_up = uq.upper()
assert "UNIQUE" in uq_up and "WHERE" in uq_up, uq
assert "IS_DEFAULT = 1" in uq_up and "STATUS = 'ACTIVE'" in uq_up, uq
assert "institution_id" in uq, uq
inst_idx = idx.get("idx_institution_payout_accounts_institution", "")
assert "institution_id" in inst_idx, inst_idx

rows = {r[0]: r for r in con.execute(
    "select id, institution_id, channel, wx_app_id, wx_openid, payee_name, bank_name, bank_account, bank_holder, verified, is_default, status from institution_payout_accounts")}
assert len(rows) == 4, rows
r_wx1 = rows[pa_wx1]
assert r_wx1[1] == ia and r_wx1[2] == "bank_transfer" and r_wx1[3] is None and r_wx1[4] is None, r_wx1
assert r_wx1[5] == "张三丰" and r_wx1[6] == "工商银行" and r_wx1[7] == "6222021111222233334" and r_wx1[8] == "张三丰", r_wx1
assert r_wx1[9] == 0 and r_wx1[10] == 0 and r_wx1[11] == "active", r_wx1
r_bank = rows[pa_bank]
assert r_bank[1] == ia and r_bank[2] == "bank_transfer", r_bank
assert r_bank[5] == "李四" and r_bank[6] == "招商银行北京分行" and r_bank[7] == "6222029999999998888" and r_bank[8] == "李四", r_bank
assert r_bank[9] == 0 and r_bank[10] == 0 and r_bank[11] == "active", r_bank
r_wx2 = rows[pa_wx2]
assert r_wx2[1] == ia and r_wx2[2] == "wx_transfer" and r_wx2[4] == "oSecondOpenID1234567890" and r_wx2[5] == "王五", r_wx2
assert r_wx2[10] == 0 and r_wx2[11] == "disabled", r_wx2
r_b = rows[pb_wx]
assert r_b[1] == ib and r_b[2] == "wx_transfer" and r_b[4] == "oOtherOpenID1234567890" and r_b[5] == "赵六", r_b
assert r_b[11] == "active", r_b
# 每个机构至多一条 active 默认
active_defaults = con.execute(
    "select institution_id, count(*) from institution_payout_accounts where is_default=1 and status='active' group by institution_id having count(*) > 1").fetchall()
assert not active_defaults, active_defaults
assert len([r for r in rows.values() if r[1] == ia and r[10] == 1 and r[11] == "active"]) == 0

def expect_integrity_error(desc, sql, params=()):
    try:
        con.execute(sql, params)
        con.commit()
    except sqlite3.IntegrityError:
        con.rollback()
        return
    raise AssertionError("期望数据库约束拒绝: " + desc)

NOW = "2026-01-01 00:00:00"
INS = ("insert into institution_payout_accounts "
       "(id, institution_id, channel, wx_app_id, wx_openid, payee_name, bank_name, bank_account, bank_holder, verified, is_default, status, created_at, updated_at) "
       "values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
# CHECK：渠道必填字段
expect_integrity_error("wx_transfer 缺 wx_app_id", INS,
    ("01920000-0000-7000-8000-00000000cc01", ia, "wx_transfer", None, "openid", "张三", None, None, None, 0, 0, "active", NOW, NOW))
expect_integrity_error("wx_transfer 空 wx_openid", INS,
    ("01920000-0000-7000-8000-00000000cc02", ia, "wx_transfer", "wxapp", "", "张三", None, None, None, 0, 0, "active", NOW, NOW))
expect_integrity_error("wx_transfer 空 payee_name", INS,
    ("01920000-0000-7000-8000-00000000cc03", ia, "wx_transfer", "wxapp", "openid", "", None, None, None, 0, 0, "active", NOW, NOW))
expect_integrity_error("bank_transfer 缺 bank_name", INS,
    ("01920000-0000-7000-8000-00000000cc04", ia, "bank_transfer", None, None, "张三", None, "6222", "张三", 0, 0, "active", NOW, NOW))
expect_integrity_error("bank_transfer 空 bank_account", INS,
    ("01920000-0000-7000-8000-00000000cc05", ia, "bank_transfer", None, None, "张三", "招商银行", "", "张三", 0, 0, "active", NOW, NOW))
expect_integrity_error("bank_transfer 缺 bank_holder", INS,
    ("01920000-0000-7000-8000-00000000cc06", ia, "bank_transfer", None, None, "张三", "招商银行", "6222", None, 0, 0, "active", NOW, NOW))
expect_integrity_error("非法 channel", INS,
    ("01920000-0000-7000-8000-00000000cc07", ia, "alipay", None, None, "张三", None, None, None, 0, 0, "active", NOW, NOW))
expect_integrity_error("非法 status", INS,
    ("01920000-0000-7000-8000-00000000cc08", ia, "wx_transfer", "wxapp", "openid", "张三", None, None, None, 0, 0, "bogus", NOW, NOW))
# 部分唯一索引：同机构第二条 active 默认被拒绝（机构B 当前无默认，先插入首条）
con.execute(INS, ("01920000-0000-7000-8000-00000000cc09", ib, "wx_transfer", "wxapp", "openid", "张三", None, None, None, 0, 1, "active", NOW, NOW))
con.commit()
expect_integrity_error("同机构第二条 active 默认", INS,
    ("01920000-0000-7000-8000-00000000cc0b", ib, "wx_transfer", "wxapp", "openid", "张三", None, None, None, 0, 1, "active", NOW, NOW))
# disabled 默认不参与部分唯一约束
con.execute(INS, ("01920000-0000-7000-8000-00000000cc0a", ib, "wx_transfer", "wxapp", "openid", "张三", None, None, None, 0, 1, "disabled", NOW, NOW))
con.commit()
con.execute("delete from institution_payout_accounts where id = ?", ("01920000-0000-7000-8000-00000000cc0a",))
con.execute("delete from institution_payout_accounts where id = ?", ("01920000-0000-7000-8000-00000000cc09",))
con.commit()

# admin_logs 落库校验
log_rows = con.execute(
    "select admin_id, action, target_type, target_id, detail from admin_logs where target_type = 'institution_payout_account'").fetchall()
assert log_rows, "缺少收款账户审计日志"
by_action = {}
for admin, action, tt, tid, detail in log_rows:
    assert tt == "institution_payout_account", (action, tt)
    if action.startswith("admin."):
        assert admin == admin_id, (action, admin, admin_id)
    else:
        assert admin is None, (action, admin)
    by_action.setdefault(action, []).append((tid, json.loads(detail or "{}")))
for action in ("institution.payout_account.create", "institution.payout_account.update",
               "institution.payout_account.disable", "institution.payout_account.set_default",
               "admin.institution_payout_account.verify"):
    assert action in by_action, (action, by_action.keys())
assert len(by_action["institution.payout_account.create"]) == 4, by_action["institution.payout_account.create"]
verify_logs = by_action["admin.institution_payout_account.verify"]
assert len(verify_logs) == 3 and all(tid == pa_bank for tid, _ in verify_logs), verify_logs
for action, items in by_action.items():
    for tid, detail in items:
        raw = json.dumps(detail, ensure_ascii=False)
        for secret in ("oUpF8uMuAJO_M2pxb1Q9zNjWeS6o", "oSecondOpenID1234567890", "oOtherOpenID1234567890",
                       "6222021234567890123", "6222029999999998888", "6222021111222233334",
                       "张三丰", "李四", "王五", "赵六"):
            assert secret not in raw, (action, secret, raw)
PY
pass "数据库表结构、CHECK 约束、部分唯一索引、落库数据与审计日志校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
