#!/usr/bin/env bash
# 机构账号与独立登录鉴权（institution_accounts + 机构 JWT）流程测试脚本
# 覆盖：后台创建/列表/详情/更新/停用/启用/重置密码与 cs 403 ->
#       手机号/密码校验与唯一约束 -> 机构独立登录（错误密码/未知手机号统一 reason、
#       停用账号/停用机构拒绝、pending 机构可登录 current、last_login_at 更新）->
#       机构 JWT（aud=institution，仅 institution_id/account_id）与当前身份/登出 ->
#       交叉 token 隔离（机构/管理员/用户）与免登录白名单 -> 审计日志与数据库约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18102}"
GRPC_PORT="${GRPC_PORT:-19102}"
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

# 1. 启动服务（开启微信 mock 以便获取用户 token 验证交叉隔离）
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_AUTH_MOCK=1 WECHAT_MP_APPID=wxmockapp WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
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

# 2. 管理员登录、准备机构与客服账号
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "超级管理员登录"
ADMIN_ID="$(json_field id)"

http_call POST /v1/institutions '{"name":"待审核机构","referral_code":"PEND-01"}'
assert_status 200 "创建待审核机构"
IP="$(json_field id)"
http_call POST /v1/institutions '{"name":"正常机构","referral_code":"ACT-01"}'
assert_status 200 "创建正常机构"
IA="$(json_field id)"
http_call POST "/v1/institutions/${IA}/status" '{"status":"active"}'
assert_status 200 "审核通过正常机构"
http_call POST /v1/institutions '{"name":"停用机构","referral_code":"DIS-01"}'
assert_status 200 "创建停用机构"
IDIS="$(json_field id)"
http_call POST "/v1/institutions/${IDIS}/status" '{"status":"disabled"}'
assert_status 200 "停用机构"

http_call POST /v1/admins/create '{"admin":{"username":"cs02","password":"Init@12345","role":"cs","name":"客服小张"}}'
assert_status 200 "创建客服账号"
login_jar "$CS_JAR" cs02 "Init@12345"
assert_status 200 "客服登录"

# 3. 后台账号管理鉴权：未登录 401，客服写/读 403
http_call GET /v1/institution-accounts "" 0
assert_status 401 "未登录访问机构账号列表"
assert_reason UNAUTHENTICATED "未登录访问机构账号列表"
http_call POST /v1/institution-accounts '{"account":{"institution_id":"x","login_phone":"13800138000","password":"Init@12345"}}' 0
assert_status 401 "未登录创建机构账号"
assert_reason UNAUTHENTICATED "未登录创建机构账号"

jar_call "$CS_JAR" GET /v1/institution-accounts
assert_status 403 "客服查询机构账号列表"
assert_reason PERMISSION_DENIED "客服查询机构账号列表"
jar_call "$CS_JAR" POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${IA}\",\"login_phone\":\"13800138999\",\"password\":\"Init@12345\"}}"
assert_status 403 "客服创建机构账号"
assert_reason PERMISSION_DENIED "客服创建机构账号"
jar_call "$CS_JAR" GET /v1/institution-accounts/01920000-0000-7000-8000-000000000001
assert_status 403 "客服查看机构账号详情"
assert_reason PERMISSION_DENIED "客服查看机构账号详情"
jar_call "$CS_JAR" PUT /v1/institution-accounts/01920000-0000-7000-8000-000000000001 '{"account":{"display_name":"x"},"update_mask":"displayName"}'
assert_status 403 "客服更新机构账号"
assert_reason PERMISSION_DENIED "客服更新机构账号"
jar_call "$CS_JAR" POST /v1/institution-accounts/01920000-0000-7000-8000-000000000001/disable '{}'
assert_status 403 "客服停用机构账号"
assert_reason PERMISSION_DENIED "客服停用机构账号"
jar_call "$CS_JAR" POST /v1/institution-accounts/01920000-0000-7000-8000-000000000001/enable '{}'
assert_status 403 "客服启用机构账号"
assert_reason PERMISSION_DENIED "客服启用机构账号"
jar_call "$CS_JAR" POST /v1/institution-accounts/01920000-0000-7000-8000-000000000001/reset-password '{"password":"NewPass@123"}'
assert_status 403 "客服重置密码"
assert_reason PERMISSION_DENIED "客服重置密码"
pass "后台机构账号管理鉴权（未登录 401、客服 403）正常"

# 4. 创建账号、字段校验与唯一约束
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${IA}\",\"login_phone\":\" 13800138000 \",\"password\":\"Init@12345\",\"display_name\":\" 操作员甲 \"}}"
assert_status 200 "创建机构账号一"
ACC1="$(json_field id)"
python3 - "$BODY_FILE" "$IA" <<'PY' || fail "创建机构账号响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id"), d
assert d.get("institutionId") == sys.argv[2], d
assert d.get("loginPhoneMasked") == "138****8000", d
assert d.get("displayName") == "操作员甲", d
assert d.get("status") == "active", d
assert d.get("lastLoginAt") in (None, ""), d
assert d.get("loginPhone") in (None, ""), d
assert d.get("password") in (None, ""), d
for forbidden in ("passwordHash", "password_hash"):
    assert forbidden not in d, d
PY

http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${IP}\",\"login_phone\":\"13800138002\",\"password\":\"Init@12345\",\"display_name\":\"待审核操作员\"}}"
assert_status 200 "为待审核机构创建账号"
ACC_PENDING="$(json_field id)"
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${IDIS}\",\"login_phone\":\"13800138003\",\"password\":\"Init@12345\"}}"
assert_status 200 "为停用机构创建账号"
ACC_DIS_INST="$(json_field id)"
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${IA}\",\"login_phone\":\"13800138004\",\"password\":\"Init@12345\",\"display_name\":\"第二个操作员\"}}"
assert_status 200 "创建机构账号二"
ACC2="$(json_field id)"
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${IA}\",\"login_phone\":\"13800138006\",\"password\":\"Init@12345\"}}"
assert_status 200 "创建待停用账号"
ACC_DISABLED="$(json_field id)"

# 字段校验与唯一约束
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${IA}\",\"login_phone\":\"12345678901\",\"password\":\"Init@12345\"}}"
assert_status 400 "非法手机号"
assert_reason INVALID_INSTITUTION_ACCOUNT_PARAMETER "非法手机号"
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${IA}\",\"login_phone\":\"13800138999\",\"password\":\"1234567\"}}"
assert_status 400 "密码过短"
assert_reason INVALID_INSTITUTION_ACCOUNT_PARAMETER "密码过短"
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${IA}\",\"login_phone\":\"13800138000\",\"password\":\"Init@12345\"}}"
assert_status 409 "重复手机号"
assert_reason INSTITUTION_ACCOUNT_PHONE_EXISTS "重复手机号"
http_call POST /v1/institution-accounts '{"account":{"institution_id":"01920000-0000-7000-8000-000000009999","login_phone":"13800138998","password":"Init@12345"}}'
assert_status 404 "机构不存在"
assert_reason INSTITUTION_NOT_FOUND "机构不存在"
http_call POST /v1/institution-accounts '{"account":{"institution_id":"not-a-uuid","login_phone":"13800138998","password":"Init@12345"}}'
assert_status 400 "机构 ID 非法"
assert_reason INVALID_INSTITUTION_ID "机构 ID 非法"
pass "机构账号创建、字段校验与唯一约束正常"

# 5. 列表、详情、更新
http_call GET "/v1/institution-accounts?filter=institution_id%3D%22${IA}%22"
assert_status 200 "按机构筛选账号列表"
python3 - "$BODY_FILE" "$ACC1" "$ACC2" "$ACC_DISABLED" <<'PY' || fail "账号列表响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
accounts = d.get("accounts") or []
assert len(accounts) == 3, accounts
ids = {a["id"] for a in accounts}
assert ids == {sys.argv[2], sys.argv[3], sys.argv[4]}, ids
for a in accounts:
    assert "138" not in (a.get("loginPhone") or ""), a
    assert a.get("loginPhoneMasked", "").startswith("138****"), a
PY
http_call GET "/v1/institution-accounts?filter=institution_id%3D%22${IA}%22&order_by=login_phone%20asc&page_size=2"
assert_status 200 "账号列表排序分页"
python3 - "$BODY_FILE" <<'PY' || fail "账号分页响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
accounts = d.get("accounts") or []
assert len(accounts) == 2, accounts
assert accounts[0]["loginPhoneMasked"] == "138****8000", accounts
assert accounts[1]["loginPhoneMasked"] == "138****8004", accounts
assert d.get("nextPageToken"), d
PY

http_call GET "/v1/institution-accounts/${ACC1}"
assert_status 200 "账号详情"
assert_field id "$ACC1" "账号详情 ID"
assert_field loginPhoneMasked "138****8000" "账号详情脱敏手机号"
http_call GET /v1/institution-accounts/not-a-uuid
assert_status 400 "非法账号 ID"
assert_reason INVALID_INSTITUTION_ACCOUNT_ID "非法账号 ID"
http_call GET /v1/institution-accounts/01920000-0000-7000-8000-000000009999
assert_status 404 "账号不存在"
assert_reason INSTITUTION_ACCOUNT_NOT_FOUND "账号不存在"

http_call PUT "/v1/institution-accounts/${ACC1}" '{"account":{"display_name":"操作员乙","login_phone":"13800138005"},"update_mask":"displayName,loginPhone"}'
assert_status 200 "更新账号显示名称与手机号"
assert_field displayName "操作员乙" "更新后显示名称"
assert_field loginPhoneMasked "138****8005" "更新后手机号"
http_call PUT "/v1/institution-accounts/${ACC1}" "{\"account\":{\"login_phone\":\"13800138004\"},\"update_mask\":\"loginPhone\"}"
assert_status 409 "更新为重复手机号"
assert_reason INSTITUTION_ACCOUNT_PHONE_EXISTS "更新为重复手机号"
http_call PUT "/v1/institution-accounts/${ACC1}" '{"account":{"login_phone":"123"},"update_mask":"loginPhone"}'
assert_status 400 "更新非法手机号"
assert_reason INVALID_INSTITUTION_ACCOUNT_PARAMETER "更新非法手机号"
http_call PUT "/v1/institution-accounts/${ACC1}" '{"account":{"display_name":""},"update_mask":"displayName"}'
assert_status 200 "清空显示名称"
python3 - "$BODY_FILE" <<'PY' || fail "清空显示名称响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("displayName") in (None, ""), d
assert d.get("loginPhoneMasked") == "138****8005", d
PY
pass "机构账号列表、详情与更新正常"

# 6. 登录失败、停用校验与 pending 机构登录
inst_login "13800138005" "Wrong@123"
assert_status 401 "错误密码"
assert_reason INVALID_INSTITUTION_CREDENTIALS "错误密码"
inst_login "13900139000" "Init@12345"
assert_status 401 "未知手机号与错误密码统一 reason"
assert_reason INVALID_INSTITUTION_CREDENTIALS "未知手机号"
inst_login "" ""
assert_status 401 "空凭证"
assert_reason INVALID_INSTITUTION_CREDENTIALS "空凭证"
inst_login "13800138003" "Init@12345"
assert_status 403 "停用机构禁止登录"
assert_reason INSTITUTION_DISABLED "停用机构禁止登录"

# 停用账号后禁止登录
http_call POST "/v1/institution-accounts/${ACC_DISABLED}/disable" '{}'
assert_status 200 "停用机构账号"
assert_field status disabled "停用后状态"
inst_login "13800138006" "Init@12345"
assert_status 403 "停用账号禁止登录"
assert_reason INSTITUTION_ACCOUNT_DISABLED "停用账号禁止登录"
inst_login "13800138006" "Wrong@123"
assert_status 401 "停用账号错误密码统一返回凭证错误"
assert_reason INVALID_INSTITUTION_CREDENTIALS "停用账号错误密码"

# pending 机构可登录并 current
inst_login "13800138002" "Init@12345"
assert_status 200 "待审核机构账号登录"
PENDING_TOKEN="$(json_field token)"
assert_field expiresIn 604800 "登录有效期"
python3 - "$BODY_FILE" "$ACC_PENDING" "$IP" <<'PY' || fail "待审核机构登录响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("token"), d
assert str(d.get("expiresIn")) == "604800", d
acct = d.get("account") or {}
assert acct.get("id") == sys.argv[2], acct
assert acct.get("institutionId") == sys.argv[3], acct
assert acct.get("loginPhoneMasked") == "138****8002", acct
assert acct.get("lastLoginAt"), acct
inst = d.get("institution") or {}
assert inst.get("id") == sys.argv[3] and inst.get("status") == "pending", inst
PY
python3 - "$PENDING_TOKEN" "$IP" "$ACC_PENDING" <<'PY' || fail "机构 JWT claims 异常"
import base64, json, sys
token, inst_id, acct_id = sys.argv[1:4]
parts = token.split(".")
assert len(parts) == 3, token
payload = parts[1] + "=" * (-len(parts[1]) % 4)
claims = json.loads(base64.urlsafe_b64decode(payload))
assert claims.get("aud") == ["institution"], claims
assert claims.get("institution_id") == inst_id, claims
assert claims.get("account_id") == acct_id, claims
allowed = {"institution_id", "account_id", "aud", "exp", "nbf", "iat", "iss", "sub", "jti"}
assert set(claims.keys()) <= allowed, claims
for forbidden in ("id", "access", "identity_id", "phone", "login_phone", "password"):
    assert forbidden not in claims, claims
PY

bearer_call GET /v1/institution/auth/current "$PENDING_TOKEN"
assert_status 200 "待审核机构 current"
python3 - "$BODY_FILE" "$ACC_PENDING" "$IP" <<'PY' || fail "待审核机构 current 响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert (d.get("account") or {}).get("id") == sys.argv[2], d
assert (d.get("institution") or {}).get("status") == "pending", d
PY
bearer_call POST /v1/institution/auth/logout "$PENDING_TOKEN" '{}'
assert_status 200 "机构登出"
pass "机构登录失败统一 reason、停用拦截、pending 可登录 current 与机构 JWT claims 正常"

# 7. 正常机构登录与当前身份/交叉 token 隔离
inst_login "13800138005" "Init@12345"
assert_status 200 "正常机构账号登录"
ACTIVE_TOKEN="$(json_field token)"
python3 - "$BODY_FILE" "$ACC1" "$IA" <<'PY' || fail "正常机构登录响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
acct = d.get("account") or {}
assert acct.get("id") == sys.argv[2], d
assert acct.get("loginPhoneMasked") == "138****8005", d
assert acct.get("lastLoginAt"), d
inst = d.get("institution") or {}
assert inst.get("id") == sys.argv[3] and inst.get("status") == "active", d
PY
bearer_call GET /v1/institution/auth/current "$ACTIVE_TOKEN"
assert_status 200 "正常机构 current"
python3 - "$BODY_FILE" <<'PY' || fail "current 返回脱敏手机号异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
acct = d.get("account") or {}
assert acct.get("loginPhoneMasked") == "138****8005", d
assert (d.get("institution") or {}).get("status") == "active", d
PY

# 未登录/管理员/用户 token 访问机构接口
http_call GET /v1/institution/auth/current "" 0
assert_status 401 "无凭证访问机构 current"
# 管理员 cookie 访问机构接口
curl -sS -o "$BODY_FILE" -w '%{http_code}' -X GET \
  -H 'Accept: application/protojson' -b "$JAR" "${BASE}/v1/institution/auth/current" > "$TMP_DIR/status.txt"
HTTP_STATUS="$(cat "$TMP_DIR/status.txt")"
assert_status 401 "管理员 cookie 访问机构 current"
# 管理员 Bearer 访问机构接口
ADMIN_TOKEN="$(python3 - "$JAR" <<'PY'
import sys
for line in open(sys.argv[1], encoding="utf-8"):
    if "\taccess_token\t" in line:
        print(line.strip().split("\t")[-1])
PY
)"
bearer_call GET /v1/institution/auth/current "$ADMIN_TOKEN"
assert_status 401 "管理员 Bearer 访问机构 current"

# 用户 token（微信 mock 登录）访问机构接口应 401
http_call POST /v1/auth/wx-login '{"code":"mock:inst-openid:inst-union:1","nickname":"跨端用户"}' 0
assert_status 200 "获取用户 token"
USER_TOKEN="$(json_field token)"
bearer_call GET /v1/institution/auth/current "$USER_TOKEN"
assert_status 401 "用户 Bearer 访问机构 current"

# 机构 token 不可访问后台/用户接口
bearer_call GET /v1/institutions "$ACTIVE_TOKEN"
assert_status 401 "机构 Bearer 访问管理员接口"
bearer_call PUT /v1/auth/phone "$ACTIVE_TOKEN" '{"phone_code":"mock:13800138000"}'
assert_status 401 "机构 Bearer 访问用户接口"
# 管理员 cookie 仍可正常访问后台接口
http_call GET /v1/institutions
assert_status 200 "管理员 cookie 后台接口不受影响"
pass "交叉 token 隔离与既有管理员/用户鉴权不受影响"

# 8. 重置密码、停用/启用
http_call POST "/v1/institution-accounts/${ACC1}/reset-password" '{"password":"1234567"}'
assert_status 400 "重置密码过短"
assert_reason INVALID_INSTITUTION_ACCOUNT_PARAMETER "重置密码过短"
http_call POST "/v1/institution-accounts/${ACC1}/reset-password" '{"password":"NewPass@123"}'
assert_status 200 "重置密码"
inst_login "13800138005" "Init@12345"
assert_status 401 "旧密码登录失败"
assert_reason INVALID_INSTITUTION_CREDENTIALS "旧密码登录失败"
inst_login "13800138005" "NewPass@123"
assert_status 200 "新密码登录成功"
ACTIVE_TOKEN="$(json_field token)"

http_call POST "/v1/institution-accounts/${ACC1}/disable" '{}'
assert_status 200 "停用账号"
assert_field status disabled "停用后状态 disabled"
inst_login "13800138005" "NewPass@123"
assert_status 403 "停用后登录失败"
assert_reason INSTITUTION_ACCOUNT_DISABLED "停用后登录失败"
http_call POST "/v1/institution-accounts/${ACC1}/enable" '{}'
assert_status 200 "重新启用账号"
assert_field status active "启用后状态 active"
inst_login "13800138005" "NewPass@123"
assert_status 200 "启用后登录成功"
ACTIVE_TOKEN="$(json_field token)"
pass "重置密码、停用与启用账号正常"

# 9. 审计日志校验
http_call GET "/v1/admin-logs?action=admin.institution_account.create&target_id=${ACC1}"
assert_status 200 "查询账号创建审计"
python3 - "$BODY_FILE" "$ACC1" "$ADMIN_ID" <<'PY' || fail "创建账号审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
log = logs[0]
assert log.get("adminId") == sys.argv[3] and log.get("action") == "admin.institution_account.create", log
assert log.get("targetType") == "institution_account" and log.get("targetId") == sys.argv[2], log
raw = log.get("detail") or ""
assert "13800138000" not in raw, raw
detail = json.loads(raw)
assert detail.get("before") is None, detail
assert detail.get("after", {}).get("status") == "active", detail
assert detail.get("after", {}).get("login_phone") == "138****8000", detail
assert "password" not in raw.lower() or "password_hash" not in raw.lower(), raw
PY

http_call GET "/v1/admin-logs?action=admin.institution_account.update&target_id=${ACC1}&page_size=10"
assert_status 200 "查询账号更新审计"
python3 - "$BODY_FILE" "$ACC1" <<'PY' || fail "更新账号审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) >= 2, logs
for log in logs:
    assert log.get("action") == "admin.institution_account.update", log
    assert log.get("targetType") == "institution_account" and log.get("targetId") == sys.argv[2], log
    detail = json.loads(log.get("detail") or "{}")
    assert detail.get("before") is not None and detail.get("after") is not None, detail
    raw = log.get("detail") or ""
    for phone in ("13800138000", "13800138005"):
        assert phone not in raw, raw
PY

http_call GET "/v1/admin-logs?action=admin.institution_account.disable&target_id=${ACC1}"
assert_status 200 "查询账号停用审计"
python3 - "$BODY_FILE" "$ACC1" <<'PY' || fail "停用账号审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
detail = json.loads(logs[0].get("detail") or "{}")
assert logs[0].get("action") == "admin.institution_account.disable", logs
assert detail["before"]["status"] == "active" and detail["after"]["status"] == "disabled", detail
PY

http_call GET "/v1/admin-logs?action=admin.institution_account.enable&target_id=${ACC1}"
assert_status 200 "查询账号启用审计"
python3 - "$BODY_FILE" "$ACC1" <<'PY' || fail "启用账号审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
assert logs[0].get("action") == "admin.institution_account.enable", logs
PY

http_call GET "/v1/admin-logs?action=admin.institution_account.reset_password&target_id=${ACC1}"
assert_status 200 "查询重置密码审计"
python3 - "$BODY_FILE" "$ACC1" <<'PY' || fail "重置密码审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
raw = logs[0].get("detail") or ""
assert "NewPass@123" not in raw and "Init@12345" not in raw, raw
detail = json.loads(raw)
assert detail.get("password_changed") is True, detail
PY

# 机构侧登录/登出审计（系统动作 admin_id 为空）
http_call GET '/v1/admin-logs?action=institution.account.login&target_type=institution_account&page_size=30'
assert_status 200 "查询机构登录审计"
python3 - "$BODY_FILE" "$ACC_PENDING" "$ACC1" <<'PY' || fail "机构登录审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) >= 8, logs
success_ids = {l.get("targetId") for l in logs if json.loads(l.get("detail") or "{}").get("success") is True}
assert sys.argv[2] in success_ids and sys.argv[3] in success_ids, (success_ids, logs)
failures = [l for l in logs if json.loads(l.get("detail") or "{}").get("success") is False]
assert failures, logs
for log in logs:
    assert log.get("adminId") in (None, ""), log
    assert log.get("targetType") == "institution_account", log
    raw = log.get("detail") or ""
    for phone in ("13800138005", "13800138003", "13800138006", "13900139000"):
        assert phone not in raw, raw
PY

http_call GET "/v1/admin-logs?action=institution.account.logout&target_id=${ACC_PENDING}"
assert_status 200 "查询机构登出审计"
python3 - "$BODY_FILE" "$ACC_PENDING" <<'PY' || fail "机构登出审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
assert logs[0].get("action") == "institution.account.logout" and logs[0].get("targetId") == sys.argv[2], logs
assert logs[0].get("adminId") in (None, ""), logs
PY
pass "后台与机构侧审计日志正常"

# 10. 数据库表结构、索引、约束与落库校验
python3 - "$DB_FILE" "$ADMIN_ID" "$IA" "$IP" "$ACC1" "$ACC2" "$ACC_PENDING" "$ACC_DISABLED" <<'PY' || fail "数据库校验失败"
import json, sqlite3, sys
db, admin_id, ia, ip, acc1, acc2, acc_pending, acc_disabled = sys.argv[1:9]
con = sqlite3.connect(db)
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "institution_accounts" in tables, tables
cols = [c[1] for c in con.execute('pragma table_info("institution_accounts")')]
for c in ("id", "institution_id", "login_phone", "password_hash", "display_name", "status", "last_login_at", "created_at", "updated_at"):
    assert c in cols, (c, cols)
assert "updated_at" in cols

idx = {r[0]: (r[1] or "") for r in con.execute("select name, sql from sqlite_master where type='index'")}
assert "uq_institution_accounts_phone" in idx and "UNIQUE" in idx["uq_institution_accounts_phone"].upper(), idx
assert "idx_institution_accounts_institution" in idx, idx
table_sql = con.execute("select sql from sqlite_master where type='table' and name='institution_accounts'").fetchone()[0]
assert "active" in table_sql, table_sql

rows = {r[0]: r for r in con.execute(
    "select id, institution_id, login_phone, password_hash, display_name, status, last_login_at, created_at, updated_at from institution_accounts")}
assert len(rows) == 5, rows
r1 = rows[acc1]
assert r1[1] == ia and r1[2] == "13800138005" and r1[5] == "active", r1
assert r1[3].startswith("$2") and r1[3] != "NewPass@123", r1
assert r1[4] is None, r1
assert r1[6] is not None, r1
assert r1[7] is not None and r1[8] is not None, r1
rp = rows[acc_pending]
assert rp[1] == ip and rp[2] == "13800138002" and rp[5] == "active" and rp[6] is not None, rp
rd = rows[acc_disabled]
assert rd[5] == "disabled", rd
assert rows[acc2][2] == "13800138004", rows[acc2]
assert len([1 for r in rows.values() if r[2] == "13800138003"]) == 1

# 唯一约束真实生效
def expect_integrity_error(sql, params=()):
    try:
        con.execute(sql, params)
        con.commit()
    except sqlite3.IntegrityError:
        con.rollback()
        return
    raise AssertionError("期望数据库约束拒绝: " + sql)

expect_integrity_error(
    "insert into institution_accounts (id, institution_id, login_phone, password_hash, status, created_at, updated_at) values (?, ?, ?, ?, ?, current_timestamp, current_timestamp)",
    ("01920000-0000-7000-8000-00000000bb01", ia, "13800138005", "$2a$10$dup", "active"))

# 审计落库校验
log_rows = con.execute(
    "select admin_id, action, target_type, target_id, detail from admin_logs where target_type = 'institution_account'").fetchall()
assert log_rows, "缺少机构账号审计日志"
by_action = {}
for admin, action, tt, tid, detail in log_rows:
    if action.startswith("admin.institution_account."):
        assert admin == admin_id, (action, admin, admin_id)
    else:
        assert admin is None, (action, admin)
    assert tt == "institution_account", (action, tt)
    by_action.setdefault(action, []).append((tid, json.loads(detail or "{}")))
for action in ("admin.institution_account.create", "admin.institution_account.update",
               "admin.institution_account.disable", "admin.institution_account.enable",
               "admin.institution_account.reset_password"):
    assert action in by_action, (action, by_action.keys())
assert any(tid == acc1 for tid, _ in by_action["admin.institution_account.create"]), by_action
assert any(tid == acc_pending and d.get("success") is True for tid, d in by_action["institution.account.login"]), by_action
assert any(tid == acc1 and d.get("success") is True for tid, d in by_action["institution.account.login"]), by_action
assert any(tid == acc1 and d.get("success") is False for tid, d in by_action["institution.account.login"]), by_action
assert any(tid == acc_pending for tid, _ in by_action["institution.account.logout"]), by_action
# 审计详情不得包含明文手机号或密码
for action, items in by_action.items():
    for _, detail in items:
        raw = json.dumps(detail, ensure_ascii=False)
        for phone in ("13800138000", "13800138002", "13800138003", "13800138004", "13800138005", "13800138006", "13900139000"):
            assert phone not in raw, (action, raw)
        assert "Init@12345" not in raw and "NewPass@123" not in raw, (action, raw)
PY
pass "数据库表结构、唯一索引、约束、落库数据与审计详情脱敏校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
