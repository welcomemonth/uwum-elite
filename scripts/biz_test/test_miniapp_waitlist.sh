#!/usr/bin/env bash
# 小程序候补与我的报名/订单（T29）流程测试脚本
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18129}"
GRPC_PORT="${GRPC_PORT:-19129}"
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
cat > "$CONF_DIR/config.yaml" <<YAML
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
YAML

JAR="$TMP_DIR/cookies.txt"
touch "$JAR"
BODY_FILE="$TMP_DIR/body.json"

pass_count=0
fail() {
  echo "FAIL: $*" >&2
  [[ -f "$BODY_FILE" ]] && echo "响应体: $(cat "$BODY_FILE")" >&2
  [[ -f "$TMP_DIR/server.log" ]] && { echo "--- server.log 末尾 ---" >&2; tail -40 "$TMP_DIR/server.log" >&2; }
  exit 1
}
pass() { pass_count=$((pass_count + 1)); echo "PASS: $*"; }

HTTP_STATUS=""
http_call() {
  local method="$1" path="$2" data="${3:-}" use_cookie="${4:-1}"
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson')
  [[ "$use_cookie" == "1" ]] && args+=(-b "$JAR" -c "$JAR")
  [[ -n "$data" ]] && args+=(--data "$data")
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "请求失败 ${method} ${path}"
}
bearer_call() {
  local method="$1" path="$2" token="$3" data="${4:-}"
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    -H "Authorization: Bearer ${token}")
  [[ -n "$data" ]] && args+=(--data "$data")
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "请求失败 ${method} ${path}"
}
json_path() {
  python3 - "$BODY_FILE" "$1" <<'PY'
import json, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))
value = data
for key in sys.argv[2].split("."):
    if isinstance(value, list) and key.isdigit():
        idx = int(key)
        if idx >= len(value):
            sys.exit(1)
        value = value[idx]
    elif isinstance(value, dict) and key in value:
        value = value[key]
    else:
        sys.exit(1)
if value is None:
    sys.exit(1)
if isinstance(value, bool):
    print("true" if value else "false")
elif isinstance(value, (dict, list)):
    print(json.dumps(value, ensure_ascii=False))
else:
    print(value)
PY
}
assert_status() { [[ "$HTTP_STATUS" == "$1" ]] || fail "$2: 期望 HTTP $1，实际 $HTTP_STATUS"; }
assert_reason() { local got; got="$(json_path reason || true)"; [[ "$got" == "$1" ]] || fail "$2: 期望 reason=$1，实际=$got"; }
assert_field() { local got; got="$(json_path "$1" || true)"; [[ "$got" == "$2" ]] || fail "$3: 字段 $1 期望 $2，实际 $got"; }

echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_AUTH_MOCK=1 WECHAT_MP_APPID=wxmockapp WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do curl -s -o /dev/null "${BASE}/v1/config" && break; kill -0 "$SERVER_PID" 2>/dev/null || fail "服务启动失败"; sleep 0.2; done
curl -s -o /dev/null "${BASE}/v1/config" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
ADMIN_TOKEN="$(python3 - "$JAR" <<'PY'
import sys
for raw in open(sys.argv[1], encoding="utf-8"):
    line = raw.strip()
    if line.startswith("#HttpOnly_"): line = line[len("#HttpOnly_"):]
    elif line.startswith("#") or not line: continue
    p = line.split()
    if len(p) >= 7 and p[5] == "access_token":
        print(p[6]); break
PY
)"
[[ -n "$ADMIN_TOKEN" ]] || fail "缺少管理员 token"

# 用户准备
http_call POST /v1/auth/wx-login '{"code":"mock:openid-wl-1:union-wl-1","nickname":"报名用户"}' 0
assert_status 200 "用户1登录"
TOKEN1="$(json_path token)"
bearer_call PUT /v1/auth/phone "$TOKEN1" '{"phone_code":"mock:13800001111"}'
assert_status 200 "用户1绑定手机"
http_call POST /v1/auth/wx-login '{"code":"mock:openid-wl-2:union-wl-2","nickname":"候补用户"}' 0
assert_status 200 "用户2登录"
TOKEN2="$(json_path token)"
bearer_call PUT /v1/auth/phone "$TOKEN2" '{"phone_code":"mock:13900002222"}'
assert_status 200 "用户2绑定手机"
pass "小程序用户准备完成"

# 赛事/组别：quota=1 满员组 + 未满组
http_call POST /v1/seasons '{"season":{"name":"2027 候补测试赛季"}}'
assert_status 200 "创建赛季"
SEASON_ID="$(json_path id)"
http_call POST "/v1/seasons/${SEASON_ID}/activate" '{}'
assert_status 200 "激活赛季"
NOW_START="$(python3 -c 'import datetime as d; print((d.datetime.now(d.timezone.utc)-d.timedelta(hours=1)).isoformat().replace("+00:00","Z"))')"
NOW_END="$(python3 -c 'import datetime as d; print((d.datetime.now(d.timezone.utc)+d.timedelta(hours=240)).isoformat().replace("+00:00","Z"))')"
MATERIAL_AT="$(python3 -c 'import datetime as d; print((d.datetime.now(d.timezone.utc)+d.timedelta(hours=360)).isoformat().replace("+00:00","Z"))')"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 候补测试赛\",\"level\":\"grade_a\",\"fee\":98000,\"reg_start_at\":\"${NOW_START}\",\"reg_end_at\":\"${NOW_END}\",\"material_check_at\":\"${MATERIAL_AT}\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_path id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":1}'
assert_status 200 "创建满员组"
GROUP_FULL="$(json_path id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"folk","quota":5}'
assert_status 200 "创建未满组"
GROUP_OPEN="$(json_path id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"
pass "赛事与组别准备完成"

# 用户1报名占满名额并支付成功
REG_BODY="{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FULL}\",\"dance_type\":\"classical\",\"player_name\":\"报名选手\",\"id_type\":\"id_card\",\"id_card_no\":\"110101201601011234\",\"request_id\":\"req-mini-1\"}"
bearer_call POST /v1/miniapp/registrations "$TOKEN1" "$REG_BODY"
assert_status 200 "用户1提交报名"
REG_ID="$(json_path registration.registrationId)"
ORDER_ID="$(json_path order.orderId)"
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER_ID}\",\"transaction_id\":\"tx-wl-1\",\"amount\":98000,\"status\":\"success\"}"
assert_status 200 "支付成功回调"
pass "报名占满名额并支付成功"

# 鉴权边界
bearer_call POST /v1/miniapp/waitlists "" '{}'
assert_status 401 "无 token 提交候补"
bearer_call POST /v1/miniapp/waitlists "$ADMIN_TOKEN" '{}'
assert_status 403 "管理员 token 访问候补接口"
pass "小程序用户接口鉴权边界正常"

# 候补：名额未满拒绝
bearer_call POST /v1/miniapp/waitlists "$TOKEN2" "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_OPEN}\",\"name\":\"候补用户\",\"id_card_no\":\"11010120170101123X\",\"request_id\":\"req-open\"}"
assert_status 400 "名额未满提交候补"
assert_reason WAITLIST_GROUP_NOT_FULL "名额未满"
# 满员组提交候补（手机号回退用户绑定）
bearer_call POST /v1/miniapp/waitlists "$TOKEN2" "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FULL}\",\"name\":\"候补用户\",\"id_card_no\":\"11010120170101123x\",\"request_id\":\"req-wl-1\"}"
assert_status 200 "提交候补"
assert_field waitlist.status waiting "候补初始状态"
assert_field waitlist.positionNo 1 "候补队列序号"
assert_field waitlist.eventName "2027 候补测试赛" "候补赛事名"
assert_field reused false "首次提交 reused=false"
WL_ID="$(json_path waitlist.id)"
# 同 request_id 幂等
bearer_call POST /v1/miniapp/waitlists "$TOKEN2" "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FULL}\",\"name\":\"候补用户\",\"id_card_no\":\"11010120170101123X\",\"request_id\":\"req-wl-1\"}"
assert_status 200 "同 request_id 重复候补"
assert_field reused true "幂等 reused=true"
assert_field waitlist.id "$WL_ID" "幂等返回同一候补"
# 同单元同证件号防重
bearer_call POST /v1/miniapp/waitlists "$TOKEN2" "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FULL}\",\"name\":\"候补用户\",\"id_card_no\":\"11010120170101123X\",\"request_id\":\"req-wl-dup\"}"
assert_status 409 "重复候补被拒"
assert_reason WAITLIST_ALREADY_EXISTS "重复候补"
# 列表仅本人
bearer_call GET /v1/miniapp/waitlists/mine "$TOKEN2"
assert_status 200 "我的候补列表"
assert_field total 1 "我的候补总数"
bearer_call GET /v1/miniapp/waitlists/mine "$TOKEN1"
assert_status 200 "另一用户候补列表"
assert_field total 0 "他人候补不可见"
# 非本人不可取消
bearer_call POST "/v1/miniapp/waitlists/${WL_ID}/cancel" "$TOKEN1" '{}'
assert_status 404 "非本人取消候补"
assert_reason WAITLIST_NOT_FOUND "非本人取消失败"
# 本人取消与状态限制
bearer_call POST "/v1/miniapp/waitlists/${WL_ID}/cancel" "$TOKEN2" '{}'
assert_status 200 "本人取消候补"
assert_field status given_up "取消后状态"
bearer_call POST "/v1/miniapp/waitlists/${WL_ID}/cancel" "$TOKEN2" '{}'
assert_status 400 "重复取消候补"
assert_reason INVALID_WAITLIST_STATUS "重复取消"
pass "候补提交/幂等/防重/列表/取消正常"

# 我的报名与详情
bearer_call GET /v1/miniapp/registrations/mine "$TOKEN1"
assert_status 200 "我的报名列表"
assert_field total 1 "我的报名总数"
assert_field list.0.publicStatus paid "报名展示状态"
assert_field list.0.orderStatus paid "订单状态"
assert_field list.0.materialCompleted 1 "资料完成度（手机号）"
bearer_call GET "/v1/miniapp/registrations/${REG_ID}" "$TOKEN1"
assert_status 200 "我的报名详情"
assert_field registration.id "$REG_ID" "详情报名单 ID"
assert_field materialReadonly false "未过截止时间可编辑"
bearer_call GET "/v1/miniapp/registrations/${REG_ID}" "$TOKEN2"
assert_status 404 "他人报名详情不可见"
assert_reason REGISTRATION_NOT_FOUND "他人报名详情"
bearer_call GET /v1/miniapp/registrations/mine "$TOKEN2"
assert_status 200 "另一用户我的报名"
assert_field total 0 "他人报名列表不可见"
pass "我的报名列表/详情/越权隔离正常"

# 我的订单查询
bearer_call GET "/v1/miniapp/orders/${ORDER_ID}" "$TOKEN1"
assert_status 200 "本人订单查询"
assert_field status paid "订单已支付"
assert_field registrationId "$REG_ID" "订单关联报名单"
bearer_call GET "/v1/miniapp/orders/${ORDER_ID}" "$TOKEN2"
assert_status 404 "他人订单不可见"
assert_reason ORDER_NOT_FOUND "他人订单查询"
pass "我的订单查询与越权隔离正常"

# 数据库落库校验
python3 - "$DB_FILE" "$WL_ID" "$REG_ID" <<'PY' || fail "数据库落库校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
cols = [c[1] for c in con.execute('pragma table_info("waitlists")')]
assert "request_id" in cols, cols
row = con.execute("select status, request_id, phone, position_no, player_id from waitlists where id=?", (sys.argv[2],)).fetchone()
assert row[0] == "given_up" and row[1] == "req-wl-1" and row[2] == "13900002222" and row[3] == 1 and row[4], row
idx = {r[0] for r in con.execute("select name from sqlite_master where type='index' and tbl_name='waitlists'")}
assert "uq_waitlists_user_request" in idx, idx
reg = con.execute("select status from registrations where id=?", (sys.argv[3],)).fetchone()
assert reg[0] == "active", reg
assert con.execute("select count(*) from waitlists").fetchone()[0] == 1
assert con.execute("select count(*) from admin_logs where action like '%waitlist%'").fetchone()[0] == 0
PY
pass "数据库表结构/索引与落库数据校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
