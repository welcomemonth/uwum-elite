#!/usr/bin/env bash
# 赛事组别（event_groups）业务流程测试脚本
# 覆盖：建赛事 -> 建组别（默认出生年份）-> 唯一约束 -> 参数校验 ->
#       列表/详情 -> 调整名额 -> 关闭/重开 -> 跨赛事隔离 -> 删除 ->
#       发布后状态限制 -> 鉴权。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18080}"
GRPC_PORT="${GRPC_PORT:-19080}"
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

# 发送请求：$1=方法 $2=路径 [$3=JSON body] [$4=是否携带 cookie，默认 1]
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

# 从响应体读取顶层字段：$1=字段名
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

# 1. 构建并启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!

for _ in $(seq 1 50); do
  if curl -s -o /dev/null "${BASE}/v1/events"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/events" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 初始化管理员并登录
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
if [[ ! -s "$JAR" ]] || ! grep -q "access_token" "$JAR"; then
  fail "登录未写入 access_token cookie"
fi
pass "管理员登录并获取 cookie"

# 3. 未带 cookie 访问应 401
http_call GET /v1/events 0 "0"
assert_status 401 "未登录访问"
pass "未登录访问被拒绝 (401)"

# 4. 创建草稿赛事（赛季用随机 UUID，事件域当前不校验赛季归属）
SEASON_ID="01920000-0000-7000-8000-00000000aaaa"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 测试赛事\",\"level\":\"grade_a\",\"city\":\"上海\",\"venue\":\"舞蹈中心\",\"fee\":98000}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
assert_field status draft "新建赛事应为草稿"
pass "创建草稿赛事 ${EVENT_ID}"

# 5. 创建组别：不传出生年份应自动按系统默认规则补齐（U11=2016-2018）
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":40}'
assert_status 200 "创建组别 U11/classical"
GROUP_ID="$(json_field id)"
[[ "$GROUP_ID" != "null" && -n "$GROUP_ID" ]] || fail "创建组别未返回 id"
assert_field eventId "$EVENT_ID" "组别 event_id"
assert_field birthYearFrom 2016 "U11 起始出生年份"
assert_field birthYearTo 2018 "U11 结束出生年份"
assert_field quota 40 "组别名额"
assert_field taken 0 "组别已占名额"
assert_field remaining 40 "组别剩余名额"
assert_field enabled true "新建组别默认启用"
pass "创建组别 ${GROUP_ID}（默认出生年份 2016-2018）"

# 6. 重复组别应返回 409
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":20}'
assert_status 409 "重复创建组别"
assert_reason EVENT_GROUP_ALREADY_EXISTS "重复创建组别"
pass "重复组别被唯一约束拒绝 (409)"

# 7. 参数校验
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U99","dance_type":"classical","quota":10}'
assert_status 400 "非法组别级别"
assert_reason INVALID_EVENT_GROUP_PARAMETER "非法组别级别"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U13","dance_type":"ballet","quota":10}'
assert_status 400 "非法舞种"
assert_reason INVALID_EVENT_GROUP_PARAMETER "非法舞种"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U13","dance_type":"folk","quota":0}'
assert_status 400 "非法名额"
assert_reason INVALID_EVENT_GROUP_PARAMETER "非法名额"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U13","dance_type":"folk","quota":10,"birth_year_from":2016,"birth_year_to":2014}'
assert_status 400 "出生年份倒序"
assert_reason INVALID_EVENT_GROUP_PARAMETER "出生年份倒序"
pass "组别参数校验生效"

# 8. 列表与详情
http_call GET "/v1/events/${EVENT_ID}/groups"
assert_status 200 "组别列表"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("groups", [])))
PY
)"
[[ "$COUNT" == "1" ]] || fail "组别列表应返回 1 条，实际 ${COUNT}"
http_call GET "/v1/events/${EVENT_ID}/groups/${GROUP_ID}"
assert_status 200 "组别详情"
assert_field id "$GROUP_ID" "组别详情 id"
assert_field level U11 "组别详情 level"
assert_field danceType classical "组别详情 dance_type"
pass "组别列表与详情查询正常"

# 9. 调整名额：只能调大
http_call PUT "/v1/events/${EVENT_ID}/groups/${GROUP_ID}/quota" '{"quota":35}'
assert_status 400 "调小名额应被拒绝"
assert_reason INVALID_EVENT_GROUP_PARAMETER "调小名额"
http_call PUT "/v1/events/${EVENT_ID}/groups/${GROUP_ID}/quota" '{"quota":50}'
assert_status 200 "调大名额"
assert_field quota 50 "调整后名额"
assert_field registered 0 "调整后已报名"
assert_field remaining 50 "调整后剩余名额"
fresh_second="$(json_field groupId)"
[[ "$fresh_second" == "$GROUP_ID" ]] || fail "响应 group_id 不匹配"
http_call GET "/v1/events/${EVENT_ID}/groups/${GROUP_ID}"
assert_field quota 50 "详情同步新名额"
pass "名额只能调大且即时生效"

# 10. 关闭 / 重新开放组别
http_call POST "/v1/events/${EVENT_ID}/groups/${GROUP_ID}/close"
assert_status 200 "关闭组别"
assert_field enabled false "关闭后 enabled"
http_call GET "/v1/events/${EVENT_ID}/groups/${GROUP_ID}"
assert_field enabled false "关闭后详情 enabled"
http_call POST "/v1/events/${EVENT_ID}/groups/${GROUP_ID}/reopen"
assert_status 200 "重新开放组别"
assert_field enabled true "重开后 enabled"
pass "组别关闭/重开正常"

# 11. 跨赛事隔离与删除
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"第二场赛事\",\"level\":\"super\",\"venue\":\"二号馆\"}}"
assert_status 200 "创建第二场赛事"
EVENT2_ID="$(json_field id)"
http_call GET "/v1/events/${EVENT2_ID}/groups/${GROUP_ID}"
assert_status 404 "跨赛事查询组别"
assert_reason EVENT_GROUP_NOT_FOUND "跨赛事查询组别"
http_call POST "/v1/events/${EVENT2_ID}/groups" '{"level":"U11","dance_type":"classical","quota":10}'
assert_status 200 "第二场赛事创建组别"
GROUP2_ID="$(json_field id)"
http_call DELETE "/v1/events/${EVENT2_ID}/groups/${GROUP2_ID}"
assert_status 200 "删除草稿赛事组别"
http_call GET "/v1/events/${EVENT2_ID}/groups/${GROUP2_ID}"
assert_status 404 "删除后查询组别"
assert_reason EVENT_GROUP_NOT_FOUND "删除后查询组别"
pass "组别跨赛事隔离与删除正常"

# 12. 发布赛事后限制：不可新增/删除组别
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"
assert_field status registering "发布后状态"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U13","dance_type":"classical","quota":10}'
assert_status 400 "已发布赛事新增组别"
assert_reason INVALID_EVENT_STATUS "已发布赛事新增组别"
http_call DELETE "/v1/events/${EVENT_ID}/groups/${GROUP_ID}"
assert_status 400 "已发布赛事删除组别"
assert_reason INVALID_EVENT_STATUS "已发布赛事删除组别"
# 已发布赛事仍可调整名额与开关
http_call PUT "/v1/events/${EVENT_ID}/groups/${GROUP_ID}/quota" '{"quota":60}'
assert_status 200 "已发布赛事调大名额"
assert_field quota 60 "已发布赛事新名额"
pass "已发布赛事组别操作限制正确"

# 13. 数据库结构与数据校验
python3 - "$DB_FILE" <<'PY' || fail "数据库结构与数据校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "event_groups" in tables, "event_groups 表不存在"
indexes = {r[0] for r in con.execute("select name from sqlite_master where type='index'")}
assert "uq_event_groups_event_level_dance" in indexes, "唯一索引不存在"
assert "idx_event_groups_event" in indexes, "赛事索引不存在"
row = con.execute(
    "select level, dance_type, birth_year_from, birth_year_to, quota, taken, enabled from event_groups where level='U11' and dance_type='classical' and enabled=1"
).fetchone()
assert row == ("U11", "classical", 2016, 2018, 60, 0, 1), row
PY
pass "数据库表结构、索引与落库数据校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
