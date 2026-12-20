#!/usr/bin/env bash
# 抽签 H5 授权/查询/抽签流程（T31）端到端测试脚本
# 覆盖：各前端地址站点配置 -> token 解析与仅微信 UA(404) -> 公众号网页授权(state/cookie/回调签发
#       7 天 HttpOnly de_lottery_auth 绑定 token，错误 state 记录 lottery.auth_failed)->
#       未授权 401 -> lookup/query/draw/choose_genre、已抽幂等、身份落库与 lottery.drawn 日志 ->
#       截止后查询触发自动分配（auto_drawn=true，lottery.auto_drawn）与停用链接 409。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18121}"
GRPC_PORT="${GRPC_PORT:-19121}"
BASE="http://127.0.0.1:${HTTP_PORT}"
WX_UA="Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 MicroMessenger/8.0.49"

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
  # 各独立前端地址（本地不同端口）；H5 地址指向后端便于脚本验证授权回调
  admin_base_url: http://localhost:5173
  public_base_url: http://localhost:5175
  dashboard_base_url: http://localhost:5173
  institution_base_url: http://localhost:5174
  h5_base_url: http://127.0.0.1:${HTTP_PORT}
  website_base_url: http://localhost:5176
data:
  database:
    driver: sqlite3
    source: "file:${DB_FILE}?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
    debug: false
    auto_migrate: true
scheduler:
  status_tick_seconds: 60
  task_timeout_seconds: 30
EOF

JAR="$TMP_DIR/admin_cookies.txt"
H5_JAR="$TMP_DIR/h5_cookies.txt"
H5_JAR2="$TMP_DIR/h5_cookies2.txt"
H5_NOAUTH="$TMP_DIR/h5_noauth.txt"
HDR_FILE="$TMP_DIR/headers.txt"
touch "$JAR" "$H5_JAR" "$H5_JAR2" "$H5_NOAUTH"
BODY_FILE="$TMP_DIR/body.json"

pass_count=0
fail() {
  echo "FAIL: $*" >&2
  if [[ -f "$BODY_FILE" ]]; then
    echo "响应体: $(cat "$BODY_FILE")" >&2
  fi
  if [[ -f "$TMP_DIR/server.log" ]]; then
    echo "--- server.log 末尾 ---" >&2
    tail -60 "$TMP_DIR/server.log" >&2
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

# H5 接口调用：$1=方法 $2=路径 $3=body $4=cookie文件（空表示不带 cookie） $5=是否使用微信 UA（默认 1）
h5_call() {
  local method="$1" path="$2" data="${3:-}" jar="${4:-}" wxua="${5:-1}"
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson')
  if [[ "$wxua" == "1" ]]; then
    args+=(-A "$WX_UA")
  else
    args+=(-A "Mozilla/5.0 Chrome/120")
  fi
  if [[ -n "$jar" ]]; then
    args+=(-b "$jar" -c "$jar")
  fi
  if [[ -n "$data" ]]; then
    args+=(--data "$data")
  fi
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "H5 请求失败 ${method} ${path}"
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

# 执行 OAuth 跳转与回调：$1=token $2=cookie jar $3=mock code
oauth_login() {
  local token="$1" jar="$2" code="$3"
  HTTP_STATUS="$(curl -sS -D "$HDR_FILE" -o "$BODY_FILE" -w '%{http_code}' \
    -A "$WX_UA" -b "$jar" -c "$jar" "${BASE}/h5/lottery/${token}/auth/start")" || fail "auth/start 请求失败"
  assert_status 302 "auth/start 跳转"
  local location
  location="$(tr -d '\r' < "$HDR_FILE" | awk 'tolower($1)=="location:"{print $2}' | tail -1)"
  local state
  state="$(python3 - "$location" <<'PY'
import sys, urllib.parse
q = urllib.parse.urlparse(sys.argv[1]).query
print(urllib.parse.parse_qs(q).get("state", [""])[0])
PY
)"
  [[ -n "$state" ]] || fail "auth/start Location 缺少 state: ${location}"
  HTTP_STATUS="$(curl -sS -D "$HDR_FILE" -o "$BODY_FILE" -w '%{http_code}' \
    -A "$WX_UA" -b "$jar" -c "$jar" \
    "${BASE}/h5/lottery/${token}/auth/callback?code=${code}&state=${state}")" || fail "auth/callback 请求失败"
  assert_status 302 "auth/callback 跳转"
}

# 1. 启动服务（mock 公众号授权，强制 wechat 授权模式）
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_OAUTH_MOCK=1 LOTTERY_AUTH_MODE=wechat WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do
  if curl -s -o /dev/null "${BASE}/v1/lottery-sessions"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/lottery-sessions" || fail "服务未就绪"
pass "服务启动成功（mock OAuth / wechat 授权模式） (${BASE})"

go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"

# 2. 各前端地址站点配置（来自 sqlite 配置）
http_call GET /v1/site-config "" 0
assert_status 200 "读取站点配置"
assert_field dashboardBaseUrl http://localhost:5173 " dashboard 前端地址"
assert_field institutionBaseUrl http://localhost:5174 " institution 前端地址"
assert_field h5BaseUrl "$BASE" " h5 前端地址"
assert_field websiteBaseUrl http://localhost:5176 " website 前端地址"
pass "多前端地址配置读取正常（dashboard/institution/h5/website 不同端口）"

# 3. 创建选手与抽签会话
http_call POST /v1/players '{"player":{"name":"抽签甲"},"id_card":"110101201501018001"}'
assert_status 200 "创建选手甲"
P1="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"抽签乙"},"id_card":"110101201501018002"}'
assert_status 200 "创建选手乙"
P2="$(json_field id)"

http_call POST /v1/lottery-sessions "{\"source\":\"excel\",\"event_name\":\"2027 抽签 H5 测试赛\",\"competition_time\":\"2027-06-01 09:00\",\"competition_venue\":\"上海国际舞蹈中心\",\"groups\":[{\"genre\":\"classical\",\"age_group\":\"U11\",\"letter\":\"A\",\"size\":5},{\"genre\":\"folk\",\"age_group\":\"U11\",\"letter\":\"A\",\"size\":5}],\"entries\":[{\"player_id\":\"${P1}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"抽签甲\",\"program_snapshot\":\"春闺梦\",\"institution_snapshot\":\"艺校\"},{\"player_id\":\"${P1}\",\"genre\":\"folk\",\"age_group\":\"U11\",\"name_snapshot\":\"抽签甲\",\"program_snapshot\":\"雀之灵\"},{\"player_id\":\"${P2}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"抽签乙\"}]}"
assert_status 200 "创建主抽签会话"
TOKEN1="$(json_field linkToken)"
S1="$(json_field id)"
python3 - "$BODY_FILE" <<'PY' || fail "主抽签会话响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d["eventName"] == "2027 抽签 H5 测试赛" and d["source"] == "excel", d
assert len(d["groups"]) == 2 and len(d["entries"]) == 3, d
PY

# 第二个会话：已截止（用于截止后查询自动分配），后续停用链接
http_call POST /v1/lottery-sessions "{\"source\":\"excel\",\"event_name\":\"2027 已截止抽签\",\"end_at\":\"2020-01-01T00:00:00Z\",\"groups\":[{\"genre\":\"classical\",\"age_group\":\"U11\",\"letter\":\"A\",\"size\":5}],\"entries\":[{\"player_id\":\"${P2}\",\"genre\":\"classical\",\"age_group\":\"U11\",\"name_snapshot\":\"抽签乙\"}]}"
assert_status 200 "创建已截止抽签会话"
TOKEN2="$(json_field linkToken)"
LINK2="$(json_field linkId)"
pass "抽签会话与公开链接准备完成"

# 4. 仅微信 UA 可访问；停用前元信息/未授权校验
h5_call GET "/h5/lottery/${TOKEN1}" "" "" 0
assert_status 404 "非微信 UA 访问元信息应 404"
h5_call POST "/h5/lottery/${TOKEN1}/lookup" '{"id_card":"110101201501018001"}' "" 0
assert_status 404 "非微信 UA 调用 lookup 应 404"
h5_call GET "/h5/lottery/${TOKEN1}" "" "" 1
assert_status 200 "微信 UA 读取元信息"
assert_field eventName "2027 抽签 H5 测试赛" "元信息赛事名"
assert_field status ongoing "元信息状态"
assert_field disabled false "元信息 disabled"
assert_field authorized false "未授权 authorized=false"
assert_field competitionVenue "上海国际舞蹈中心" "比赛地点"
python3 - "$BODY_FILE" <<'PY' || fail "元信息 genres/serverTime 异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
g = d.get("genres") or []
assert [x["key"] for x in g] == ["classical", "folk"], g
assert g[0]["label"] == "古典舞" and g[1]["label"] == "民族民间舞", g
assert d.get("serverTime"), d
PY
h5_call POST "/h5/lottery/${TOKEN1}/lookup" '{"id_card":"110101201501018001"}' "$H5_NOAUTH" 1
assert_status 401 "未授权 lookup 应 401"
assert_reason LOTTERY_H5_UNAUTHORIZED "未授权 lookup reason"
h5_call GET "/h5/lottery/NO-SUCH-TOKEN" "" "" 1
assert_status 404 "不存在 token 元信息 404"
pass "微信 UA 限制、元信息与未授权拦截正常"

# 5. 公众号网页授权：state 校验、错误回跳、签发 7 天 HttpOnly Cookie 绑定 token
HTTP_STATUS="$(curl -sS -D "$HDR_FILE" -o "$BODY_FILE" -w '%{http_code}' \
  -A "$WX_UA" -b "$H5_JAR" -c "$H5_JAR" "${BASE}/h5/lottery/${TOKEN1}/auth/start")" || fail "auth/start 请求失败"
assert_status 302 "auth/start 跳转"
LOCATION="$(tr -d '\r' < "$HDR_FILE" | awk 'tolower($1)=="location:"{print $2}' | tail -1)"
python3 - "$LOCATION" "$BASE" "$TOKEN1" <<'PY' || fail "auth/start 跳转地址异常"
import sys, urllib.parse
u = urllib.parse.urlparse(sys.argv[1])
q = urllib.parse.parse_qs(u.query)
assert "open.weixin.qq.com" in u.netloc, sys.argv[1]
assert q.get("appid", [""])[0] == "mock-official-appid", q
assert q.get("scope", [""])[0] == "snsapi_userinfo", q
assert q.get("redirect_uri", [""])[0] == sys.argv[2] + "/h5/lottery/" + sys.argv[3] + "/auth/callback", q
assert q.get("state", [""])[0], q
PY
STATE="$(python3 - "$LOCATION" <<'PY'
import sys, urllib.parse
q = urllib.parse.urlparse(sys.argv[1]).query
print(urllib.parse.parse_qs(q).get("state", [""])[0])
PY
)"
# 错误 state：302 回 H5 auth_error=1，并记录 lottery.auth_failed
HTTP_STATUS="$(curl -sS -D "$HDR_FILE" -o "$BODY_FILE" -w '%{http_code}' \
  -A "$WX_UA" -b "$H5_JAR" \
  "${BASE}/h5/lottery/${TOKEN1}/auth/callback?code=mock:openid-h5:union-h5&state=wrong-state")" || fail "错误 state 回调请求失败"
assert_status 302 "错误 state 回调跳转"
grep -qi '^location:.*auth_error=1' "$HDR_FILE" || fail "错误 state 应回跳 auth_error=1"
# 正确回调：换取身份并签发 7 天 HttpOnly Cookie
HTTP_STATUS="$(curl -sS -D "$HDR_FILE" -o "$BODY_FILE" -w '%{http_code}' \
  -A "$WX_UA" -b "$H5_JAR" -c "$H5_JAR" \
  "${BASE}/h5/lottery/${TOKEN1}/auth/callback?code=mock:openid-h5:union-h5&state=${STATE}")" || fail "auth/callback 请求失败"
assert_status 302 "auth/callback 成功跳转"
grep -qi "^location: ${BASE}/lottery/${TOKEN1}" "$HDR_FILE" || fail "回调成功应回跳 /lottery/{token}"
python3 - "$HDR_FILE" <<'PY' || fail "de_lottery_auth Cookie 属性异常"
import sys
headers = open(sys.argv[1], encoding="utf-8", errors="ignore").read().splitlines()
cookies = [h for h in headers if h.lower().startswith("set-cookie:") and "de_lottery_auth=" in h]
assert cookies, headers
c = cookies[-1].lower()
assert "httponly" in c, c
assert "max-age=604800" in c, c
assert "samesite=lax" in c, c
assert "de_lottery_auth=" in c and "de_lottery_state=" not in c, c
PY
h5_call GET "/h5/lottery/${TOKEN1}" "" "$H5_JAR" 1
assert_field authorized true "授权后 authorized=true"
# 换比赛 token 时旧 Cookie 不通用
h5_call POST "/h5/lottery/${TOKEN2}/query" '{"id_card":"110101201501018002"}' "$H5_JAR" 1
assert_status 401 "旧 token Cookie 访问新会话应 401"
pass "公众号网页授权 state/回调/Cookie 绑定 token 与错误回跳正常"

# 6. lookup / query / draw / choose_genre / 已抽幂等
h5_call POST "/h5/lottery/${TOKEN1}/lookup" '{"id_card":" 110101201501018001 ","name":" 抽 签 甲 "}' "$H5_JAR" 1
assert_status 200 "lookup 查询"
python3 - "$BODY_FILE" <<'PY' || fail "lookup 响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
entries = d.get("entries") or []
assert len(entries) == 2, entries
e = entries[0]
assert e["name"] == "抽签甲" and e["genre"] == "classical" and e["genreLabel"] == "古典舞", e
assert e["ageGroup"] == "U11" and e["program"] == "春闺梦" and e["institution"] == "艺校", e
assert e.get("slot") in (None, {}) and e.get("drawn") is False and e.get("autoDrawn") is False, e
raw = open(sys.argv[1], encoding="utf-8").read()
assert "110101201501018001" not in raw and "idCard" not in raw and "contactPhone" not in raw, raw
PY
h5_call POST "/h5/lottery/${TOKEN1}/query" '{"id_card":"110101201501018002"}' "$H5_JAR" 1
assert_status 200 "query 查询"
python3 - "$BODY_FILE" <<'PY' || fail "query 响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
entries = d.get("entries") or []
assert len(entries) == 1 and entries[0]["name"] == "抽签乙", entries
PY
h5_call POST "/h5/lottery/${TOKEN1}/query" '{"id_card":"110101201501018099"}' "$H5_JAR" 1
assert_status 404 "未命中证件号 404"
assert_reason LOTTERY_H5_NOT_MATCHED "未命中证件号 reason"
h5_call POST "/h5/lottery/${TOKEN1}/draw" '{"name":"抽签甲","id_card":"110101201501018001","genre":""}' "$H5_JAR" 1
assert_status 200 "draw 需选择舞种"
assert_field status choose_genre "choose_genre 状态"
python3 - "$BODY_FILE" <<'PY' || fail "choose_genre 响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
choices = d.get("choices") or []
assert [c["key"] for c in choices] == ["classical", "folk"], choices
assert all(c.get("label") for c in choices), choices
assert len(d.get("entries") or []) == 2, d
PY
h5_call POST "/h5/lottery/${TOKEN1}/draw" '{"name":"抽签甲","id_card":"110101201501018001","genre":"classical"}' "$H5_JAR" 1
assert_status 200 "抽出古典舞"
assert_field status drawn "古典舞抽签状态"
python3 - "$BODY_FILE" <<'PY' || fail "抽签结果异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
entries = {e["genre"]: e for e in (d.get("entries") or [])}
c = entries["classical"]
assert c.get("drawn") is True and c.get("autoDrawn") is False, c
slot = c.get("slot") or {}
assert slot.get("letter") == "A" and int(slot.get("no") or 0) > 0, c
assert entries["folk"].get("drawn") is False, entries["folk"]
PY
h5_call POST "/h5/lottery/${TOKEN1}/draw" '{"name":"抽签甲","id_card":"110101201501018001","genre":"classical"}' "$H5_JAR" 1
assert_status 200 "重复抽签幂等"
assert_field status already_drawn "重复抽签状态"
# 剩余舞种直接抽签
h5_call POST "/h5/lottery/${TOKEN1}/draw" '{"name":"抽签甲","id_card":"110101201501018001","genre":""}' "$H5_JAR" 1
assert_status 200 "剩余舞种直接抽签"
assert_field status drawn "剩余舞种抽签状态"
h5_call POST "/h5/lottery/${TOKEN1}/draw" '{"name":"抽签乙","id_card":"110101201501018001","genre":""}' "$H5_JAR" 1
assert_status 404 "姓名与证件号不匹配 404"
assert_reason LOTTERY_H5_NOT_MATCHED "姓名不匹配 reason"
pass "lookup/query/choose_genre/draw 与已抽幂等正常"

# 7. 第二个会话：独立 OAuth 授权后，截止后查询触发自动分配
oauth_login "$TOKEN2" "$H5_JAR2" "mock:openid-h5-2:union-h5-2"
h5_call GET "/h5/lottery/${TOKEN2}" "" "$H5_JAR2" 1
assert_field status ended "已截止会话状态"
assert_field authorized true "第二个会话已授权"
h5_call POST "/h5/lottery/${TOKEN2}/query" '{"id_card":"110101201501018002"}' "$H5_JAR2" 1
assert_status 200 "截止后查询"
python3 - "$BODY_FILE" <<'PY' || fail "截止后查询自动分配结果异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
entries = d.get("entries") or []
assert len(entries) == 1, entries
e = entries[0]
assert e.get("drawn") is True and e.get("autoDrawn") is True, e
slot = e.get("slot") or {}
assert slot.get("letter") == "A" and int(slot.get("no") or 0) > 0, e
assert e.get("drawnAt"), e
PY
h5_call POST "/h5/lottery/${TOKEN2}/draw" '{"name":"抽签乙","id_card":"110101201501018002","genre":""}' "$H5_JAR2" 1
assert_status 200 "截止后抽签幂等"
assert_field status already_drawn "截止后抽签状态"
pass "截止后查询触发自动分配与抽签幂等正常"

# 8. 停用公开链接：元信息 disabled=true，查询返回 409
http_call POST "/v1/public-links/${LINK2}/disable" '{}'
assert_status 200 "停用第二个抽签链接"
h5_call GET "/h5/lottery/${TOKEN2}" "" "$H5_JAR2" 1
assert_status 200 "停用后读取元信息"
assert_field disabled true "停用后 disabled=true"
h5_call POST "/h5/lottery/${TOKEN2}/query" '{"id_card":"110101201501018002"}' "$H5_JAR2" 1
assert_status 409 "停用后查询 409"
assert_reason LOTTERY_H5_LINK_DISABLED "停用后查询 reason"
pass "停用公开链接状态与 409 拦截正常"

# 9. 数据库、身份记录、事件日志与安全边界校验
python3 - "$DB_FILE" "$S1" "$TOKEN2" <<'PY' || fail "数据库/身份校验失败"
import json, sqlite3, sys
(db, s1, token2) = sys.argv[1:4]
con = sqlite3.connect(db)
# 公众号身份落库
ident = con.execute("select id, user_id, app_type, app_id, openid, union_id, nickname from user_wechat_identities where app_type='official_account' and openid='openid-h5'").fetchone()
assert ident is not None, "应写入公众号身份"
identity_id, user_id = ident[0], ident[1]
assert ident[3] == "mock-official-appid" and ident[4] == "openid-h5" and ident[5] == "union-h5", ident

# 主会话手动抽签条目记录 drawn_by_user_id/drawn_by_identity_id
rows = con.execute("select id, genre, group_letter, slot_no, auto_drawn, drawn_by_user_id, drawn_by_identity_id from lottery_entries where session_id=? order by genre", (s1,)).fetchall()
drawn_p1 = [r for r in rows if r[1] in ("classical", "folk") and r[5] is not None]
assert len(drawn_p1) == 2, drawn_p1
# 抽签甲两条（classical + folk）应带身份且非自动分配；抽签乙 manual 未抽
by_key = {(r[1], r[4]): r for r in rows}
# 两个 classical（甲已手动抽、乙未抽），folk 一条（甲已抽）
manual_classical = [r for r in rows if r[1] == "classical" and r[5] is not None]
assert len(manual_classical) == 1, manual_classical
assert manual_classical[0][5] == user_id and manual_classical[0][6] == identity_id, manual_classical
assert manual_classical[0][4] == 0 and manual_classical[0][2] == "A" and int(manual_classical[0][3] or 0) > 0, manual_classical
manual_folk = [r for r in rows if r[1] == "folk"]
assert len(manual_folk) == 1 and manual_folk[0][4] == 0 and manual_folk[0][5] is not None and manual_folk[0][6] is not None, manual_folk

# 第二会话自动分配：auto_drawn=1 且 drawn_by_* 为空
s2 = con.execute("select ls.id from lottery_sessions ls join public_links pl on pl.id = ls.link_id where pl.token=?", (token2,)).fetchone()[0]
auto_rows = con.execute("select genre, group_letter, slot_no, auto_drawn, drawn_by_user_id, drawn_by_identity_id from lottery_entries where session_id=?", (s2,)).fetchall()
assert len(auto_rows) == 1, auto_rows
assert auto_rows[0][0] == "classical" and auto_rows[0][1] == "A" and auto_rows[0][2] == 1, auto_rows
assert auto_rows[0][3] == 1 and auto_rows[0][4] is None and auto_rows[0][5] is None, auto_rows
PY

grep -q "event=lottery.drawn" "$TMP_DIR/server.log" || fail "缺少 lottery.drawn 事件日志"
grep -q "event=lottery.auto_drawn" "$TMP_DIR/server.log" || fail "缺少 lottery.auto_drawn 事件日志"
grep -q "event=lottery.auth_failed" "$TMP_DIR/server.log" || fail "缺少 lottery.auth_failed 事件日志"
grep -q "source=h5_query" "$TMP_DIR/server.log" || fail "自动分配日志应标记 source=h5_query"
if grep -q "110101201501018001\|110101201501018002" "$TMP_DIR/server.log"; then
  fail "业务日志不应泄露证件号明文"
fi
pass "数据库身份记录、自动分配落库与安全日志校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
