#!/usr/bin/env bash
# 赛事×选手机构归属（event_student_institutions）流程测试脚本
# 覆盖：后台指定 -> 唯一 active 冲突 -> 按 event+player 查询 / 列表筛选分页 ->
#       撤销留痕与禁止重复撤销 -> 换机构（先撤销再新建，历史保留） ->
#       机构/赛事/选手存在与状态校验 -> 鉴权（未登录 401、cs 403） ->
#       admin_logs 审计（前后值与原因）-> 数据库表结构/部分唯一索引/索引/落库数据。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18104}"
GRPC_PORT="${GRPC_PORT:-19104}"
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

login_jar() {
  local jar="$1" username="$2" password="$3"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    -b "$jar" -c "$jar" --data "{\"username\":\"${username}\",\"password\":\"${password}\"}" \
    "${BASE}/v1/admins/login")" || fail "登录请求失败 ${username}"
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
  if curl -s -o /dev/null "${BASE}/v1/admins/login"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/admins/login" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 管理员/客服登录
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "超级管理员登录"
ADMIN_ID="$(json_field id)"
http_call POST /v1/admins/create '{"admin":{"username":"cs01","password":"Init@12345","role":"cs","name":"客服小李"}}'
assert_status 200 "创建客服账号"
login_jar "$CS_JAR" cs01 "Init@12345"
assert_status 200 "客服登录"

# 3. 鉴权：未登录 401、客服 403
http_call GET /v1/institution-attributions "" 0
assert_status 401 "未登录访问归属列表"
assert_reason UNAUTHENTICATED "未登录访问归属列表"
EVENT_PATH_E1="/v1/events/01920000-0000-7000-8000-000000000001/players/01920000-0000-7000-8000-000000000011/institution-attribution"
http_call POST "$EVENT_PATH_E1" '{"institution_id":"01920000-0000-7000-8000-000000000021"}' 0
assert_status 401 "未登录指定归属"
assert_reason UNAUTHENTICATED "未登录指定归属"
jar_call "$CS_JAR" GET /v1/institution-attributions
assert_status 403 "客服查看归属列表"
assert_reason PERMISSION_DENIED "客服查看归属列表"
jar_call "$CS_JAR" POST "$EVENT_PATH_E1" '{"institution_id":"01920000-0000-7000-8000-000000000021"}'
assert_status 403 "客服指定归属"
assert_reason PERMISSION_DENIED "客服指定归属"
jar_call "$CS_JAR" POST /v1/institution-attributions/01920000-0000-7000-8000-000000000099/revoke '{"reason":"x"}'
assert_status 403 "客服撤销归属"
assert_reason PERMISSION_DENIED "客服撤销归属"
jar_call "$CS_JAR" PUT "$EVENT_PATH_E1" '{"institution_id":"01920000-0000-7000-8000-000000000021","reason":"x"}'
assert_status 403 "客服换机构"
assert_reason PERMISSION_DENIED "客服换机构"
pass "管理员登录、未登录 401 与客服 403 鉴权正常"

# 4. 准备基础数据：机构、赛事、选手
http_call POST /v1/institutions '{"name":"小天鹅舞蹈工作室","referral_code":"XTE-001"}'
assert_status 200 "创建机构一"
I1="$(json_field id)"
http_call POST /v1/institutions '{"name":"星辰艺术中心","referral_code":"STAR-002"}'
assert_status 200 "创建机构二"
I2="$(json_field id)"
http_call POST /v1/institutions '{"name":"待审核机构","referral_code":"PEND-003"}'
assert_status 200 "创建待审核机构三"
I3="$(json_field id)"
http_call POST /v1/institutions '{"name":"停用机构","referral_code":"DIS-004"}'
assert_status 200 "创建停用机构四"
I4="$(json_field id)"
http_call POST "/v1/institutions/${I1}/status" '{"status":"active"}'
assert_status 200 "机构一审核通过"
http_call POST "/v1/institutions/${I2}/status" '{"status":"active"}'
assert_status 200 "机构二审核通过"
http_call POST "/v1/institutions/${I4}/status" '{"status":"disabled"}'
assert_status 200 "机构四停用"

SEASON_ID="01920000-0000-7000-8000-00000000aaaa"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 机构归属测试赛（一）\",\"level\":\"grade_a\"}}"
assert_status 200 "创建赛事一"
E1="$(json_field id)"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 机构归属测试赛（二）\",\"level\":\"super\"}}"
assert_status 200 "创建赛事二"
E2="$(json_field id)"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"已下架赛事\",\"level\":\"grade_a\"}}"
assert_status 200 "创建赛事三"
E3="$(json_field id)"
http_call POST "/v1/events/${E3}/publish" '{}'
assert_status 200 "发布赛事三"
http_call POST "/v1/events/${E3}/offline" '{}'
assert_status 200 "下架赛事三"

http_call POST /v1/players '{"player":{"name":"选手甲","id_type":"id_card","gender":"male"},"id_card":"11010120140101123x"}'
assert_status 200 "创建选手甲"
P1="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"选手乙","id_type":"id_card"},"id_card":"110101201402021234"}'
assert_status 200 "创建选手乙"
P2="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"待合并选手","id_type":"passport"},"id_card":"E99999999"}'
assert_status 200 "创建待合并选手"
P3="$(json_field id)"
http_call POST "/v1/players/${P3}/merge" "{\"target_player_id\":\"${P1}\"}"
assert_status 200 "合并选手档案"
pass "基础数据准备完成"

# 5. 后台指定归属与校验
U_MISSING="01920000-0000-7000-8000-000000009999"
http_call POST "/v1/events/${E1}/players/${P1}/institution-attribution" "{\"institution_id\":\"${U_MISSING}\"}"
assert_status 404 "不存在的机构"
assert_reason INSTITUTION_NOT_FOUND "不存在的机构"
http_call POST "/v1/events/${E1}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I3}\"}"
assert_status 400 "待审核机构不可归属"
assert_reason INSTITUTION_NOT_ACTIVE "待审核机构不可归属"
http_call POST "/v1/events/${E1}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I4}\"}"
assert_status 400 "停用机构不可归属"
assert_reason INSTITUTION_NOT_ACTIVE "停用机构不可归属"
http_call POST "/v1/events/${E3}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I1}\"}"
assert_status 400 "已下架赛事不可归属"
assert_reason ATTRIBUTION_EVENT_NOT_AVAILABLE "已下架赛事不可归属"
http_call POST "/v1/events/${E1}/players/not-a-uuid/institution-attribution" "{\"institution_id\":\"${I1}\"}"
assert_status 400 "非法选手 ID"
assert_reason INVALID_PLAYER_ID "非法选手 ID"
http_call POST "/v1/events/${U_MISSING}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I1}\"}"
assert_status 404 "赛事不存在"
assert_reason EVENT_NOT_FOUND "赛事不存在"
http_call POST "/v1/events/${E1}/players/${U_MISSING}/institution-attribution" "{\"institution_id\":\"${I1}\"}"
assert_status 404 "选手不存在"
assert_reason PLAYER_NOT_FOUND "选手不存在"
http_call POST "/v1/events/${E1}/players/${P3}/institution-attribution" "{\"institution_id\":\"${I1}\"}"
assert_status 400 "已合并选手不可归属"
assert_reason ATTRIBUTION_PLAYER_MERGED "已合并选手不可归属"

http_call POST "/v1/events/${E1}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I1}\"}"
assert_status 200 "后台指定归属"
A1="$(json_field id)"
python3 - "$BODY_FILE" "$E1" "$P1" "$I1" "$ADMIN_ID" <<'PY' || fail "指定归属响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id"), d
assert d.get("eventId") == sys.argv[2], d
assert d.get("playerId") == sys.argv[3], d
assert d.get("institutionId") == sys.argv[4], d
assert d.get("source") == "admin", d
assert d.get("status") == "active", d
assert d.get("createdByAdminId") == sys.argv[5], d
assert d.get("claimId") in (None, ""), d
assert d.get("createdByUserId") in (None, ""), d
assert d.get("revokedAt") in (None, ""), d
assert d.get("createdAt") and d.get("updatedAt"), d
PY

# active 唯一冲突
http_call POST "/v1/events/${E1}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I2}\"}"
assert_status 409 "同一赛事选手重复指定 active"
assert_reason ATTRIBUTION_ALREADY_ACTIVE "同一赛事选手重复指定 active"
pass "后台指定校验与 active 唯一冲突正常"

# 6. 查询当前归属与跨赛事归属
http_call GET "/v1/events/${E1}/players/${P1}/institution-attribution"
assert_status 200 "按 event+player 查询 active 归属"
assert_field id "$A1" "当前归属 ID"
http_call GET "/v1/events/${E1}/players/${P2}/institution-attribution"
assert_status 404 "无 active 归属"
assert_reason ATTRIBUTION_NOT_FOUND "无 active 归属"
http_call GET "/v1/institution-attributions/${A1}"
assert_status 200 "按 ID 查询归属"
assert_field institutionId "$I1" "归属机构"
http_call GET /v1/institution-attributions/not-a-uuid
assert_status 400 "非法归属 ID"
assert_reason INVALID_ATTRIBUTION_ID "非法归属 ID"
http_call GET "/v1/institution-attributions/${U_MISSING}"
assert_status 404 "归属不存在"
assert_reason ATTRIBUTION_NOT_FOUND "归属不存在"

# 不同赛事同一选手可归属不同机构；同赛事不同选手独立
http_call POST "/v1/events/${E2}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I2}\"}"
assert_status 200 "跨赛事指定归属"
A2="$(json_field id)"
http_call POST "/v1/events/${E1}/players/${P2}/institution-attribution" "{\"institution_id\":\"${I2}\"}"
assert_status 200 "同赛事不同选手指定归属"
A3="$(json_field id)"
pass "按 event+player 查询与跨赛事归属正常"

# 7. 列表过滤、排序与分页
http_call GET '/v1/institution-attributions?page_size=10'
assert_status 200 "归属列表"
python3 - "$BODY_FILE" "$A1" "$A2" "$A3" <<'PY' || fail "归属列表响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("attributions") or []
assert len(items) == 3, items
assert {x["id"] for x in items} == {sys.argv[2], sys.argv[3], sys.argv[4]}, items
assert not d.get("nextPageToken"), d
PY
http_call GET "/v1/institution-attributions?filter=event_id%3D%22${E1}%22"
assert_status 200 "按赛事过滤"
python3 - "$BODY_FILE" "$A1" "$A3" <<'PY' || fail "按赛事过滤异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("attributions") or []
assert {x["id"] for x in items} == {sys.argv[2], sys.argv[3]}, items
PY
http_call GET "/v1/institution-attributions?filter=institution_id%3D%22${I2}%22"
assert_status 200 "按机构过滤"
python3 - "$BODY_FILE" "$A2" "$A3" <<'PY' || fail "按机构过滤异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("attributions") or []
assert {x["id"] for x in items} == {sys.argv[2], sys.argv[3]}, items
PY
http_call GET "/v1/institution-attributions?filter=player_id%3D%22${P1}%22"
assert_status 200 "按选手过滤"
python3 - "$BODY_FILE" "$A1" "$A2" <<'PY' || fail "按选手过滤异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("attributions") or []
assert {x["id"] for x in items} == {sys.argv[2], sys.argv[3]}, items
PY
http_call GET '/v1/institution-attributions?page_size=2&order_by=created_at%20asc'
assert_status 200 "分页第一页"
NEXT_TOKEN="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("attributions") or []
assert len(items) == 2, items
print(d.get("nextPageToken") or "")
PY
)"
if [[ -z "$NEXT_TOKEN" ]]; then
  fail "分页第一页缺少 nextPageToken"
fi
http_call GET "/v1/institution-attributions?page_size=2&order_by=created_at%20asc&page_token=${NEXT_TOKEN}"
assert_status 200 "分页第二页"
python3 - "$BODY_FILE" <<'PY' || fail "分页第二页异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("attributions") or []
assert len(items) == 1, items
assert not d.get("nextPageToken"), d
PY
pass "归属列表过滤、排序与分页正常"

# 8. 撤销归属（留痕、仅 active 可撤销）
http_call POST "/v1/institution-attributions/${A2}/revoke" '{"reason":"  信息有误  "}'
assert_status 200 "撤销归属"
python3 - "$BODY_FILE" "$A2" "$E2" "$P1" "$I2" <<'PY' || fail "撤销归属响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id") == sys.argv[2], d
assert d.get("eventId") == sys.argv[3] and d.get("playerId") == sys.argv[4], d
assert d.get("institutionId") == sys.argv[5], d
assert d.get("status") == "revoked", d
assert d.get("revokedAt"), d
assert d.get("revokeReason") == "信息有误", d
PY
http_call POST "/v1/institution-attributions/${A2}/revoke" '{"reason":"重复撤销"}'
assert_status 409 "重复撤销"
assert_reason ATTRIBUTION_ALREADY_REVOKED "重复撤销"
http_call POST "/v1/institution-attributions/not-a-uuid/revoke" '{"reason":"x"}'
assert_status 400 "非法归属 ID 撤销"
assert_reason INVALID_ATTRIBUTION_ID "非法归属 ID 撤销"
http_call POST "/v1/institution-attributions/${U_MISSING}/revoke" '{"reason":"x"}'
assert_status 404 "撤销不存在归属"
assert_reason ATTRIBUTION_NOT_FOUND "撤销不存在归属"
http_call GET "/v1/events/${E2}/players/${P1}/institution-attribution"
assert_status 404 "撤销后无 active 归属"
assert_reason ATTRIBUTION_NOT_FOUND "撤销后无 active 归属"
# 同一赛事选手重新指定另一个机构
http_call POST "/v1/events/${E2}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I1}\"}"
assert_status 200 "撤销后重新指定归属"
A4="$(json_field id)"
pass "撤销留痕、重复撤销与重新指定正常"

# 9. 换机构（事务内先撤销再新建，历史保留）
http_call PUT "/v1/events/${E1}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I2}\",\"reason\":\"家长申请换机构\"}"
assert_status 200 "换机构"
A5="$(json_field id)"
python3 - "$BODY_FILE" "$E1" "$P1" "$I2" "$ADMIN_ID" <<'PY' || fail "换机构响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id") and d.get("id") not in ("",), d
assert d.get("eventId") == sys.argv[2] and d.get("playerId") == sys.argv[3], d
assert d.get("institutionId") == sys.argv[4], d
assert d.get("source") == "admin" and d.get("status") == "active", d
assert d.get("createdByAdminId") == sys.argv[5], d
PY
if [[ "$A5" == "$A1" ]]; then
  fail "换机构应生成新归属记录"
fi
http_call GET "/v1/events/${E1}/players/${P1}/institution-attribution"
assert_status 200 "换机构后当前 active 归属"
assert_field id "$A5" "换机构后 active 归属 ID"
assert_field institutionId "$I2" "换机构后 active 机构"
http_call GET "/v1/institution-attributions/${A1}"
assert_status 200 "换机构后旧归属仍保留"
assert_field status revoked "旧归属状态 revoked"
assert_field revokeReason 家长申请换机构 "旧归属撤销原因"
assert_field institutionId "$I1" "旧归属机构保持原值（历史不改写）"
http_call GET "/v1/institution-attributions?filter=event_id%3D%22${E1}%22%20AND%20player_id%3D%22${P1}%22&order_by=created_at%20asc"
assert_status 200 "历史归属列表"
python3 - "$BODY_FILE" "$A1" "$A5" "$I1" "$I2" <<'PY' || fail "历史归属列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("attributions") or []
assert len(items) == 2, items
by_id = {x["id"]: x for x in items}
old, new = by_id[sys.argv[2]], by_id[sys.argv[3]]
assert old["status"] == "revoked" and old["institutionId"] == sys.argv[4], old
assert old.get("revokedAt") and old.get("revokeReason") == "家长申请换机构", old
assert new["status"] == "active" and new["institutionId"] == sys.argv[5], new
PY

http_call PUT "/v1/events/${E1}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I2}\",\"reason\":\"同机构\"}"
assert_status 400 "换机构目标与当前相同"
assert_reason ATTRIBUTION_SAME_INSTITUTION "换机构目标与当前相同"
http_call PUT "/v1/events/${E1}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I3}\",\"reason\":\"停用机构\"}"
assert_status 400 "换机构到非 active 机构"
assert_reason INSTITUTION_NOT_ACTIVE "换机构到非 active 机构"
http_call PUT "/v1/events/${E2}/players/${P2}/institution-attribution" "{\"institution_id\":\"${I1}\",\"reason\":\"无归属\"}"
assert_status 404 "无 active 归属时换机构"
assert_reason ATTRIBUTION_NOT_FOUND "无 active 归属时换机构"
http_call PUT "/v1/events/${E3}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I1}\",\"reason\":\"已下架\"}"
assert_status 400 "已下架赛事不可换机构"
assert_reason ATTRIBUTION_EVENT_NOT_AVAILABLE "已下架赛事不可换机构"
pass "换机构事务、历史保留与校验正常"

# 10. 审计日志（admin_logs）
http_call GET "/v1/admin-logs?action=admin.institution_attribution.assign&target_id=${A1}"
assert_status 200 "查询指定归属审计"
python3 - "$BODY_FILE" "$A1" "$ADMIN_ID" "$I1" <<'PY' || fail "指定归属审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
log = logs[0]
assert log.get("action") == "admin.institution_attribution.assign", log
assert log.get("targetType") == "event_student_institution" and log.get("targetId") == sys.argv[2], log
assert log.get("adminId") == sys.argv[3] and log.get("adminName") == "admin", log
d = json.loads(log.get("detail") or "{}")
assert d.get("before") is None, d
assert d.get("after", {}).get("institution_id") == sys.argv[4], d
assert d.get("after", {}).get("source") == "admin" and d.get("after", {}).get("status") == "active", d
PY
http_call GET "/v1/admin-logs?action=admin.institution_attribution.revoke&target_id=${A2}"
assert_status 200 "查询撤销归属审计"
python3 - "$BODY_FILE" "$A2" "$ADMIN_ID" <<'PY' || fail "撤销归属审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
log = logs[0]
assert log.get("action") == "admin.institution_attribution.revoke", log
assert log.get("targetType") == "event_student_institution" and log.get("targetId") == sys.argv[2], log
assert log.get("adminId") == sys.argv[3], log
d = json.loads(log.get("detail") or "{}")
assert d.get("reason") == "信息有误", d
assert d.get("before", {}).get("status") == "active", d
assert d.get("after", {}).get("status") == "revoked", d
assert d.get("after", {}).get("revoke_reason") == "信息有误", d
PY
http_call GET "/v1/admin-logs?action=admin.institution_attribution.change&target_id=${A5}"
assert_status 200 "查询换机构审计"
python3 - "$BODY_FILE" "$A5" "$A1" "$ADMIN_ID" "$I1" "$I2" <<'PY' || fail "换机构审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
log = logs[0]
assert log.get("action") == "admin.institution_attribution.change", log
assert log.get("targetType") == "event_student_institution" and log.get("targetId") == sys.argv[2], log
assert log.get("adminId") == sys.argv[4], log
d = json.loads(log.get("detail") or "{}")
assert d.get("reason") == "家长申请换机构", d
assert d.get("revoked_attribution_id") == sys.argv[3], d
assert d.get("before", {}).get("institution_id") == sys.argv[5], d
assert d.get("after", {}).get("institution_id") == sys.argv[6], d
assert d.get("after", {}).get("status") == "active", d
PY
pass "admin_logs 审计日志（指定/撤销/换机构及前后值与原因）正常"

# 11. 数据库结构、部分唯一索引、落库数据校验
python3 - "$DB_FILE" "$ADMIN_ID" "$E1" "$E2" "$P1" "$P2" "$I1" "$I2" "$A1" "$A2" "$A3" "$A4" "$A5" <<'PY' || fail "数据库结构与数据校验失败"
import json, sqlite3, sys
(db, admin_id, e1, e2, p1, p2, i1, i2, a1, a2, a3, a4, a5) = sys.argv[1:14]
con = sqlite3.connect(db)

tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "event_student_institutions" in tables, tables

cols = [c[1] for c in con.execute('pragma table_info("event_student_institutions")')]
for c in ("id", "event_id", "player_id", "institution_id", "source", "claim_id", "status",
          "created_by_user_id", "created_by_admin_id", "revoked_at", "revoke_reason",
          "created_at", "updated_at"):
    assert c in cols, cols

idx = {r[0]: (r[1] or "") for r in con.execute("select name, sql from sqlite_master where type='index'")}
uq = idx.get("uq_event_student_institution_active", "")
assert "UNIQUE" in uq.upper() and "WHERE" in uq.upper() and "STATUS = 'ACTIVE'" in uq.upper(), uq
assert "EVENT_ID" in uq.upper() and "PLAYER_ID" in uq.upper(), uq
inst_idx = idx.get("idx_event_student_institutions_institution_event", "")
assert "INSTITUTION_ID" in inst_idx.upper() and "EVENT_ID" in inst_idx.upper(), inst_idx
assert "idx_event_student_institutions_player" in idx, idx.keys()

rows = {r[0]: r for r in con.execute(
    "select id, event_id, player_id, institution_id, source, status, created_by_admin_id, revoked_at, revoke_reason from event_student_institutions")}
assert set(rows) == {a1, a2, a3, a4, a5}, (set(rows), {a1, a2, a3, a4, a5})

r1 = rows[a1]
assert r1[1] == e1 and r1[2] == p1 and r1[3] == i1 and r1[4] == "admin" and r1[5] == "revoked", r1
assert r1[6] == admin_id and r1[7] is not None and r1[8] == "家长申请换机构", r1
r2 = rows[a2]
assert r2[1] == e2 and r2[2] == p1 and r2[3] == i2 and r2[5] == "revoked", r2
assert r2[7] is not None and r2[8] == "信息有误", r2
r4 = rows[a4]
assert r4[1] == e2 and r4[2] == p1 and r4[3] == i1 and r4[5] == "active", r4
r5 = rows[a5]
assert r5[1] == e1 and r5[2] == p1 and r5[3] == i2 and r5[5] == "active", r5
assert r5[6] == admin_id and r5[7] is None and r5[8] is None, r5

# 每个 event+player 最多一条 active
active_counts = con.execute(
    "select event_id, player_id, count(*) from event_student_institutions where status='active' group by event_id, player_id having count(*) > 1").fetchall()
assert not active_counts, active_counts

# 数据库层部分唯一约束真实生效
def expect_integrity_error(sql, params=()):
    try:
        con.execute(sql, params)
        con.commit()
    except sqlite3.IntegrityError:
        con.rollback()
        return
    raise AssertionError("期望数据库约束拒绝: " + sql)

NOW = "2026-01-01 00:00:00"
INS = ("insert into event_student_institutions "
       "(id, event_id, player_id, institution_id, source, status, created_at, updated_at) "
       "values (?, ?, ?, ?, ?, ?, ?, ?)")
expect_integrity_error(
    INS,
    ("01920000-0000-7000-8000-00000000bb01", e1, p1, i1, "admin", "active", NOW, NOW))
# 已撤销归属同 event+player 不参与唯一约束，允许插入
con.execute(
    INS,
    ("01920000-0000-7000-8000-00000000bb02", e1, p1, i1, "admin", "revoked", NOW, NOW))
con.commit()
# 非法 source/status 被 CHECK 约束拒绝
expect_integrity_error(
    INS,
    ("01920000-0000-7000-8000-00000000bb03", e2, p2, i1, "bogus", "active", NOW, NOW))
expect_integrity_error(
    INS,
    ("01920000-0000-7000-8000-00000000bb04", e2, p2, i1, "admin", "unknown", NOW, NOW))

# admin_logs 落库校验
log_rows = con.execute(
    "select admin_id, action, target_type, target_id, detail from admin_logs where target_type = 'event_student_institution'").fetchall()
assert len(log_rows) >= 4, log_rows
actions = {r[1] for r in log_rows}
for want in ("admin.institution_attribution.assign", "admin.institution_attribution.revoke", "admin.institution_attribution.change"):
    assert want in actions, actions
for admin, action, target_type, target_id, detail in log_rows:
    assert admin == admin_id, (admin, admin_id)
    assert target_type == "event_student_institution", (action, target_type)
    d = json.loads(detail)
    assert "before" in d and "after" in d, d
PY
pass "数据库表结构、部分唯一索引、CHECK 约束、落库数据与审计日志校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
