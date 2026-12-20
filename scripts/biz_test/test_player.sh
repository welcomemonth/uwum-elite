#!/usr/bin/env bash
# 选手档案（players）业务流程测试脚本
# 覆盖：创建建档（player_no 生成、证件号 HMAC 哈希）-> 证件号判重 ->
#       参数校验 -> 列表/详情 -> 更新（field mask、证件号更换）-> 重复档案合并 ->
#       鉴权与数据库落库校验（无明文证件号）。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18081}"
GRPC_PORT="${GRPC_PORT:-19081}"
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

# 1. 构建并启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
ID_CARD_HMAC_KEY="test-hmac-secret" WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!

for _ in $(seq 1 50); do
  if curl -s -o /dev/null "${BASE}/v1/players"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/players" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 登录与鉴权
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/players "" 0
assert_status 401 "未登录访问"
pass "管理员登录与未登录拦截正常"

# 3. 创建选手档案（含证件号；末尾小写 x 应归一化为大写哈希）
http_call POST /v1/players '{"player":{"name":"张小雨","id_type":"id_card","gender":"female","birth_date":"2015-05-01T00:00:00Z","nationality":"CN"},"id_card":"11010119900101123x"}'
assert_status 200 "创建选手甲"
P1_ID="$(json_field id)"
P1_NO="$(json_field playerNo)"
assert_field name 张小雨 "选手甲姓名"
assert_field idType id_card "选手甲证件类型"
assert_field gender female "选手甲性别"
assert_field nationality CN "选手甲国籍"
[[ "$P1_NO" =~ ^[A-Za-z0-9]{8}$ ]] || fail "player_no 应为 8 位字母数字，实际=${P1_NO}"
if python3 - "$BODY_FILE" <<'PY'
import json, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))
assert "idCardHash" not in data and "idCard" not in data
assert "11010119900101123" not in json.dumps(data, ensure_ascii=False)
PY
then :; else fail "响应不应包含证件号明文或哈希"; fi
pass "创建选手甲 ${P1_ID}（player_no=${P1_NO}，响应无证件号）"

# 4. 同证件号（大小写/空白归一化后一致）应 409
http_call POST /v1/players '{"player":{"name":"张小雨重复"},"id_card":" 11010119900101123X "}'
assert_status 409 "重复证件号建档"
assert_reason PLAYER_ID_CARD_EXISTS "重复证件号建档"
pass "重复证件号被拒绝 (409)"

# 5. 创建其他选手（护照 / 无证件）
http_call POST /v1/players '{"player":{"name":"李四","id_type":"passport"},"id_card":"E12345678"}'
assert_status 200 "创建选手乙（护照）"
P2_ID="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"王五"}}'
assert_status 200 "创建选手丙（无证件）"
P3_ID="$(json_field id)"
assert_field idType id_card "无证件默认证件类型"
pass "创建护照选手 ${P2_ID} 与无证件选手 ${P3_ID}"

# 6. 参数校验
http_call POST /v1/players '{"player":{"name":"  "}}'
assert_status 400 "空姓名"
assert_reason INVALID_PLAYER_PARAMETER "空姓名"
http_call POST /v1/players '{"player":{"name":"x","id_type":"license"}}'
assert_status 400 "非法证件类型"
assert_reason INVALID_PLAYER_PARAMETER "非法证件类型"
http_call POST /v1/players '{"player":{"name":"x","gender":"other"}}'
assert_status 400 "非法性别"
assert_reason INVALID_PLAYER_PARAMETER "非法性别"
pass "选手参数校验生效"

# 7. 详情与列表
http_call GET "/v1/players/${P1_ID}"
assert_status 200 "选手详情"
assert_field id "$P1_ID" "详情 id"
http_call GET "/v1/players/not-a-uuid"
assert_status 400 "非法选手 ID"
assert_reason INVALID_PLAYER_ID "非法选手 ID"
http_call GET "/v1/players/01920000-0000-7000-8000-000000000099"
assert_status 404 "不存在的选手"
assert_reason PLAYER_NOT_FOUND "不存在的选手"
http_call GET "/v1/players?page_size=10"
assert_status 200 "选手列表"
COUNT="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
print(len(json.load(open(sys.argv[1], encoding="utf-8")).get("players", [])))
PY
)"
[[ "$COUNT" == "3" ]] || fail "选手列表应返回 3 条，实际 ${COUNT}"
http_call GET "/v1/players?page_size=2"
assert_status 200 "选手列表分页"
COUNT2="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("nextPageToken"), "应有下一页 token"
print(len(d.get("players", [])))
PY
)" || fail "分页响应异常"
[[ "$COUNT2" == "2" ]] || fail "分页 page_size=2 应返回 2 条，实际 ${COUNT2}"
pass "选手详情/列表/分页/错误码正常"

# 8. 更新：field mask 局部更新、证件号不变时保留哈希、传新证件号重算
http_call PUT "/v1/players/${P1_ID}" '{"player":{"name":"张小雨改"},"update_mask":"name"}'
assert_status 200 "field mask 局部更新"
assert_field name 张小雨改 "局部更新姓名"
assert_field gender female "局部更新保留性别"
assert_field playerNo "$P1_NO" "更新不改 player_no"
http_call PUT "/v1/players/${P1_ID}" '{"player":{"name":"张小雨改","id_type":"id_card","nationality":"CN"},"id_card":"E99999999"}'
assert_status 200 "更新证件号"
assert_field name 张小雨改 "更新后姓名"
http_call PUT "/v1/players/${P2_ID}" '{"player":{"name":"李四","id_type":"passport"},"id_card":"E99999999"}'
assert_status 409 "更新为已存在证件号"
assert_reason PLAYER_ID_CARD_EXISTS "更新为已存在证件号"
pass "选手更新与证件号唯一性正常"

# 9. 合并重复档案
http_call POST "/v1/players/${P1_ID}/merge" "{\"target_player_id\":\"${P1_ID}\"}"
assert_status 400 "合并到自身"
assert_reason INVALID_PLAYER_MERGE "合并到自身"
http_call POST "/v1/players/${P1_ID}/merge" "{\"target_player_id\":\"${P2_ID}\"}"
assert_status 200 "合并到目标档案"
assert_field playerId "$P1_ID" "合并响应 player_id"
assert_field mergedInto "$P2_ID" "合并响应 merged_into"
http_call GET "/v1/players/${P1_ID}"
assert_status 200 "合并后查询源档案"
assert_field mergedInto "$P2_ID" "源档案 merged_into"
http_call POST "/v1/players/${P1_ID}/merge" "{\"target_player_id\":\"${P3_ID}\"}"
assert_status 409 "已合并档案再次合并"
assert_reason PLAYER_ALREADY_MERGED "已合并档案再次合并"
http_call POST "/v1/players/${P3_ID}/merge" "{\"target_player_id\":\"${P1_ID}\"}"
assert_status 400 "合并到已合并档案"
assert_reason INVALID_PLAYER_MERGE "合并到已合并档案"
http_call PUT "/v1/players/${P1_ID}" '{"player":{"name":"改已合并"}}'
assert_status 409 "编辑已合并档案"
assert_reason PLAYER_ALREADY_MERGED "编辑已合并档案"
pass "重复档案合并及限制正常"

# 10. 数据库结构、索引与脱敏落库校验
python3 - "$DB_FILE" <<'PY' || fail "数据库结构与脱敏校验失败"
import hashlib, hmac, json, sqlite3, sys
con = sqlite3.connect(sys.argv[1])
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "players" in tables, "players 表不存在"
indexes = {r[0] for r in con.execute("select name from sqlite_master where type='index'")}
for idx in ("uq_players_player_no", "uq_players_id_card_hash", "idx_players_merged_into"):
    assert idx in indexes, f"缺少索引 {idx}"

rows = con.execute("select id, player_no, name, id_card_hash, id_type, merged_into from players").fetchall()
assert len(rows) == 3, len(rows)
# 全表不允许出现证件号明文
dump = json.dumps(rows, ensure_ascii=False)
for plain in ("11010119900101123", "E99999999", "E12345678"):
    assert plain not in dump, f"数据库出现证件号明文 {plain}"

expected = hmac.new(b"test-hmac-secret", b"E99999999", hashlib.sha256).hexdigest()
p1 = next(r for r in rows if r[1] != "" and r[3] == expected)
assert p1[3] == expected and len(p1[3]) == 64
p2 = next(r for r in rows if r[2] == "李四")
assert p2[3] == hmac.new(b"test-hmac-secret", b"E12345678", hashlib.sha256).hexdigest()
merged = next(r for r in rows if r[2] == "张小雨改")
assert merged[5] == p2[0], "merged_into 未落库"
p3 = next(r for r in rows if r[2] == "王五")
assert p3[3] is None
assert len({r[1] for r in rows}) == 3
PY
pass "数据库表结构、索引、HMAC 哈希与无明文校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
