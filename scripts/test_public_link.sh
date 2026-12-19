#!/usr/bin/env bash
# 公共链接（public_links）业务流程测试脚本
# 覆盖：创建（kind 与授权策略匹配、默认策略、token 生成）-> 参数校验 ->
#       列表筛选/详情/按 token 解析 -> 更新（不可变字段保护）->
#       停用/启用 -> 重新生成 token（旧 token 立即失效）-> 有效期校验 ->
#       鉴权与数据库约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18088}"
GRPC_PORT="${GRPC_PORT:-19088}"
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
  if curl -s -o /dev/null "${BASE}/v1/public-links"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/public-links" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 登录与鉴权
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/public-links "" 0
assert_status 401 "未登录访问"
pass "管理员登录与未登录拦截正常"

# 3. 创建公共链接：kind 与授权策略匹配、默认策略、token 生成
http_call POST /v1/public-links '{"kind":"lottery","title":" 2027 抽签 ","config":"{\"schema_version\":1}","share_desc":"快来抽签"}'
assert_status 200 "创建抽签链接"
LINK1="$(json_field id)"
TOKEN1="$(json_field token)"
assert_field kind lottery "链接 kind"
assert_field authPolicy wechat_oauth "抽签链接默认授权策略"
assert_field status active "初始状态"
assert_field title "2027 抽签" "标题去空白"
[[ "$TOKEN1" =~ ^[A-Za-z0-9]{16,}$ ]] || fail "token 应为 16 位以上字母数字，实际=${TOKEN1}"
[[ "$(json_field createdByAdminId)" != "" ]] || fail "应记录 created_by_admin_id"

http_call POST /v1/public-links '{"kind":"audio_review","title":"音频核对"}'
assert_status 200 "创建音频核对链接"
LINK2="$(json_field id)"
TOKEN2="$(json_field token)"
assert_field authPolicy none "音频核对默认授权策略"
[[ "$TOKEN1" != "$TOKEN2" ]] || fail "不同链接 token 应不同"
pass "公共链接创建与默认策略正常"

# 4. 参数校验
http_call POST /v1/public-links '{"kind":"lottery","auth_policy":"none"}'
assert_status 400 "lottery 配 none"
assert_reason INVALID_PUBLIC_LINK_PARAMETER "lottery 配 none"
http_call POST /v1/public-links '{"kind":"audio_review","auth_policy":"wechat_oauth"}'
assert_status 400 "audio_review 配 wechat_oauth"
assert_reason INVALID_PUBLIC_LINK_PARAMETER "audio_review 配 wechat_oauth"
http_call POST /v1/public-links '{"kind":"other"}'
assert_status 400 "非法 kind"
assert_reason INVALID_PUBLIC_LINK_PARAMETER "非法 kind"
http_call POST /v1/public-links '{"kind":"audio_review","config":"not-json"}'
assert_status 400 "非法 config JSON"
assert_reason INVALID_PUBLIC_LINK_PARAMETER "非法 config JSON"
http_call POST /v1/public-links '{"kind":"audio_review","start_at":"2027-01-02T00:00:00Z","end_at":"2027-01-01T00:00:00Z"}'
assert_status 400 "结束早于开始"
assert_reason INVALID_PUBLIC_LINK_PARAMETER "结束早于开始"
pass "公共链接参数校验正常"

# 5. 有效期链接解析校验
http_call POST /v1/public-links '{"kind":"audio_review","title":"未开始","start_at":"2030-01-01T00:00:00Z"}'
assert_status 200 "创建未开始链接"
LINK3="$(json_field id)"
TOKEN3="$(json_field token)"
http_call GET "/v1/public-links/by-token/${TOKEN1}"
assert_status 200 "解析有效 token"
assert_field id "$LINK1" "解析返回链接 ID"
http_call GET "/v1/public-links/by-token/${TOKEN3}"
assert_status 400 "未到开始时间"
assert_reason PUBLIC_LINK_EXPIRED "未到开始时间"
http_call GET "/v1/public-links/by-token/missingtoken123456"
assert_status 404 "未知 token"
assert_reason PUBLIC_LINK_NOT_FOUND "未知 token"
pass "公共链接 token 解析与有效期校验正常"

# 6. 列表、筛选与详情
http_call GET '/v1/public-links?page_size=10'
assert_status 200 "公共链接列表"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("publicLinks", [])))
PY
)"
[[ "$COUNT" == "3" ]] || fail "列表应返回 3 条，实际 ${COUNT}"
http_call GET '/v1/public-links?filter=kind%3D%22lottery%22'
assert_status 200 "按 kind 筛选"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("publicLinks", [])))
PY
)"
[[ "$COUNT" == "1" ]] || fail "kind=lottery 应返回 1 条，实际 ${COUNT}"
http_call GET "/v1/public-links/${LINK1}"
assert_status 200 "公共链接详情"
assert_field id "$LINK1" "详情 ID"
http_call GET "/v1/public-links/not-a-uuid"
assert_status 400 "非法链接 ID"
assert_reason INVALID_PUBLIC_LINK_ID "非法链接 ID"
http_call GET "/v1/public-links/01920000-0000-7000-8000-000000000099"
assert_status 404 "链接不存在"
assert_reason PUBLIC_LINK_NOT_FOUND "链接不存在"
pass "公共链接列表/筛选/详情/错误码正常"

# 7. 更新：可编辑字段更新、非法 JSON 校验
http_call PUT "/v1/public-links/${LINK1}" '{"title":"2027 抽签（更新）","share_desc":"新分享描述","share_image":"/static/share.png","config":"{\"schema_version\":2}"}'
assert_status 200 "更新公共链接"
assert_field title "2027 抽签（更新）" "更新后标题"
assert_field shareDesc 新分享描述 "更新后分享描述"
assert_field shareImage /static/share.png "更新后分享图"
assert_field authPolicy wechat_oauth "更新不改授权策略"
http_call PUT "/v1/public-links/${LINK1}" '{"title":"x","config":"["}'
assert_status 400 "更新非法 config"
assert_reason INVALID_PUBLIC_LINK_PARAMETER "更新非法 config"
pass "公共链接更新正常"

# 8. 停用 / 启用
http_call POST "/v1/public-links/${LINK1}/disable" '{}'
assert_status 200 "停用链接"
assert_field status disabled "停用后状态"
http_call GET "/v1/public-links/by-token/${TOKEN1}"
assert_status 400 "停用后解析"
assert_reason PUBLIC_LINK_DISABLED "停用后解析"
http_call POST "/v1/public-links/${LINK1}/disable" '{}'
assert_status 200 "重复停用幂等"
assert_field status disabled "重复停用状态"
http_call POST "/v1/public-links/${LINK1}/enable" '{}'
assert_status 200 "启用链接"
assert_field status active "启用后状态"
http_call GET "/v1/public-links/by-token/${TOKEN1}"
assert_status 200 "重新启用后解析"
pass "公共链接停用/启用正常"

# 9. 重新生成 token：旧 token 立即失效
http_call POST "/v1/public-links/${LINK1}/regenerate-token" '{}'
assert_status 200 "重新生成 token"
NEW_TOKEN="$(json_field token)"
[[ "$NEW_TOKEN" =~ ^[A-Za-z0-9]{16,}$ ]] || fail "新 token 格式非法: ${NEW_TOKEN}"
[[ "$NEW_TOKEN" != "$TOKEN1" ]] || fail "重新生成后 token 应不同"
http_call GET "/v1/public-links/by-token/${TOKEN1}"
assert_status 404 "旧 token 失效"
assert_reason PUBLIC_LINK_NOT_FOUND "旧 token 失效"
http_call GET "/v1/public-links/by-token/${NEW_TOKEN}"
assert_status 200 "新 token 可用"
assert_field id "$LINK1" "新 token 指向原链接"
# 其他链接 token 不受影响
http_call GET "/v1/public-links/by-token/${TOKEN3}"
assert_status 400 "其他链接 token 仍有效（有效期校验生效）"
assert_reason PUBLIC_LINK_EXPIRED "其他链接 token 仍有效"
pass "公共链接 token 重新生成与旧 token 失效正常"

# 10. 数据库结构、索引与落库校验
python3 - "$DB_FILE" <<'PY' || fail "数据库结构与数据校验失败"
import json, sqlite3, sys
con = sqlite3.connect(sys.argv[1])
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "public_links" in tables
index_sql = {r[0]: r[1] for r in con.execute("select name, sql from sqlite_master where type='index'")}
assert "uq_public_links_token" in index_sql and "UNIQUE" in index_sql["uq_public_links_token"].upper()
assert "idx_public_links_kind_status" in index_sql

rows = con.execute("select id, token, kind, title, auth_policy, status, start_at, end_at, share_desc, share_image, config, created_by_admin_id from public_links").fetchall()
assert len(rows) == 3, len(rows)
tokens = [r[1] for r in rows]
assert len(set(tokens)) == 3 and all(len(t) >= 16 for t in tokens)
lottery = next(r for r in rows if r[2] == "lottery")
assert lottery[4] == "wechat_oauth" and lottery[5] == "active"
assert lottery[3] == "2027 抽签（更新）"
assert lottery[8] == "新分享描述" and lottery[9] == "/static/share.png"
assert json.loads(lottery[10])["schema_version"] == 2
assert lottery[11] is not None
audio_rows = [r for r in rows if r[2] == "audio_review"]
assert len(audio_rows) == 2 and all(r[4] == "none" for r in audio_rows)
not_started = next(r for r in rows if r[3] == "未开始")
assert not_started[6] is not None
PY
pass "数据库表结构、索引与落库数据校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
