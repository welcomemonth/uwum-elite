#!/usr/bin/env bash
# 小程序报名下单事务（T26）流程测试脚本
#
# 覆盖：用户 Bearer 鉴权边界（/v1/miniapp 命名空间）-> 证件号匹配已有选手/新建建档 ->
#       组别归属/舞种/级别年龄/启用状态/赛事报名期校验 -> 增值服务服务端计价快照 ->
#       同一事务创建 registration(pending_payment)+orders+order_items ->
#       request_id 幂等与订单结束后冲突 -> 重复报名/名额已满与并发占名额 ->
#       候补转报名回填 converted_registration_id -> registration.created 结构化日志与脱敏 ->
#       数据库落库/唯一索引/名额/订单金额断言。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18126}"
GRPC_PORT="${GRPC_PORT:-19126}"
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
# http_call <method> <path> [data] [use_cookie]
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

# bearer_call <method> <path> <token> [data]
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

json_path() {
  python3 - "$BODY_FILE" "$1" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    data = json.load(f)
value = data
for key in sys.argv[2].split("."):
    if not isinstance(value, dict) or key not in value:
        sys.exit(1)
    value = value[key]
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

assert_status() {
  local expected="$1" desc="$2"
  if [[ "$HTTP_STATUS" != "$expected" ]]; then
    fail "${desc}: 期望 HTTP ${expected}，实际 ${HTTP_STATUS}"
  fi
}

assert_reason() {
  local expected="$1" desc="$2"
  local got
  got="$(json_path reason || true)"
  if [[ "$got" != "$expected" ]]; then
    fail "${desc}: 期望 reason=${expected}，实际=${got}"
  fi
}

assert_field() {
  local path="$1" expected="$2" desc="$3"
  local got
  got="$(json_path "$path" || true)"
  if [[ "$got" != "$expected" ]]; then
    fail "${desc}: 字段 ${path} 期望 ${expected}，实际 ${got}"
  fi
}

# 1. 构建并启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_AUTH_MOCK=1 WECHAT_MP_APPID=wxmockapp WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do
  if curl -s -o /dev/null "${BASE}/v1/config"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/config" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 管理员登录 + 小程序用户登录/绑定手机号
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
ADMIN_TOKEN="$(python3 - "$JAR" <<'PY'
import sys
token = ""
for raw in open(sys.argv[1], encoding="utf-8"):
    line = raw.strip()
    if line.startswith("#HttpOnly_"):
        line = line[len("#HttpOnly_"):]
    elif line.startswith("#") or not line:
        continue
    parts = line.split()
    if len(parts) >= 7 and parts[5] == "access_token":
        token = parts[6]
        break
print(token)
PY
)"
[[ -n "$ADMIN_TOKEN" ]] || fail "未能提取管理员 token"

http_call POST /v1/auth/wx-login '{"code":"mock:openid-reg-1:union-reg-1","nickname":"报名用户"}' 0
assert_status 200 "用户1登录"
USER_TOKEN="$(json_path token)"
USER_ID="$(json_path user.id)"
[[ -n "$USER_TOKEN" && -n "$USER_ID" ]] || fail "用户1登录响应缺少 token/id"
bearer_call PUT /v1/auth/phone "$USER_TOKEN" '{"phone_code":"mock:13900001111"}'
assert_status 200 "用户1绑定手机号"
assert_field phoneMasked "139****1111" "手机号脱敏返回"

http_call POST /v1/auth/wx-login '{"code":"mock:openid-reg-2:union-reg-2","nickname":"未绑定手机用户"}' 0
assert_status 200 "用户2登录"
USER2_TOKEN="$(json_path token)"
pass "管理员与小程序用户准备完成"

# 3. 准备赛季/赛事/组别/增值服务/选手/候补
http_call POST /v1/seasons '{"season":{"name":"2027 赛季"}}'
assert_status 200 "创建赛季"
SEASON_ID="$(json_path id)"
http_call POST "/v1/seasons/${SEASON_ID}/activate" '{}'
assert_status 200 "激活赛季"

event_body() {
  # $1=name $2=level $3=city $4=venue $5=fee $6=reg_start_offset_hours $7=reg_end_offset_hours
  python3 - "$SEASON_ID" "$1" "$2" "$3" "$4" "$5" "$6" "$7" <<'PY'
import datetime, json, sys
season_id, name, level, city, venue, fee, reg_start_off, reg_end_off = sys.argv[1:9]
now = datetime.datetime.now(datetime.timezone.utc)
fmt = lambda d: d.isoformat().replace("+00:00", "Z")
reg_start = now + datetime.timedelta(hours=int(reg_start_off))
reg_end = now + datetime.timedelta(hours=int(reg_end_off))
lottery = reg_end + datetime.timedelta(hours=24)
material = reg_end + datetime.timedelta(hours=240)
start = reg_end + datetime.timedelta(hours=360)
print(json.dumps({"event": {
    "season_id": season_id,
    "name": name,
    "level": level,
    "city": city,
    "venue": venue,
    "event_date": fmt(start + datetime.timedelta(hours=12)),
    "fee": int(fee),
    "reg_start_at": fmt(reg_start),
    "reg_end_at": fmt(reg_end),
    "lottery_at": fmt(lottery),
    "material_check_at": fmt(material),
    "start_at": fmt(start),
}}, ensure_ascii=False))
PY
}

# 报名中主赛事：U11 classical quota=2 / U11 folk / U13 folk quota=1 / 关闭组别
http_call POST /v1/events "$(event_body "2027 上海甲级赛" grade_a 上海 上海国际舞蹈中心 98000 -1 240)"
assert_status 200 "创建主赛事"
EVENT_ID="$(json_path id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":2}'
assert_status 200 "创建组别 U11 classical"
GROUP_CLS="$(json_path id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"folk","quota":5}'
assert_status 200 "创建组别 U11 folk"
GROUP_FOLK="$(json_path id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U13","dance_type":"folk","quota":1}'
assert_status 200 "创建组别 U13 folk"
GROUP_U13="$(json_path id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U13","dance_type":"classical","quota":5}'
assert_status 200 "创建组别 U13 classical"
GROUP_DISABLED="$(json_path id)"
http_call POST "/v1/events/${EVENT_ID}/groups/${GROUP_DISABLED}/close" '{}'
assert_status 200 "关闭组别 U13 classical"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布主赛事"
http_call GET "/v1/events/${EVENT_ID}" ""
assert_status 200 "读取主赛事详情"
MATERIAL_DEADLINE="$(json_path materialCheckAt)"
[[ -n "$MATERIAL_DEADLINE" ]] || fail "主赛事缺少 material_check_at"

# 报名期未开始的赛事（registering 但 reg_start 在未来）
http_call POST /v1/events "$(event_body "2027 北京未来赛事" super 北京 国家大剧院 0 48 120)"
assert_status 200 "创建未来报名赛事"
EVENT_FUTURE="$(json_path id)"
http_call POST "/v1/events/${EVENT_FUTURE}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建未来赛事组别"
GROUP_FUTURE="$(json_path id)"
http_call POST "/v1/events/${EVENT_FUTURE}/publish" '{}'
assert_status 200 "发布未来报名赛事"

# 草稿赛事（组别可建但不可报名）
http_call POST /v1/events "$(event_body "2027 草稿赛事" grade_a 深圳 待定 100 -1 240)"
assert_status 200 "创建草稿赛事"
EVENT_DRAFT="$(json_path id)"
http_call POST "/v1/events/${EVENT_DRAFT}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建草稿赛事组别"
GROUP_DRAFT="$(json_path id)"

# 并发抢名额赛事：U11 classical quota=1
http_call POST /v1/events "$(event_body "2027 并发赛事" grade_a 杭州 杭州大剧院 5000 -1 240)"
assert_status 200 "创建并发赛事"
EVENT_CONC="$(json_path id)"
http_call POST "/v1/events/${EVENT_CONC}/groups" '{"level":"U11","dance_type":"classical","quota":1}'
assert_status 200 "创建并发赛事组别"
GROUP_CONC="$(json_path id)"
http_call POST "/v1/events/${EVENT_CONC}/publish" '{}'
assert_status 200 "发布并发赛事"

# 增值服务
http_call POST /v1/add-ons '{"name":"赛事摄影","price":29900,"summary":"跟拍"}'
assert_status 200 "创建增值服务摄影"
ADDON_PHOTO="$(json_path id)"
http_call POST /v1/add-ons '{"name":"舞台化妆","price":1000,"summary":"化妆"}'
assert_status 200 "创建增值服务化妆"
ADDON_MAKEUP="$(json_path id)"
http_call POST /v1/add-ons '{"name":"停用服务","price":500,"enabled":false}'
assert_status 200 "创建停用增值服务"
ADDON_DISABLED="$(json_path id)"

# 已有选手（用于证件号匹配）+ 候补记录
http_call POST /v1/players '{"player":{"name":"候补选手"},"id_card":"110101201601011234"}'
assert_status 200 "创建已有选手"
PLAYER_EXIST="$(json_path id)"
http_call POST /v1/waitlists "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_CLS}\",\"user_id\":\"${USER_ID}\",\"player_id\":\"${PLAYER_EXIST}\",\"name\":\"候补选手\",\"phone\":\"13900001111\"}"
assert_status 200 "登记候补"
WAITLIST_ID="$(json_path id)"
pass "赛事/组别/增值服务/已有选手/候补准备完成"

# 4. 鉴权边界
bearer_call POST /v1/miniapp/registrations "" ''
assert_status 401 "无 token 访问提交报名"
http_call POST /v1/miniapp/registrations '{}' 1
assert_status 401 "管理员 cookie 访问小程序接口应 401"
bearer_call POST /v1/miniapp/registrations "$ADMIN_TOKEN" '{}'
assert_status 403 "管理员 token 访问小程序接口应 403"
pass "小程序用户接口鉴权边界正常"

# 5. 成功报名：匹配已有选手 + 用户手机号回退 + 增值服务去重计价 + 候补转报名
REG_BODY="{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_CLS}\",\"dance_type\":\"classical\",\"player_name\":\"候补选手\",\"id_type\":\"id_card\",\"id_card_no\":\"110101201601011234\",\"add_on_ids\":[\"${ADDON_PHOTO}\",\"${ADDON_MAKEUP}\",\"${ADDON_PHOTO}\"],\"request_id\":\"req-existing-1\"}"
bearer_call POST /v1/miniapp/registrations "$USER_TOKEN" "$REG_BODY"
assert_status 200 "已有选手提交报名"
assert_field registration.status pending_payment "报名单初始状态"
assert_field registration.level U11 "报名单组别快照"
assert_field registration.danceType classical "报名单舞种快照"
assert_field order.status pending_payment "订单初始状态"
assert_field status pending_payment "响应顶层状态"
assert_field reused false "首次提交 reused=false"
assert_field order.amount 128900 "订单金额=报名费+增值服务"
assert_field registration.playerId "$PLAYER_EXIST" "匹配已有选手"
REG_ID="$(json_path registration.registrationId)"
ORDER_ID="$(json_path order.orderId)"
ORDER_NO="$(json_path order.orderNo)"
[[ -n "$REG_ID" && -n "$ORDER_ID" ]] || fail "响应缺少 registrationId/orderId"
python3 - "$ORDER_NO" "$BODY_FILE" "$MATERIAL_DEADLINE" "$ADDON_PHOTO" "$ADDON_MAKEUP" <<'PY' || fail "报名下单响应字段异常"
import datetime, json, re, sys
order_no, body_file, material_deadline, photo, makeup = sys.argv[1:6]
d = json.load(open(body_file, encoding="utf-8"))
assert re.fullmatch(r"\d{22}", order_no), order_no
assert int(d["order"]["amount"]) == 128900, d["order"]
now = datetime.datetime.now(datetime.timezone.utc)
def parse(ts):
    return datetime.datetime.fromisoformat(ts.replace("Z", "+00:00"))
exp = parse(d["order"]["expireAt"])
delta = (exp - now).total_seconds()
assert 13 * 60 <= delta <= 16 * 60, delta
assert parse(d["materialDeadline"]) == parse(material_deadline), (d["materialDeadline"], material_deadline)
items = d["order"]["items"]
assert len(items) == 3, items
fee = items[0]
assert fee["itemType"] == "registration_fee" and fee["nameSnapshot"] == "报名费", fee
assert int(fee["unitPrice"]) == 98000 and int(fee["quantity"]) == 1 and int(fee["amount"]) == 98000, fee
assert fee["refId"] == d["registration"]["registrationId"], fee
addons = {it["refId"]: it for it in items[1:]}
assert set(addons) == {photo, makeup}, addons
assert addons[photo]["nameSnapshot"] == "赛事摄影" and int(addons[photo]["unitPrice"]) == 29900, addons[photo]
assert addons[makeup]["nameSnapshot"] == "舞台化妆" and int(addons[makeup]["unitPrice"]) == 1000, addons[makeup]
PY
pass "已有选手报名成功（占名额/金额快照/候补关联）"

# 候补已转换
http_call GET "/v1/waitlists/${WAITLIST_ID}" ""
assert_status 200 "读取候补"
assert_field status converted "候补转为 converted"
assert_field convertedRegistrationId "$REG_ID" "候补回填报名单 ID"
[[ "$(json_path handledAt)" != "" ]] || fail "候补缺少 handled_at"

# 6. request_id 幂等：重复提交返回已有报名/订单，不重复占名额
bearer_call POST /v1/miniapp/registrations "$USER_TOKEN" "$REG_BODY"
assert_status 200 "同 request_id 重复提交"
assert_field reused true "幂等重复 reused=true"
assert_field registration.registrationId "$REG_ID" "幂等返回原报名单"
assert_field order.orderId "$ORDER_ID" "幂等返回原订单"
assert_field order.orderNo "$ORDER_NO" "幂等返回原订单号"
pass "request_id 幂等返回已有报名/订单"

# 7. 占满剩余名额（新证件号建档），随后取消其订单验证同键冲突；名额仍被报名单占用
ID_NEW2="110101201701011235"
REG_BODY2="{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_CLS}\",\"dance_type\":\"classical\",\"player_name\":\"新档选手\",\"id_type\":\"id_card\",\"id_card_no\":\"${ID_NEW2}\",\"contact_phone\":\"13900002222\",\"request_id\":\"req-conflict-1\"}"
bearer_call POST /v1/miniapp/registrations "$USER_TOKEN" "$REG_BODY2"
assert_status 200 "新证件号建档报名"
assert_field reused false "新报名 reused=false"
REG_ID2="$(json_path registration.registrationId)"
ORDER_ID2="$(json_path order.orderId)"
assert_field order.amount 98000 "无增值服务订单金额=报名费"
http_call POST "/v1/orders/${ORDER_ID2}/cancel" '{"cancel_reason":"user_cancel"}' 1
assert_status 200 "管理员取消订单"
assert_field status canceled "订单已取消"
bearer_call POST /v1/miniapp/registrations "$USER_TOKEN" "$REG_BODY2"
assert_status 409 "订单已结束后同 request_id 再提交"
assert_reason REGISTRATION_REQUEST_CONFLICT "订单已结束后同 request_id 冲突"
pass "新建档下单与订单结束后幂等键冲突正常"

# 8. 重复报名校验与名额已满（回滚不创建选手/订单）
DUP_BODY="{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_CLS}\",\"dance_type\":\"classical\",\"player_name\":\"候补选手\",\"id_type\":\"id_card\",\"id_card_no\":\"110101201601011234\",\"contact_phone\":\"13900001111\",\"request_id\":\"req-dup-group\"}"
bearer_call POST /v1/miniapp/registrations "$USER_TOKEN" "$DUP_BODY"
assert_status 409 "同报名单元重复"
assert_reason REGISTRATION_GROUP_CONFLICT "同报名单元重复"

FOLK_BODY="{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FOLK}\",\"dance_type\":\"folk\",\"player_name\":\"候补选手\",\"id_type\":\"id_card\",\"id_card_no\":\"110101201601011234\",\"contact_phone\":\"13900001111\",\"request_id\":\"req-dup-level\"}"
bearer_call POST /v1/miniapp/registrations "$USER_TOKEN" "$FOLK_BODY"
assert_status 409 "同赛事同选手同级别不同舞种重复"
assert_reason REGISTRATION_LEVEL_CONFLICT "同级别重复"

ID_FULL="110101201801011239"
FULL_BODY="{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_CLS}\",\"dance_type\":\"classical\",\"player_name\":\"满员选手\",\"id_type\":\"id_card\",\"id_card_no\":\"${ID_FULL}\",\"contact_phone\":\"13900003333\",\"request_id\":\"req-full-1\"}"
bearer_call POST /v1/miniapp/registrations "$USER_TOKEN" "$FULL_BODY"
assert_status 409 "组别名额已满"
assert_reason EVENT_GROUP_FULL "组别名额已满"
pass "重复报名与名额已满校验正常"

# 9. 参数/组别/赛事/增值服务/手机号校验
bad_reason() {
  local desc="$1" expected_status="$2" expected_reason="$3" body="$4"
  bearer_call POST /v1/miniapp/registrations "$USER_TOKEN" "$body"
  assert_status "$expected_status" "$desc"
  assert_reason "$expected_reason" "$desc"
}
base_id="110101201701019999"
bad_reason "姓名为空" 400 INVALID_MINAPP_REGISTRATION_PARAMETER "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FOLK}\",\"dance_type\":\"folk\",\"player_name\":\"\",\"id_card_no\":\"${base_id}\",\"contact_phone\":\"13900001111\",\"request_id\":\"v1\"}"
bad_reason "证件号非法" 400 INVALID_MINAPP_REGISTRATION_PARAMETER "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FOLK}\",\"dance_type\":\"folk\",\"player_name\":\"测试\",\"id_card_no\":\"12345\",\"contact_phone\":\"13900001111\",\"request_id\":\"v2\"}"
bad_reason "出生年份与组别不符" 400 GROUP_LEVEL_MISMATCH "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FOLK}\",\"dance_type\":\"folk\",\"player_name\":\"测试\",\"id_card_no\":\"110101201501019999\",\"contact_phone\":\"13900001111\",\"request_id\":\"v3\"}"
bad_reason "舞种与组别不匹配" 400 INVALID_MINAPP_REGISTRATION_PARAMETER "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FOLK}\",\"dance_type\":\"classical\",\"player_name\":\"测试\",\"id_card_no\":\"${base_id}\",\"contact_phone\":\"13900001111\",\"request_id\":\"v4\"}"
bad_reason "缺少 request_id" 400 INVALID_MINAPP_REGISTRATION_PARAMETER "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FOLK}\",\"dance_type\":\"folk\",\"player_name\":\"测试\",\"id_card_no\":\"${base_id}\",\"contact_phone\":\"13900001111\"}"
bad_reason "组别已关闭" 400 EVENT_GROUP_DISABLED "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_DISABLED}\",\"dance_type\":\"classical\",\"player_name\":\"测试\",\"id_card_no\":\"110101201401019999\",\"contact_phone\":\"13900001111\",\"request_id\":\"v5\"}"
bad_reason "草稿赛事不可报名" 400 INVALID_EVENT_STATUS "{\"event_id\":\"${EVENT_DRAFT}\",\"group_id\":\"${GROUP_DRAFT}\",\"dance_type\":\"classical\",\"player_name\":\"测试\",\"id_card_no\":\"${base_id}\",\"contact_phone\":\"13900001111\",\"request_id\":\"v6\"}"
bad_reason "报名期未开始" 400 INVALID_EVENT_STATUS "{\"event_id\":\"${EVENT_FUTURE}\",\"group_id\":\"${GROUP_FUTURE}\",\"dance_type\":\"classical\",\"player_name\":\"测试\",\"id_card_no\":\"${base_id}\",\"contact_phone\":\"13900001111\",\"request_id\":\"v7\"}"
bad_reason "增值服务不存在" 400 INVALID_MINAPP_REGISTRATION_PARAMETER "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FOLK}\",\"dance_type\":\"folk\",\"player_name\":\"测试\",\"id_card_no\":\"${base_id}\",\"contact_phone\":\"13900001111\",\"add_on_ids\":[\"01920000-0000-7000-8000-000000000099\"],\"request_id\":\"v8\"}"
bad_reason "增值服务已停用" 400 INVALID_MINAPP_REGISTRATION_PARAMETER "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FOLK}\",\"dance_type\":\"folk\",\"player_name\":\"测试\",\"id_card_no\":\"${base_id}\",\"contact_phone\":\"13900001111\",\"add_on_ids\":[\"${ADDON_DISABLED}\"],\"request_id\":\"v9\"}"
# 用户2未绑定手机号且未显式传联系电话
bearer_call POST /v1/miniapp/registrations "$USER2_TOKEN" "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_FOLK}\",\"dance_type\":\"folk\",\"player_name\":\"缺手机\",\"id_card_no\":\"${base_id}\",\"request_id\":\"v10\"}"
assert_status 400 "缺手机号"
assert_reason INVALID_MINAPP_REGISTRATION_PARAMETER "缺手机号"
pass "参数/组别/赛事/增值服务/手机号校验正常"

# 10. 并发抢最后一个名额：quota=1，3 个并发请求仅 1 个成功，其余 EVENT_GROUP_FULL
CONC_DIR="$TMP_DIR/conc"
mkdir -p "$CONC_DIR"
CONC_PIDS=()
for i in 1 2 3; do
  y=$((2015 + i))
  idcard="110101${y}0101999${i}"
  body="{\"event_id\":\"${EVENT_CONC}\",\"group_id\":\"${GROUP_CONC}\",\"dance_type\":\"classical\",\"player_name\":\"并发选手${i}\",\"id_card_no\":\"${idcard}\",\"contact_phone\":\"1390000444${i}\",\"request_id\":\"req-conc-${i}\"}"
  (
    curl -sS -o "${CONC_DIR}/body-${i}.json" -w '%{http_code}' -X POST \
      -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
      -H "Authorization: Bearer ${USER_TOKEN}" \
      --data "$body" "${BASE}/v1/miniapp/registrations" > "${CONC_DIR}/status-${i}"
  ) &
  CONC_PIDS+=("$!")
done
wait "${CONC_PIDS[@]}"
python3 - "$CONC_DIR" <<'PY' || fail "并发抢名额结果异常"
import json, pathlib, sys
d = pathlib.Path(sys.argv[1])
ok, full, statuses = 0, 0, []
for i in (1, 2, 3):
    status = (d / f"status-{i}").read_text().strip()
    body = json.loads((d / f"body-{i}.json").read_text(encoding="utf-8"))
    statuses.append((status, body.get("reason")))
    if status == "200":
        ok += 1
    elif status == "409" and body.get("reason") == "EVENT_GROUP_FULL":
        full += 1
assert ok == 1 and full == 2, statuses
PY
pass "并发抢名额仅 1 人成功，防止超卖"

# 11. 业务事件日志与脱敏
python3 - "$TMP_DIR/server.log" "$EVENT_ID" "$REG_ID" "$ORDER_NO" "$USER_ID" <<'PY' || fail "registration.created 日志校验失败"
import pathlib, sys
log = pathlib.Path(sys.argv[1]).read_text(encoding="utf-8", errors="replace")
event_id, reg_id, order_no, user_id = sys.argv[2:6]
lines = [l for l in log.splitlines() if "event=registration.created" in l]
assert len(lines) >= 1, log[-2000:]
line = lines[0]
for want in [f"event_id={event_id}", f"registration_id={reg_id}", f"order_no={order_no}",
             "dance_type=classical", f"user_id={user_id}"]:
    assert want in line, (want, line)
for forbidden in ["110101201601011234", "110101201701011235", "110101201801011239",
                  "13900001111", "13900002222", "13900003333"]:
    assert forbidden not in log, forbidden
PY
pass "registration.created 业务日志与脱敏正常"

# 12. 数据库落库/唯一索引/金额/名额断言
python3 - "$DB_FILE" "$REG_ID" "$ORDER_ID" "$ORDER_NO" "$EVENT_ID" "$GROUP_CLS" "$GROUP_FOLK" "$GROUP_CONC" "$USER_ID" "$PLAYER_EXIST" "$WAITLIST_ID" "$ADDON_PHOTO" "$ADDON_MAKEUP" <<'PY' || fail "数据库落库校验失败"
import sqlite3, sys
(db, reg_id, order_id, order_no, event_id, group_cls, group_folk, group_conc,
 user_id, player_exist, waitlist_id, addon_photo, addon_makeup) = sys.argv[1:14]
con = sqlite3.connect(db)

# 关键唯一索引/部分唯一索引存在
names = {r[0] for r in con.execute("select name from sqlite_master where type='index'")}
for idx in ("uq_orders_request", "uq_registrations_group_in_flight",
            "uq_registrations_level_in_flight", "uq_order_items_ref"):
    assert idx in names, (idx, sorted(names))

# 字段无明文证件号（选手表只存 HMAC 哈希）
for (hash_val,) in con.execute("select id_card_hash from players"):
    assert hash_val and len(hash_val) == 64 and "110101" not in hash_val, hash_val

# 报名单
row = con.execute("select event_id, group_id, player_id, user_id, level, dance_type, contact_phone, status, source from registrations where id=?", (reg_id,)).fetchone()
assert row is not None, "registration 未落库"
assert row[0] == event_id and row[1] == group_cls and row[2] == player_exist and row[3] == user_id, row
assert row[4] == "U11" and row[5] == "classical" and row[6] == "13900001111", row
assert row[7] == "pending_payment" and row[8] == "miniapp", row

# 订单
row = con.execute("select order_no, user_id, source, status, amount, request_id, expire_at from orders where id=?", (order_id,)).fetchone()
assert row is not None, "order 未落库"
assert row[0] == order_no and row[1] == user_id and row[2] == "miniapp" and row[3] == "pending_payment", row
assert row[4] == 128900 and row[5] == "req-existing-1" and row[6] is not None, row

# 订单明细快照
items = con.execute("select item_type, ref_id, name_snapshot, unit_price, quantity, amount from order_items where order_id=? order by created_at, id", (order_id,)).fetchall()
assert len(items) == 3, items
by_type = {(it[0], it[1]): it for it in items}
fee = by_type[("registration_fee", reg_id)]
assert fee[2] == "报名费" and fee[3] == 98000 and fee[4] == 1 and fee[5] == 98000, fee
photo = by_type[("add_on", addon_photo)]
assert photo[2] == "赛事摄影" and photo[3] == 29900 and photo[4] == 1 and photo[5] == 29900, photo
makeup = by_type[("add_on", addon_makeup)]
assert makeup[2] == "舞台化妆" and makeup[3] == 1000 and makeup[4] == 1 and makeup[5] == 1000, makeup

# 名额：主组 2（含取消订单但报名单仍占名额），folk 0，并发组 1
assert con.execute("select taken from event_groups where id=?", (group_cls,)).fetchone()[0] == 2
assert con.execute("select taken from event_groups where id=?", (group_folk,)).fetchone()[0] == 0
assert con.execute("select taken from event_groups where id=?", (group_conc,)).fetchone()[0] == 1

# 满员失败的选手未建档（回滚）
assert con.execute("select count(*) from players where name='满员选手'").fetchone()[0] == 0

# 候补转报名
row = con.execute("select status, converted_registration_id, handled_at from waitlists where id=?", (waitlist_id,)).fetchone()
assert row[0] == "converted" and row[1] == reg_id and row[2] is not None, row

# 幂等重复未产生多余订单；并发赛事仅 1 条报名/订单
assert con.execute("select count(*) from orders where request_id='req-existing-1'").fetchone()[0] == 1
assert con.execute("select count(*) from registrations where group_id=? and status in ('pending_payment','active')", (group_conc,)).fetchone()[0] == 1
PY
pass "数据库落库、唯一索引、金额快照、名额与候补转换断言正常"

echo "========================================"
echo "全部通过：${pass_count} 项"
