#!/usr/bin/env bash
# T34 角色权限矩阵与账号安全（RBAC / token 吊销 / 登录失败锁定 / 关键接口限流）测试脚本
#
# 覆盖：
#   - 角色矩阵：cs 可只读各业务模块、写操作 403；cs 可按文档登记（工单/退款/催收标记/音频核对）；
#     管理员账号管理仅 super_admin；导出仅 admin/super_admin（cs 403）；admin 不能管理管理员账号；
#     机构 token / 用户 token 不能访问管理端接口。
#   - 停用账号立即失效：停用后旧 cookie 立即 401；重新启用必须重新登录；登出后旧 cookie 黑名单 401。
#   - 登录失败锁定：连续 5 次密码错误锁定，锁定期间正确密码也返回 ADMIN_LOGIN_LOCKED；
#     不存在账号保持统一错误并同样累计锁定；触发锁定写 admin.login_locked 审计。
#   - 关键接口限流：登录/公开 H5/公开只读/短信/手机号查看触发 429 TOO_MANY_REQUESTS，
#     且不误伤其他路由；环境变量可覆盖阈值；默认管理员登录 10 次/分钟/IP 验证。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18134}"
GRPC_PORT="${GRPC_PORT:-19134}"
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

JAR="$TMP_DIR/admin.txt"
CS_JAR="$TMP_DIR/cs.txt"
ADMIN2_JAR="$TMP_DIR/admin2.txt"
ADMIN2_NEW_JAR="$TMP_DIR/admin2_new.txt"
BODY_FILE="$TMP_DIR/body.json"
OUT_FILE="$TMP_DIR/out.bin"
touch "$JAR" "$CS_JAR" "$ADMIN2_JAR" "$ADMIN2_NEW_JAR"

pass_count=0
fail() {
  echo "FAIL: $*" >&2
  if [[ -f "$BODY_FILE" ]]; then
    echo "响应体: $(cat "$BODY_FILE" 2>/dev/null | head -c 2000)" >&2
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

login_jar() {
  local jar="$1" username="$2" password="$3"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    -b "$jar" -c "$jar" --data "{\"username\":\"${username}\",\"password\":\"${password}\"}" \
    "${BASE}/v1/admins/login")" || fail "登录请求失败 ${username}"
}

raw_request() {
  local method="$1" path="$2" data="${3:-}"
  local -a extra=()
  shift 3 || true
  while [[ $# -gt 0 ]]; do
    extra+=("$1")
    shift
  done
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' "${extra[@]}")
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

assert_denied() {
  local desc="$1"
  assert_status 403 "$desc"
  assert_reason PERMISSION_DENIED "$desc"
}

start_server() {
  : > "$TMP_DIR/server.log"
  env WECHAT_AUTH_MOCK=1 WECHAT_MP_APPID=wxmockapp "$@" WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
  SERVER_PID=$!
  for _ in $(seq 1 50); do
    if curl -s -o /dev/null "${BASE}/v1/admins/login"; then
      return 0
    fi
    if ! kill -0 "$SERVER_PID" 2>/dev/null; then
      fail "服务启动失败"
    fi
    sleep 0.2
  done
  curl -s -o /dev/null "${BASE}/v1/admins/login" || fail "服务未就绪"
}

stop_server() {
  if [[ -n "$SERVER_PID" ]] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  SERVER_PID=""
}

echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server

# ============================================================================
# 阶段一：角色矩阵 / 吊销 / 锁定 / 限流（注入较低限流阈值便于触发）
# ============================================================================
start_server \
  RATE_LIMIT_ADMIN_LOGIN=100/60s \
  RATE_LIMIT_SMS_SEND=3/60s \
  RATE_LIMIT_PHONE_VIEW=3/60s \
  RATE_LIMIT_PUBLIC_H5=3/60s \
  RATE_LIMIT_PUBLIC_READ=3/60s
pass "服务启动成功 (${BASE})"

go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null

# 1. 准备超级管理员 / 普通管理员 / 客服账号
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "超级管理员登录"
http_call POST /v1/admins/create '{"admin":{"username":"cs01","password":"Init@12345","role":"cs","name":"客服甲"}}'
assert_status 200 "创建客服账号"
CS_ID="$(json_field id)"
http_call POST /v1/admins/create '{"admin":{"username":"admin2","password":"Admin@12345","role":"admin","name":"管理员乙"}}'
assert_status 200 "创建普通管理员账号"
ADMIN2_ID="$(json_field id)"
http_call POST /v1/admins/create '{"admin":{"username":"lockuser","password":"Lock@12345","role":"cs","name":"锁定测试账号"}}'
assert_status 200 "创建锁定测试账号"
http_call POST /v1/admins/create '{"admin":{"username":"lockuser2","password":"Lock@12345","role":"cs","name":"停用测试账号"}}'
assert_status 200 "创建停用测试账号"
http_call POST /v1/admins/create '{"admin":{"username":"lockuser3","password":"Lock@12345","role":"cs","name":"登出测试账号"}}'
assert_status 200 "创建登出测试账号"
login_jar "$CS_JAR" cs01 "Init@12345"
assert_status 200 "客服登录"
login_jar "$ADMIN2_JAR" admin2 "Admin@12345"
assert_status 200 "普通管理员登录"

# 2. 角色矩阵：客服可只读各业务模块
for path in \
  /v1/events /v1/seasons /v1/players /v1/registrations /v1/waitlists \
  /v1/add-ons /v1/orders /v1/payments /v1/refund-tickets /v1/public-links \
  /v1/lottery-sessions /v1/messages /v1/boards /v1/prizes /v1/users \
  /v1/cs-tickets /v1/audio-review/sessions /v1/materials/missing; do
  jar_call "$CS_JAR" GET "$path"
  assert_status 200 "客服只读 ${path}"
done
pass "客服只读各业务查询接口保持可用"

# 3. 客服写操作按规范 403（机构域维持 admin 专属）
FAKE_UUID="01920000-0000-7000-8000-000000000099"
for spec in \
  "POST /v1/seasons {\"season\":{\"name\":\"x\"}}" \
  "POST /v1/events {}" \
  "POST /v1/players {}" \
  "POST /v1/orders {}" \
  "POST /v1/waitlists {}" \
  "POST /v1/add-ons {}" \
  "POST /v1/messages {}" \
  "POST /v1/boards {}" \
  "PUT /v1/contents/announcement {\"value\":\"{}\"}" \
  "POST /v1/refund-tickets/${FAKE_UUID}/approve {}" \
  "POST /v1/events/${FAKE_UUID}/publish {}" \
  "POST /v1/registrations/${FAKE_UUID}/withdraw {}" \
  "POST /v1/players/${FAKE_UUID}/merge {}" \
  "POST /v1/messages/${FAKE_UUID}/send {}"; do
  read -r method path data <<< "$spec"
  jar_call "$CS_JAR" "$method" "$path" "$data"
  assert_denied "客服写操作 ${method} ${path}"
done
jar_call "$CS_JAR" GET /v1/orders/export
assert_denied "客服导出订单"
jar_call "$CS_JAR" GET /v1/admin-logs
assert_denied "客服查看操作日志"
jar_call "$CS_JAR" GET /v1/institutions
assert_denied "客服查看机构列表"
jar_call "$CS_JAR" GET /v1/institution-accounts
assert_denied "客服查看机构账号列表"
jar_call "$CS_JAR" GET /v1/institution-attributions
assert_denied "客服查看机构归属列表"
jar_call "$CS_JAR" GET "/v1/events/${FAKE_UUID}/institution-rates"
assert_denied "客服查看赛事返点"
pass "客服写操作/敏感管理域统一 403 PERMISSION_DENIED"

# 4. 文档允许的客服登记动作
jar_call "$CS_JAR" POST /v1/cs-tickets '{"type":"refund","user_name":"张小雨","phone":"13812345678","content":"客服登记工单"}'
assert_status 200 "客服登记工单"
TICKET_ID="$(json_field id)"
jar_call "$CS_JAR" PUT "/v1/cs-tickets/${TICKET_ID}" '{"status":"processing","remark":"处理中"}'
assert_status 200 "客服更新自己登记的工单"
jar_call "$CS_JAR" POST /v1/audio-review/sessions '{"title":"客服音频核对批次"}'
assert_status 200 "客服创建音频核对批次"
jar_call "$CS_JAR" POST /v1/refund-tickets "{\"order_id\":\"${FAKE_UUID}\",\"reason\":\"客服代录退款诉求\"}"
if [[ "$HTTP_STATUS" == "403" ]]; then
  fail "客服登记退款工单不应返回 403"
fi
assert_status 404 "客服登记退款工单（订单不存在 404）"
assert_reason ORDER_NOT_FOUND "客服登记退款工单订单不存在"
jar_call "$CS_JAR" POST "/v1/registrations/${FAKE_UUID}/materials/contacts" '{"note":"已电话提醒"}'
if [[ "$HTTP_STATUS" == "403" ]]; then
  fail "客服资料催收联系标记不应返回 403"
fi
pass "客服登记类动作（工单/退款/催收标记/音频核对）按文档允许"

# 5. 账号管理仅 super_admin；admin 不能越权管理管理员账号
jar_call "$ADMIN2_JAR" GET /v1/admins/list
assert_denied "普通管理员查看管理员列表"
jar_call "$ADMIN2_JAR" GET "/v1/admins/${CS_ID}"
assert_denied "普通管理员查看管理员详情"
jar_call "$ADMIN2_JAR" POST /v1/admins/create '{"admin":{"username":"x1","password":"Init@12345","role":"cs","name":"x"}}'
assert_denied "普通管理员创建管理员"
jar_call "$ADMIN2_JAR" PUT /v1/admins/update "{\"admin\":{\"id\":\"${CS_ID}\",\"status\":\"disabled\"},\"update_mask\":\"status\"}"
assert_denied "普通管理员更新管理员"
jar_call "$ADMIN2_JAR" DELETE "/v1/admins/${CS_ID}"
assert_denied "普通管理员删除管理员"
jar_call "$CS_JAR" GET /v1/admins/list
assert_denied "客服查看管理员列表"
jar_call "$CS_JAR" POST /v1/admins/create '{"admin":{"username":"x2","password":"Init@12345","role":"cs","name":"x"}}'
assert_denied "客服创建管理员"
http_call GET /v1/admins/list
assert_status 200 "超级管理员查看管理员列表"
http_call GET /v1/admin-logs
assert_status 200 "超级管理员查看操作日志"
jar_call "$ADMIN2_JAR" GET /v1/admin-logs
assert_status 200 "普通管理员可查操作日志"
pass "管理员账号管理 super_admin 专属、admin 不越权"

# 6. 停用账号立即失效 + 重新启用需重新登录
jar_call "$ADMIN2_JAR" GET /v1/admins/current
assert_status 200 "停用前普通管理员 token 可用"
http_call PUT /v1/admins/update "{\"admin\":{\"id\":\"${ADMIN2_ID}\",\"status\":\"disabled\"},\"update_mask\":\"status\"}"
assert_status 200 "超级管理员停用普通管理员"
jar_call "$ADMIN2_JAR" GET /v1/admins/current
assert_status 401 "停用后旧 token 立即失效"
assert_reason UNAUTHENTICATED "停用后旧 token reason"
jar_call "$ADMIN2_JAR" GET /v1/events
assert_status 401 "停用后旧 token 访问业务接口立即失效"
login_jar "$ADMIN2_NEW_JAR" admin2 "Admin@12345"
assert_status 403 "停用账号登录"
assert_reason ADMIN_DISABLED "停用账号登录 reason"
# 重新启用后旧 token 仍保持吊销，必须重新登录
http_call PUT /v1/admins/update "{\"admin\":{\"id\":\"${ADMIN2_ID}\",\"status\":\"active\"},\"update_mask\":\"status\"}"
assert_status 200 "重新启用普通管理员"
jar_call "$ADMIN2_JAR" GET /v1/admins/current
assert_status 401 "重新启用后旧 token 仍不可用"
login_jar "$ADMIN2_NEW_JAR" admin2 "Admin@12345"
assert_status 200 "重新启用后重新登录"
jar_call "$ADMIN2_NEW_JAR" GET /v1/admins/current
assert_status 200 "新 token 可用"
pass "停用账号旧 token 立即失效、重新启用需重新登录"

# 7. 登出吊销当前 token（旧 cookie 黑名单失效）
login_jar "$CS_JAR" cs01 "Init@12345"
assert_status 200 "客服重新登录用于登出测试"
CS_TOKEN="$(awk '$6=="access_token"{print $7}' "$CS_JAR" | tail -1)"
[[ -n "$CS_TOKEN" ]] || fail "未能从 cookie jar 提取 access_token"
raw_request GET /v1/admins/current "" -H "Cookie: access_token=${CS_TOKEN}"
assert_status 200 "登出前原始 cookie 可用"
jar_call "$CS_JAR" POST /v1/admins/logout '{}'
assert_status 200 "客服登出"
raw_request GET /v1/admins/current "" -H "Cookie: access_token=${CS_TOKEN}"
assert_status 401 "登出后旧 cookie 立即失效"
assert_reason UNAUTHENTICATED "登出后旧 cookie reason"
# 登出只吊销当前 token，不影响同账号其他会话（重新登录可用）
login_jar "$CS_JAR" cs01 "Init@12345"
assert_status 200 "登出后可重新登录"
pass "登出后旧 cookie 进入黑名单立即失效"

# 8. 登录失败锁定：连续 5 次错误锁定 15 分钟
for i in 1 2 3 4; do
  http_call POST /v1/admins/login '{"username":"lockuser","password":"wrong"}' 0
  assert_status 401 "锁定测试第 ${i} 次错误密码"
  assert_reason INVALID_CREDENTIALS "第 ${i} 次错误密码 reason"
done
http_call POST /v1/admins/login '{"username":"lockuser","password":"wrong"}' 0
assert_status 401 "第 5 次错误密码触发锁定"
assert_reason ADMIN_LOGIN_LOCKED "第 5 次错误密码锁定 reason"
http_call POST /v1/admins/login '{"username":"lockuser","password":"Lock@12345"}' 0
assert_status 401 "锁定期间正确密码仍被拒绝"
assert_reason ADMIN_LOGIN_LOCKED "锁定期间正确密码 reason"
# 不存在账号：前 4 次与错误密码统一错误，第 5 次同样触发锁定（防枚举）
for i in 1 2 3 4; do
  http_call POST /v1/admins/login '{"username":"nonexistent_user","password":"wrong"}' 0
  assert_status 401 "不存在账号第 ${i} 次失败"
  assert_reason INVALID_CREDENTIALS "不存在账号第 ${i} 次 reason"
done
http_call POST /v1/admins/login '{"username":"nonexistent_user","password":"wrong"}' 0
assert_status 401 "不存在账号第 5 次触发锁定"
assert_reason ADMIN_LOGIN_LOCKED "不存在账号锁定 reason"
# 锁定触发写系统动作审计 admin.login_locked
http_call GET '/v1/admin-logs?action=admin.login_locked&page_size=10'
assert_status 200 "查询登录锁定审计"
python3 - "$BODY_FILE" <<'PY' || fail "锁定审计异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
logs = d.get("logs") or []
assert len(logs) >= 2, logs
for log in logs:
    assert log.get("adminId") in (None, ""), log
    assert log.get("action") == "admin.login_locked", log
PY
pass "连续 5 次密码错误锁定、统一锁定 reason、防枚举与锁定审计正常"

# 9. 机构 token / 用户 token 不能访问管理端接口
http_call POST /v1/institutions '{"name":"权限隔离机构","referral_code":"RBAC-001"}'
assert_status 200 "创建机构"
INST_ID="$(json_field id)"
http_call POST "/v1/institutions/${INST_ID}/status" '{"status":"active"}'
assert_status 200 "启用机构"
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${INST_ID}\",\"login_phone\":\"13800138000\",\"password\":\"Init@12345\"}}"
assert_status 200 "创建机构账号"
INST_LOGIN_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
  -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
  --data '{"login_phone":"13800138000","password":"Init@12345"}' \
  "${BASE}/v1/institution/auth/login")"
[[ "$INST_LOGIN_STATUS" == "200" ]] || fail "机构账号登录失败 status=${INST_LOGIN_STATUS}"
INST_TOKEN="$(json_field token)"
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
  -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
  --data '{"code":"mock:rbac-openid:rbac-union:1","nickname":"RBAC用户"}' "${BASE}/v1/auth/wx-login")"
[[ "$HTTP_STATUS" == "200" ]] || fail "小程序登录失败 status=${HTTP_STATUS}"
USER_TOKEN="$(json_field token)"
raw_request GET /v1/events "" -H "Authorization: Bearer ${INST_TOKEN}"
assert_status 401 "机构 token(Bearer) 访问管理端"
raw_request GET /v1/events "" -H "Cookie: access_token=${INST_TOKEN}"
assert_status 401 "机构 token(Cookie) 访问管理端"
raw_request GET /v1/events "" -H "Authorization: Bearer ${USER_TOKEN}"
assert_status 401 "用户 token(Bearer) 访问管理端"
raw_request GET /v1/events "" -H "Cookie: access_token=${USER_TOKEN}"
assert_status 401 "用户 token(Cookie) 访问管理端"
pass "机构 token / 用户 token 不能访问管理端接口"

# 10. 关键接口限流（阶段一使用覆盖阈值验证 429 与路由/账号隔离）
# 10.1 短信发送（按账号，3/60s）
for i in 1 2 3; do
  http_call POST /v1/messages/dispatch '{}'
  if [[ "$HTTP_STATUS" == "429" ]]; then
    fail "短信第 ${i} 次不应限流"
  fi
done
http_call POST /v1/messages/dispatch '{}'
assert_status 429 "短信发送触发限流"
assert_reason TOO_MANY_REQUESTS "短信发送限流 reason"
# 其他路由不受影响
http_call GET /v1/events
assert_status 200 "短信限流不误伤其他管理端路由"

# 10.2 手机号查看敏感接口（按账号，3/60s）
for i in 1 2 3; do
  http_call GET /v1/materials/missing
  if [[ "$HTTP_STATUS" == "429" ]]; then
    fail "手机号查看第 ${i} 次不应限流"
  fi
done
http_call GET /v1/materials/missing
assert_status 429 "手机号查看触发限流"
assert_reason TOO_MANY_REQUESTS "手机号查看限流 reason"
http_call GET /v1/orders
assert_status 200 "手机号查看限流不误伤普通查询"

# 10.3 公开 H5（按 IP，3/60s）
for i in 1 2 3; do
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -H 'Accept: application/protojson' \
    "${BASE}/h5/audio-review/ratelimit-probe")"
  if [[ "$HTTP_STATUS" == "429" ]]; then
    fail "公开 H5 第 ${i} 次不应限流"
  fi
done
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -H 'Accept: application/protojson' \
  "${BASE}/h5/audio-review/ratelimit-probe")"
assert_status 429 "公开 H5 触发限流"
assert_reason TOO_MANY_REQUESTS "公开 H5 限流 reason"

# 10.4 公开只读接口（按 IP，3/60s）
for i in 1 2 3; do
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -H 'Accept: application/protojson' "${BASE}/v1/config")"
  if [[ "$HTTP_STATUS" == "429" ]]; then
    fail "公开只读第 ${i} 次不应限流"
  fi
done
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -H 'Accept: application/protojson' "${BASE}/v1/config")"
assert_status 429 "公开只读触发限流"
assert_reason TOO_MANY_REQUESTS "公开只读限流 reason"
# 管理端路由与公开只读类别隔离
http_call GET /v1/events
assert_status 200 "公开限流不误伤管理端路由"
pass "关键接口限流触发 429 且不误伤正常路由/账号"

# 11. IP 维度辅助锁定：同一 IP 跨账号累计 20 次失败后锁定（账号主规则之外的辅助规则）
# 之前已累计 10 次失败（lockuser 5 + nonexistent 5），再失败 10 次触发 IP 锁定。
for i in $(seq 1 9); do
  http_call POST /v1/admins/login "{\"username\":\"ip_probe_${i}\",\"password\":\"wrong\"}" 0
  assert_status 401 "IP 辅助锁定第 ${i} 次失败"
  assert_reason INVALID_CREDENTIALS "IP 辅助锁定第 ${i} 次 reason"
done
http_call POST /v1/admins/login '{"username":"ip_probe_10","password":"wrong"}' 0
assert_status 401 "同 IP 第 20 次失败触发辅助锁定"
assert_reason ADMIN_LOGIN_LOCKED "IP 辅助锁定 reason"
# IP 锁定期间即使正确账号密码也被拒绝
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 0
assert_status 401 "IP 辅助锁定期间正确密码仍被拒绝"
assert_reason ADMIN_LOGIN_LOCKED "IP 辅助锁定期间正确密码 reason"
pass "登录失败 IP 维度辅助锁定正常"

stop_server

# ============================================================================
# 阶段二：默认限流阈值验证（管理员登录 10 次/分钟/IP）
# ============================================================================
start_server
# 连续 10 次使用不同不存在账号错误登录（避免触发账号锁定，IP 辅助阈值 20 未到）
for i in $(seq 1 10); do
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    --data "{\"username\":\"ratelimit_probe_${i}\",\"password\":\"wrong\"}" \
    "${BASE}/v1/admins/login")"
  if [[ "$HTTP_STATUS" != "401" ]]; then
    fail "默认登录限流前 10 次应 401，第 ${i} 次实际=${HTTP_STATUS}"
  fi
done
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
  -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
  --data '{"username":"ratelimit_probe_11","password":"wrong"}' \
  "${BASE}/v1/admins/login")"
assert_status 429 "默认管理员登录第 11 次触发限流"
assert_reason TOO_MANY_REQUESTS "默认管理员登录限流 reason"
# 其他类别路由不受管理员登录限流影响
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -H 'Accept: application/protojson' "${BASE}/v1/config")"
assert_status 200 "登录限流不影响公开只读路由"
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
  -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
  --data '{"code":"mock:rbac-openid-2:rbac-union-2:1"}' "${BASE}/v1/auth/wx-login")"
assert_status 200 "登录限流不影响小程序登录路由"
pass "默认管理员登录 10 次/分钟/IP 限流与类别隔离正常"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
