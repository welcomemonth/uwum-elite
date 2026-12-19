#!/usr/bin/env bash
# 小程序端基础与公开赛事/榜单/内容/配置接口（T25）流程测试脚本
#
# 路由约定说明：服务端实现统一使用 /v1 前缀（如 /v1/miniapp/events、/v1/config、
# /v1/ranking、/v1/contents/{key}），对外文档中的 /api/v1 由网关做前缀映射。
# 为避免与后台已有路由（GET /v1/events、/v1/registrations 等）冲突，小程序 BFF
# 统一使用 /v1/miniapp/ 命名空间；T26-T29 的用户接口沿用该前缀与用户 Bearer 鉴权。
#
# 覆盖：公开免登录白名单（仅明确 GET 接口）与管理端路径保护 ->
#       公开赛事列表（仅已发布、状态筛选/分页/组别余量/可选用户 token 标记已报名）->
#       赛事详情（时间线/组别余量/费用/规则/荣誉，草稿与下架 404，不泄露管理字段）->
#       公开内容读取（复用 /v1/contents/{key} GET）->
#       公开榜单与机构榜（复用 /v1/ranking、/v1/institution/ranking，免登录）->
#       公开配置聚合基础（/v1/config 当前赛季/选项/晋级名额/更新时间）->
#       用户 Bearer 中间件与管理端鉴权回归。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18125}"
GRPC_PORT="${GRPC_PORT:-19125}"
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

# bearer_call <method> <path> <token> [data]：不带 cookie，仅 Authorization Bearer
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

# 1. 构建并启动服务（开启微信 mock 模式用于可选用户 token 用例）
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

# 2. 管理员登录（管理端 cookie 鉴权回归）
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/events "" 0
assert_status 401 "未登录访问管理端赛事列表"
pass "管理员登录与管理端鉴权保护正常"

# 提取管理员 cookie 中的 JWT，用于验证用户接口拒绝管理员 token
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
[[ -n "$ADMIN_TOKEN" ]] || fail "未能从 cookie jar 提取管理员 token"

# 3. 小程序用户静默登录（获取 user audience token）
http_call POST /v1/auth/wx-login '{"code":"mock:openid-public:union-public:1","nickname":"公开接口测试用户"}' 0
assert_status 200 "小程序用户静默登录"
USER_TOKEN="$(json_field token)"
USER_ID="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print((d.get("user") or {}).get("id", ""))
PY
)"
[[ -n "$USER_ID" ]] || fail "登录响应缺少用户 ID"

# 4. 准备赛季、赛事、组别
http_call POST /v1/seasons '{"season":{"name":"2027 赛季"}}'
assert_status 200 "创建赛季"
SEASON_ID="$(json_field id)"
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
    "cover_path": "events/demo/cover.jpg",
    "reg_start_at": fmt(reg_start),
    "reg_end_at": fmt(reg_end),
    "lottery_at": fmt(lottery),
    "material_check_at": fmt(material),
    "start_at": fmt(start),
    "refund_policy": "抽签前可无偿退赛，全额原路退回",
    "work_duration_limit": "≤3 分钟",
    "process_desc": "常规赛 → 决赛 → 当天颁奖",
    "honor_desc": "冠军奖金 2000 元，颁发荣誉证书",
}}, ensure_ascii=False))
PY
}

# 报名中赛事（带组别）
http_call POST /v1/events "$(event_body "2027 上海甲级赛" grade_a 上海 上海国际舞蹈中心 98000 -1 240)"
assert_status 200 "创建报名中赛事"
EVENT_REG="$(json_field id)"
http_call POST "/v1/events/${EVENT_REG}/groups" '{"level":"U11","dance_type":"classical","quota":40}'
assert_status 200 "创建组别 U11 classical"
GROUP_U11="$(json_field id)"
http_call POST "/v1/events/${EVENT_REG}/groups" '{"level":"U11","dance_type":"folk","quota":30}'
assert_status 200 "创建组别 U11 folk"
http_call POST "/v1/events/${EVENT_REG}/groups" '{"level":"U15","dance_type":"classical","quota":10}'
assert_status 200 "创建组别 U15 classical"
GROUP_U15="$(json_field id)"
http_call POST "/v1/events/${EVENT_REG}/groups/${GROUP_U15}/close" '{}'
assert_status 200 "关闭组别 U15"
http_call POST "/v1/events/${EVENT_REG}/publish" '{}'
assert_status 200 "发布报名中赛事"

# 即将开始赛事（报名开始时间在未来）
http_call POST /v1/events "$(event_body "2027 北京超级赛" super 北京 国家大剧院 0 48 120)"
assert_status 200 "创建即将开始赛事"
EVENT_UPCOMING="$(json_field id)"
http_call POST "/v1/events/${EVENT_UPCOMING}/groups" '{"level":"U13","dance_type":"classical","quota":20}'
assert_status 200 "创建即将开始赛事组别"
http_call POST "/v1/events/${EVENT_UPCOMING}/publish" '{}'
assert_status 200 "发布即将开始赛事"

# 已截止赛事（报名截止时间在昨天）
http_call POST /v1/events "$(event_body "2027 广州年度总决赛" final 广州 广州体育馆 0 -48 -24)"
assert_status 200 "创建已截止赛事"
EVENT_CLOSED="$(json_field id)"
http_call POST "/v1/events/${EVENT_CLOSED}/publish" '{}'
assert_status 200 "发布已截止赛事"

# 草稿赛事（不公开）
http_call POST /v1/events "$(event_body "2027 草稿赛事" grade_a 上海 待定 100 -1 240)"
assert_status 200 "创建草稿赛事"
EVENT_DRAFT="$(json_field id)"

# 已下架赛事（不公开）
http_call POST /v1/events "$(event_body "2027 已下架赛事" grade_a 深圳 深圳湾体育中心 100 -1 240)"
assert_status 200 "创建下架前赛事"
EVENT_OFFLINE="$(json_field id)"
http_call POST "/v1/events/${EVENT_OFFLINE}/publish" '{}'
assert_status 200 "发布待下架赛事"
http_call POST "/v1/events/${EVENT_OFFLINE}/offline" '{}'
assert_status 200 "下架赛事"
pass "赛季/赛事/组别准备完成"

# 5. 为报名中赛事创建一条用户有效报名（校验余量与 registered_by_me）
http_call POST /v1/players '{"player":{"name":"公开测试选手"},"id_card":"110101201501011234"}'
assert_status 200 "创建选手"
PLAYER_ID="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_REG}\",\"group_id\":\"${GROUP_U11}\",\"player_id\":\"${PLAYER_ID}\",\"user_id\":\"${USER_ID}\",\"source\":\"miniapp\",\"contact_phone\":\"13800138000\"}"
assert_status 200 "创建用户报名"
REG_ID="$(json_field id)"
http_call POST "/v1/registrations/${REG_ID}/confirm" '{}'
assert_status 200 "确认报名"
pass "报名数据与组别余量准备完成"

# 6. 公开赛事列表（免登录）
http_call GET /v1/miniapp/events "" 0
assert_status 200 "公开赛事列表（免登录）"
python3 - "$BODY_FILE" "$EVENT_REG" "$EVENT_UPCOMING" "$EVENT_CLOSED" "$EVENT_DRAFT" "$EVENT_OFFLINE" "$SEASON_ID" <<'PY' || fail "公开赛事列表响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
(ev_reg, ev_upcoming, ev_closed, ev_draft, ev_offline, season_id) = sys.argv[2:8]
items = d.get("list") or []
ids = [e.get("id") for e in items]
assert len(items) == 3, items
assert ev_reg in ids and ev_upcoming in ids and ev_closed in ids, ids
assert ev_draft not in ids and ev_offline not in ids, ids
assert int(d.get("total")) == 3 and int(d.get("page")) == 1 and int(d.get("pageSize")) == 20, d
by_id = {e["id"]: e for e in items}
reg = by_id[ev_reg]
assert reg["name"] == "2027 上海甲级赛" and reg["level"] == "grade_a", reg
assert reg["seasonId"] == season_id and reg["seasonName"] == "2027 赛季", reg
assert reg["city"] == "上海" and reg["venue"] == "上海国际舞蹈中心", reg
assert int(reg["fee"]) == 98000, reg
assert reg["status"] == "registering", reg
assert reg["coverUrl"] == "/static/events/demo/cover.jpg", reg
assert reg.get("eventDate") and reg.get("regEndAt"), reg
assert reg.get("processDesc") and reg.get("honorDesc"), reg
assert reg["registeredByMe"] is False, reg
summary = reg.get("groupSummary") or []
assert len(summary) == 3, summary
u11 = next(g for g in summary if g["level"] == "U11" and g["danceType"] == "classical")
assert u11["quota"] == 40 and u11["registered"] == 1 and u11["remaining"] == 39, u11
assert by_id[ev_upcoming]["status"] == "upcoming", by_id[ev_upcoming]
assert by_id[ev_closed]["status"] == "reg_closed", by_id[ev_closed]
# 不泄露管理端内部字段
raw = open(sys.argv[1], encoding="utf-8").read()
for forbidden in ("coverPath", "excludeFromPrize", "materialsCleanedAt", "scoreRules", "prizeRules"):
    assert forbidden not in raw, forbidden
PY

# 状态筛选与分页
http_call GET '/v1/miniapp/events?status=registering' "" 0
assert_status 200 "按 registering 筛选"
python3 - "$BODY_FILE" "$EVENT_REG" <<'PY' || fail "registering 筛选异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("list") or []
assert len(items) == 1 and items[0]["id"] == sys.argv[2] and items[0]["status"] == "registering", items
PY
http_call GET '/v1/miniapp/events?status=upcoming' "" 0
assert_status 200 "按 upcoming 筛选"
python3 - "$BODY_FILE" "$EVENT_UPCOMING" <<'PY' || fail "upcoming 筛选异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("list") or []
assert len(items) == 1 and items[0]["id"] == sys.argv[2], items
PY
http_call GET '/v1/miniapp/events?status=reg_closed' "" 0
assert_status 200 "按 reg_closed 筛选"
python3 - "$BODY_FILE" "$EVENT_CLOSED" <<'PY' || fail "reg_closed 筛选异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("list") or []
assert len(items) == 1 and items[0]["id"] == sys.argv[2], items
PY
http_call GET '/v1/miniapp/events?page=2&page_size=2' "" 0
assert_status 200 "赛事列表分页"
python3 - "$BODY_FILE" <<'PY' || fail "分页响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(d.get("total")) == 3 and int(d.get("page")) == 2 and int(d.get("pageSize")) == 2, d
assert len(d.get("list") or []) == 1, d
PY
http_call GET '/v1/miniapp/events?status=bad' "" 0
assert_status 400 "非法状态筛选"
assert_reason INVALID_MINAPP_PARAMETER "非法状态筛选"
http_call GET '/v1/miniapp/events?page_size=101' "" 0
assert_status 400 "page_size 超限"
assert_reason INVALID_MINAPP_PARAMETER "page_size 超限"
pass "公开赛事列表筛选/分页/公开字段正常"

# 可选用户 token：标记 registered_by_me
bearer_call GET /v1/miniapp/events "$USER_TOKEN"
assert_status 200 "携带用户 token 访问公开赛事列表"
python3 - "$BODY_FILE" "$EVENT_REG" "$EVENT_UPCOMING" <<'PY' || fail "registered_by_me 标记异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("list") or []
by_id = {e["id"]: e for e in items}
assert by_id[sys.argv[2]]["registeredByMe"] is True, by_id[sys.argv[2]]
assert by_id[sys.argv[3]]["registeredByMe"] is False, by_id[sys.argv[3]]
PY
pass "公开列表可选用户 token 已报名标记正常"

# 7. 赛事详情
http_call GET "/v1/miniapp/events/${EVENT_REG}" "" 0
assert_status 200 "公开赛事详情（免登录）"
python3 - "$BODY_FILE" "$EVENT_REG" "$SEASON_ID" "$GROUP_U11" "$GROUP_U15" <<'PY' || fail "公开赛事详情响应异常"
import json, sys
(ev_id, season_id, group_u11, group_u15) = sys.argv[2:6]
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id") == ev_id and d.get("seasonId") == season_id and d.get("seasonName") == "2027 赛季", d
assert d.get("name") == "2027 上海甲级赛" and d.get("level") == "grade_a" and d.get("status") == "registering", d
assert d.get("city") == "上海" and d.get("venue") == "上海国际舞蹈中心", d
assert int(d.get("fee")) == 98000 and d.get("coverUrl") == "/static/events/demo/cover.jpg", d
assert d.get("refundPolicy") == "抽签前可无偿退赛，全额原路退回", d
assert d.get("workDurationLimit") == "≤3 分钟", d
assert d.get("processDesc") == "常规赛 → 决赛 → 当天颁奖", d
assert d.get("honorDesc") == "冠军奖金 2000 元，颁发荣誉证书", d
tl = d.get("timeline") or {}
for key in ("regStartAt", "regEndAt", "lotteryAt", "materialCheckAt", "startAt"):
    assert tl.get(key), (key, tl)
groups = d.get("groups") or []
assert len(groups) == 3, groups
by_group = {g["groupId"]: g for g in groups}
u11 = by_group[group_u11]
assert u11["level"] == "U11" and u11["danceType"] == "classical", u11
assert u11["birthYearFrom"] == 2016 and u11["birthYearTo"] == 2018, u11
assert u11["quota"] == 40 and u11["registered"] == 1 and u11["remaining"] == 39 and u11["enabled"] is True, u11
u15 = by_group[group_u15]
assert u15["enabled"] is False, u15
raw = open(sys.argv[1], encoding="utf-8").read()
for forbidden in ("coverPath", "excludeFromPrize", "materialsCleanedAt", "scoreRules", "prizeRules"):
    assert forbidden not in raw, forbidden
PY

bearer_call GET "/v1/miniapp/events/${EVENT_REG}" "$USER_TOKEN"
assert_status 200 "携带用户 token 访问赛事详情"
python3 - "$BODY_FILE" <<'PY' || fail "详情 registered_by_me 异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("registeredByMe") is True, d
PY

# 草稿/下架/不存在/非法 ID
http_call GET "/v1/miniapp/events/${EVENT_DRAFT}" "" 0
assert_status 404 "草稿赛事详情不可见"
assert_reason EVENT_NOT_FOUND "草稿赛事详情不可见"
http_call GET "/v1/miniapp/events/${EVENT_OFFLINE}" "" 0
assert_status 404 "下架赛事详情不可见"
assert_reason EVENT_NOT_FOUND "下架赛事详情不可见"
http_call GET "/v1/miniapp/events/01920000-0000-7000-8000-000000000099" "" 0
assert_status 404 "不存在赛事详情"
assert_reason EVENT_NOT_FOUND "不存在赛事详情"
http_call GET "/v1/miniapp/events/not-a-uuid" "" 0
assert_status 400 "非法赛事 ID"
assert_reason INVALID_EVENT_ID "非法赛事 ID"
pass "公开赛事详情/组别余量/隐藏规则正常"

# 8. 公开配置聚合基础（/v1/config）
http_call GET /v1/config "" 0
assert_status 200 "公开配置（免登录）"
python3 - "$BODY_FILE" "$SEASON_ID" <<'PY' || fail "公开配置响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("season") == "2027 赛季" and d.get("seasonId") == sys.argv[2], d
assert d.get("title") and d.get("subtitle"), d
levels = d.get("levels") or []
assert [x["value"] for x in levels] == ["U11", "U13", "U15"], levels
assert "2016-2018" in levels[0]["label"], levels
dance = d.get("danceStyles") or []
assert [x["value"] for x in dance] == ["classical", "folk"], dance
event_levels = d.get("eventLevels") or []
assert [x["value"] for x in event_levels] == ["grade_a", "super", "final"], event_levels
assert d.get("advanceQuota") == 20, d
assert d.get("updatedAt"), d
PY
pass "公开配置聚合基础正常"

# 9. 公开内容读取（复用 /v1/contents/{key} GET；写接口仍受管理端鉴权）
http_call GET /v1/contents/announcement "" 0
assert_status 200 "公开读取未配置内容"
python3 - "$BODY_FILE" <<'PY' || fail "未配置内容响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("key") == "announcement" and d.get("value") == "{}", d
PY
http_call PUT /v1/contents/announcement '{"value":"{\"text\":\"1 月 20 日抽签\"}"}' 1
assert_status 200 "管理员更新公开内容"
http_call GET /v1/contents/announcement "" 0
assert_status 200 "公开读取已更新内容"
python3 - "$BODY_FILE" <<'PY' || fail "公开内容读取异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
v = json.loads(d.get("value", ""))
assert v.get("text") == "1 月 20 日抽签", d
assert d.get("updatedAt"), d
PY
http_call GET /v1/contents/unknown_key "" 0
assert_status 404 "未注册公开内容 key"
assert_reason CONTENT_NOT_FOUND "未注册公开内容 key"
http_call PUT /v1/contents/announcement '{"value":"{\"text\":\"匿名写入\"}"}' 0
assert_status 401 "未登录写入公开内容应拦截"
pass "公开内容读取与管理端写保护正常"

# 10. 公开榜单/机构榜（复用现有路由，保持免登录）
http_call POST /v1/boards "{\"season_id\":\"${SEASON_ID}\",\"level\":\"U11\",\"dance_type\":\"classical\"}"
assert_status 200 "创建榜单"
BOARD_ID="$(json_field id)"
http_call POST "/v1/boards/${BOARD_ID}/publish" '{}'
assert_status 200 "发布榜单"
http_call GET '/v1/ranking?level=U11&dance_type=classical' "" 0
assert_status 200 "公开榜单（免登录）"
python3 - "$BODY_FILE" "$BOARD_ID" <<'PY' || fail "公开榜单响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("boardId") == sys.argv[2], d
assert isinstance(d.get("direct") or [], list) and isinstance(d.get("ranking") or [], list), d
PY
http_call GET /v1/institution/ranking "" 0
assert_status 200 "公开机构榜（免登录）"
python3 - "$BODY_FILE" <<'PY' || fail "公开机构榜响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert isinstance(d.get("institutions") or [], list), d
PY
pass "公开榜单与机构榜免登录正常"

# 11. 鉴权边界：管理端路径不放开、用户接口仅接受 user audience Bearer
http_call GET /v1/institutions "" 0
assert_status 401 "未登录访问机构管理列表"
http_call GET /v1/contents/announcement "" 1
assert_status 200 "管理员 cookie 可读公开内容（兼容）"
http_call POST /v1/contents/announcement '{"value":"{\"text\":\"x\"}"}' 0
assert_status 401 "公开内容非 GET 方法不放行"

# 管理端事件接口不能被公开白名单放开，也不接受用户 Bearer 代替管理员 cookie
http_call GET /v1/events "" 0
assert_status 401 "未登录访问管理端赛事列表"
bearer_call GET /v1/events "$USER_TOKEN"
assert_status 401 "用户 token 不能访问管理端赛事列表"

# 小程序用户命名空间默认要求 Bearer（T26-T29 可复用）
http_call POST /v1/miniapp/events '{}' 0
assert_status 401 "无 token 访问小程序用户接口"
http_call GET /v1/miniapp/registrations/mine "" 0
assert_status 401 "无 token 访问小程序我的报名"
http_call GET /v1/miniapp/registrations/mine "" 1
assert_status 401 "仅管理员 cookie 访问小程序用户接口"
bearer_call GET /v1/miniapp/registrations/mine "$ADMIN_TOKEN"
assert_status 403 "管理员 token 访问小程序用户接口应 403"
# 用户 token 通过中间件后进入业务路由（该路由 T29 实现，此处应为 404 而非 401/403）
bearer_call GET /v1/miniapp/registrations/mine "$USER_TOKEN"
if [[ "$HTTP_STATUS" != "404" ]]; then
  fail "用户 token 访问小程序命名空间应通过鉴权（期望 404），实际 ${HTTP_STATUS}"
fi
pass "公开白名单与用户/管理端鉴权边界正常"

# 12. 管理端接口回归（管理员 cookie 仍可正常访问）
http_call GET /v1/events "" 1
assert_status 200 "管理员访问赛事列表"
http_call GET "/v1/events/${EVENT_REG}" "" 1
assert_status 200 "管理员访问赛事详情"
pass "管理端与用户 Bearer 鉴权回归正常"

# 13. 数据库落库简单校验
python3 - "$DB_FILE" "$EVENT_REG" "$EVENT_OFFLINE" "$GROUP_U11" <<'PY' || fail "数据库落库校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
taken = con.execute("select taken from event_groups where id = ?", (sys.argv[4],)).fetchone()[0]
assert taken == 1, taken
status = con.execute("select status from events where id = ?", (sys.argv[3],)).fetchone()[0]
assert status == "offline", status
PY
pass "数据库落库状态校验正常"

echo "========================================"
echo "全部通过：${pass_count} 项"
