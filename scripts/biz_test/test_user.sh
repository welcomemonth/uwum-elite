#!/usr/bin/env bash
# 用户与微信身份（users / user_wechat_identities）业务流程测试脚本
# 覆盖：微信静默登录（mock 微信接口）-> code 一次性校验 -> 同 openid 幂等登录 ->
#       小程序用户 JWT（仅 user_id + identity_id）-> 绑定手机号（Bearer 鉴权）->
#       多用户（含多个空 unionid）-> 后台用户列表（keyword/status/分页/报名次数）->
#       用户详情与微信子身份 -> 封禁/解封（封禁禁止登录）-> 后台换绑/清空手机号 ->
#       鉴权隔离与数据库约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18092}"
GRPC_PORT="${GRPC_PORT:-19092}"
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

# 使用小程序用户 Bearer token 调用接口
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

# 1. 构建并启动服务（开启微信 mock 模式）
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_AUTH_MOCK=1 WECHAT_MP_APPID=wxmockapp WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do
  if curl -s -o /dev/null "${BASE}/v1/users"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/users" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 管理员登录
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/users "" 0
assert_status 401 "未登录访问用户列表"
pass "管理员登录与未登录拦截正常"

# 3. 微信静默登录（mock 模式）
http_call POST /v1/auth/wx-login '{"code":"mock:openid-1:union-1:1","nickname":" 小雨 ","avatar_url":"https://a/1.png"}' 0
assert_status 200 "首次微信登录（免登录）"
assert_field isNew true "首次登录 is_new"
assert_field expiresIn 7200 "token 有效期"
python3 - "$BODY_FILE" <<'PY' || fail "首次登录响应异常"
import base64, json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
user = d.get("user") or {}
assert user.get("id"), d
assert user.get("nickname") == "小雨", user
assert user.get("avatarUrl") == "https://a/1.png", user
assert user.get("phoneMasked") in (None, ""), user
token = d.get("token", "")
assert token, d
payload_part = token.split(".")[1]
payload_part += "=" * (-len(payload_part) % 4)
claims = json.loads(base64.urlsafe_b64decode(payload_part))
assert claims.get("id") == user["id"], claims
assert claims.get("access") == "user", claims
assert claims.get("identity_id"), claims
assert "openid" not in json.dumps(claims), claims
assert "unionid" not in json.dumps(claims).lower(), claims
PY
USER1="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print((d.get("user") or {}).get("id", ""))
PY
)"
TOKEN1="$(json_field token)"
pass "首次微信登录创建用户与身份、JWT 仅含 user_id/identity_id"

# 同一 code 重复提交应失败
http_call POST /v1/auth/wx-login '{"code":"mock:openid-1:union-1:1"}' 0
assert_status 400 "重复 code"
assert_reason USER_WECHAT_CODE_INVALID "重复 code"

# 同一 openid 新 code 再次登录：复用用户，更新昵称，不覆盖未提交头像
http_call POST /v1/auth/wx-login '{"code":"mock:openid-1:union-1:2","nickname":"小雨改"}' 0
assert_status 200 "同 openid 再次登录"
python3 - "$BODY_FILE" "$USER1" <<'PY' || fail "再次登录响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
user = d.get("user") or {}
assert d.get("isNew") is False, d
assert user.get("id") == sys.argv[2], user
assert user.get("nickname") == "小雨改", user
assert user.get("avatarUrl") == "https://a/1.png", user
PY

# 参数校验
http_call POST /v1/auth/wx-login '{"code":"  "}' 0
assert_status 400 "空 code"
assert_reason USER_WECHAT_CODE_INVALID "空 code"
http_call POST /v1/auth/wx-login '{"code":"bad-code"}' 0
assert_status 400 "非法 code"
assert_reason USER_WECHAT_CODE_INVALID "非法 code"
pass "code 一次性与幂等登录正常"

# 4. 绑定手机号（Bearer 鉴权）
http_call PUT /v1/auth/phone '{"phone_code":"mock:13800138000"}' 1
assert_status 401 "缺少用户 Bearer token"
bearer_call PUT /v1/auth/phone "$TOKEN1" '{"phone_code":"mock:13800138000"}'
assert_status 200 "绑定手机号"
assert_field phoneMasked "138****8000" "手机号脱敏"
bearer_call PUT /v1/auth/phone "$TOKEN1" '{"phone_code":"mock:13800138000"}'
assert_status 400 "重复手机号 code"
assert_reason USER_WECHAT_CODE_INVALID "重复手机号 code"
bearer_call PUT /v1/auth/phone "$TOKEN1" '{"phone_code":"mock:12345"}'
assert_status 400 "非法手机号 code"
assert_reason USER_WECHAT_CODE_INVALID "非法手机号 code"
bearer_call PUT /v1/auth/phone "$TOKEN1" '{"phone_code":""}'
assert_status 400 "空手机号 code"
assert_reason USER_WECHAT_CODE_INVALID "空手机号 code"
pass "绑定手机号与 Bearer 鉴权正常"

# 5. 创建其他用户（含多个 unionid 为空）
http_call POST /v1/auth/wx-login '{"code":"mock:openid-2::1","nickname":"大卫"}' 0
assert_status 200 "创建用户二（无 unionid）"
assert_field isNew true "用户二 is_new"
USER2="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print((d.get("user") or {}).get("id", ""))
PY
)"
TOKEN2="$(json_field token)"
http_call POST /v1/auth/wx-login '{"code":"mock:openid-3::1","nickname":"王三"}' 0
assert_status 200 "创建用户三（无 unionid）"
assert_field isNew true "用户三 is_new"
USER3="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print((d.get("user") or {}).get("id", ""))
PY
)"
pass "多个空 unionid 用户创建成功"

# 6. 后台用户列表：筛选、关键词、分页、字段
http_call GET '/v1/users?page_size=10'
assert_status 200 "用户列表"
python3 - "$BODY_FILE" "$USER1" "$USER2" "$USER3" <<'PY' || fail "用户列表响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
users = d.get("users") or []
assert len(users) == 3, users
by_id = {u["id"]: u for u in users}
u1 = by_id[sys.argv[2]]
assert u1.get("nickname") == "小雨改", u1
assert u1.get("avatarUrl") == "https://a/1.png", u1
assert u1.get("phoneMasked") == "138****8000", u1
assert u1.get("unionId") == "union-1", u1
assert u1.get("status") == "active", u1
assert u1.get("registrationCount") == 0, u1
assert u1.get("createdAt") and u1.get("lastLoginAt"), u1
u2 = by_id[sys.argv[3]]
assert u2.get("unionId") in (None, ""), u2
assert u2.get("phoneMasked") in (None, ""), u2
assert sys.argv[4] in by_id, by_id
PY
http_call GET '/v1/users?keyword=%E5%B0%8F%E9%9B%A8'
assert_status 200 "按昵称搜索"
python3 - "$BODY_FILE" "$USER1" <<'PY' || fail "按昵称搜索结果异常"
import json, sys
users = json.load(open(sys.argv[1], encoding="utf-8")).get("users") or []
assert len(users) == 1 and users[0].get("id") == sys.argv[2], users
PY
http_call GET '/v1/users?keyword=1380013'
assert_status 200 "按手机号搜索"
python3 - "$BODY_FILE" "$USER1" <<'PY' || fail "按手机号搜索结果异常"
import json, sys
users = json.load(open(sys.argv[1], encoding="utf-8")).get("users") or []
assert len(users) == 1 and users[0].get("id") == sys.argv[2], users
PY
http_call GET '/v1/users?page_size=1'
assert_status 200 "用户列表分页第一页"
NEXT_TOKEN="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("users") or []) == 1, d
assert d.get("nextPageToken"), d
print(d["nextPageToken"])
PY
)" || fail "分页响应异常"
http_call GET "/v1/users?page_size=1&page_token=${NEXT_TOKEN}"
assert_status 200 "用户列表分页第二页"
python3 - "$BODY_FILE" <<'PY' || fail "分页第二页异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("users") or []) == 1, d
PY
http_call GET '/v1/users?status=unknown'
assert_status 400 "非法状态筛选"
assert_reason INVALID_USER_PARAMETER "非法状态筛选"
pass "用户列表筛选/关键词/分页正常"

# 7. 关联报名后 registration_count 统计
http_call POST /v1/events '{"event":{"season_id":"01920000-0000-7000-8000-00000000ee01","name":"2027 用户测试赛","level":"grade_a","venue":"测试馆","fee":98000}}'
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"
http_call POST /v1/players '{"player":{"name":"选手甲"},"id_card":"110101201501011234"}'
assert_status 200 "创建选手"
PLAYER_ID="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_ID}\",\"user_id\":\"${USER1}\",\"contact_phone\":\"13800138000\"}"
assert_status 200 "创建用户报名"
http_call GET '/v1/users?keyword=%E5%B0%8F%E9%9B%A8'
assert_status 200 "查询报名次数"
python3 - "$BODY_FILE" "$USER1" <<'PY' || fail "registration_count 统计异常"
import json, sys
users = json.load(open(sys.argv[1], encoding="utf-8")).get("users") or []
assert len(users) == 1 and users[0].get("id") == sys.argv[2], users
assert users[0].get("registrationCount") == 1, users[0]
PY
pass "用户报名次数统计正常"

# 8. 用户详情与微信子身份
http_call GET "/v1/users/${USER1}"
assert_status 200 "用户详情"
python3 - "$BODY_FILE" "$USER1" <<'PY' || fail "用户详情响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
user = d.get("user") or {}
identities = d.get("identities") or []
assert user.get("id") == sys.argv[2], user
assert user.get("nickname") == "小雨改", user
assert user.get("phoneMasked") == "138****8000", user
assert user.get("registrationCount") == 1, user
assert len(identities) == 1, identities
ident = identities[0]
assert ident.get("appType") == "miniapp", ident
assert ident.get("appId") == "wxmockapp", ident
assert ident.get("openid") == "openid-1", ident
assert ident.get("unionId") == "union-1", ident
assert ident.get("nickname") == "小雨改", ident
assert ident.get("avatarUrl") == "https://a/1.png", ident
PY
http_call GET /v1/users/not-a-uuid
assert_status 400 "非法用户 ID"
assert_reason INVALID_USER_ID "非法用户 ID"
http_call GET /v1/users/01920000-0000-7000-8000-000000000099
assert_status 404 "用户不存在"
assert_reason USER_NOT_FOUND "用户不存在"
pass "用户详情与微信子身份正常"

# 9. 封禁 / 解封：封禁后禁止登录
http_call POST "/v1/users/${USER2}/block" '{}'
assert_status 200 "封禁用户"
assert_field status blocked "封禁后状态"
http_call POST /v1/auth/wx-login '{"code":"mock:openid-2::2"}' 0
assert_status 403 "封禁用户登录"
assert_reason USER_BLOCKED "封禁用户登录"
http_call GET '/v1/users?status=blocked'
assert_status 200 "按封禁状态筛选"
python3 - "$BODY_FILE" "$USER2" <<'PY' || fail "封禁状态筛选异常"
import json, sys
users = json.load(open(sys.argv[1], encoding="utf-8")).get("users") or []
assert len(users) == 1 and users[0].get("id") == sys.argv[2], users
PY
http_call POST "/v1/users/${USER2}/unblock" '{}'
assert_status 200 "解封用户"
assert_field status active "解封后状态"
http_call POST /v1/auth/wx-login '{"code":"mock:openid-2::3"}' 0
assert_status 200 "解封后登录"
assert_field isNew false "解封后登录复用用户"
pass "封禁/解封与登录联动正常"

# 10. 后台更新/清空手机号
http_call PUT "/v1/users/${USER2}/phone" '{"phone":" 13900139000 "}'
assert_status 200 "后台更新手机号"
assert_field phoneMasked "139****9000" "更新后脱敏手机号"
http_call PUT "/v1/users/${USER2}/phone" '{"phone":"12345"}'
assert_status 400 "非法手机号"
assert_reason INVALID_USER_PARAMETER "非法手机号"
http_call PUT "/v1/users/${USER2}/phone" '{"phone":""}'
assert_status 200 "清空手机号"
python3 - "$BODY_FILE" <<'PY' || fail "清空手机号响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("phoneMasked") in (None, ""), d
PY
pass "后台手机号更新与清空正常"

# 11. 鉴权隔离：小程序的 Bearer token 不能访问后台接口
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X GET \
  -H 'Accept: application/protojson' -H "Authorization: Bearer ${TOKEN1}" \
  "${BASE}/v1/users")" || fail "请求失败"
[[ "$HTTP_STATUS" == "401" ]] || fail "用户 token 访问后台接口应返回 401，实际 ${HTTP_STATUS}"
pass "用户与后台鉴权隔离正常"

# 12. 数据库结构、索引与落库校验
python3 - "$DB_FILE" "$USER1" "$USER2" "$USER3" <<'PY' || fail "数据库结构与数据校验失败"
import sqlite3, sys
db, user1, user2, user3 = sys.argv[1:5]
con = sqlite3.connect(db)
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "users" in tables and "user_wechat_identities" in tables, tables

user_cols = [c[1] for c in con.execute('pragma table_info("users")')]
for c in ("id", "union_id", "nickname", "avatar_url", "phone", "status", "last_login_at", "created_at", "updated_at"):
    assert c in user_cols, user_cols
ident_cols = [c[1] for c in con.execute('pragma table_info("user_wechat_identities")')]
for c in ("id", "user_id", "app_type", "app_id", "openid", "union_id", "nickname", "avatar_url", "meta"):
    assert c in ident_cols, ident_cols

index_sql = {r[0]: (r[1] or "") for r in con.execute("select name, sql from sqlite_master where type='index'")}
assert "uq_users_union_id" in index_sql and "UNIQUE" in index_sql["uq_users_union_id"].upper(), index_sql.keys()
assert "idx_users_phone" in index_sql, index_sql.keys()
assert "uq_user_wechat_identities_app_openid" in index_sql, index_sql.keys()
assert "UNIQUE" in index_sql["uq_user_wechat_identities_app_openid"].upper()
assert "idx_user_wechat_identities_user" in index_sql, index_sql.keys()
assert "idx_user_wechat_identities_union_id" in index_sql, index_sql.keys()

users = {r[0]: r for r in con.execute("select id, union_id, nickname, avatar_url, phone, status, last_login_at, created_at from users")}
assert len(users) == 3, users
assert users[user1][1] == "union-1" and users[user1][2] == "小雨改", users[user1]
assert users[user1][3] == "https://a/1.png" and users[user1][4] == "13800138000", users[user1]
assert users[user1][5] == "active" and users[user1][6] is not None, users[user1]
assert users[user2][1] is None and users[user2][4] is None and users[user2][5] == "active", users[user2]
assert users[user3][1] is None and users[user3][5] == "active", users[user3]
assert all(u[7] is not None for u in users.values()), users

idents = con.execute("select user_id, app_type, app_id, openid, union_id, nickname, avatar_url from user_wechat_identities order by openid").fetchall()
assert len(idents) == 3, idents
by_openid = {r[3]: r for r in idents}
i1 = by_openid["openid-1"]
assert i1[0] == user1 and i1[1] == "miniapp" and i1[2] == "wxmockapp" and i1[4] == "union-1", i1
assert i1[5] == "小雨改" and i1[6] == "https://a/1.png", i1
assert by_openid["openid-2"][0] == user2 and by_openid["openid-2"][4] is None, by_openid["openid-2"]
assert by_openid["openid-3"][0] == user3 and by_openid["openid-3"][4] is None, by_openid["openid-3"]

# 报名单已关联用户
assert con.execute("select count(*) from registrations where user_id = ?", (user1,)).fetchone()[0] == 1
PY
pass "数据库表结构、索引与落库数据校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
