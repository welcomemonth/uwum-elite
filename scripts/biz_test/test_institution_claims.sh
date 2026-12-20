#!/usr/bin/env bash
# 机构申请学生与审核（institution_student_claims）流程测试脚本
# 覆盖：机构端申请（证件号标准化+HMAC 匹配、姓名不匹配、未建档、pending 唯一） ->
#       机构端列表/详情/取消（仅 pending、机构隔离） -> 后台列表/驳回/通过 ->
#       审批通过同事务写入 claim_approved 归属、同机构幂等、其他机构归属冲突与撤销后通过 ->
#       鉴权（未登录 401、客服 403、pending 机构禁止业务、跨机构隔离） ->
#       admin_logs 审计 -> 数据库表结构/部分唯一索引/三个索引/CHECK/事务回滚落库校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18105}"
GRPC_PORT="${GRPC_PORT:-19105}"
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

login_jar() {
  local jar="$1" username="$2" password="$3"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    -b "$jar" -c "$jar" --data "{\"username\":\"${username}\",\"password\":\"${password}\"}" \
    "${BASE}/v1/admins/login")" || fail "登录请求失败 ${username}"
}

inst_login() {
  local phone="$1" password="$2"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    --data "{\"login_phone\":\"${phone}\",\"password\":\"${password}\"}" \
    "${BASE}/v1/institution/auth/login")" || fail "机构登录请求失败 ${phone}"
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

# 2. 管理员/客服初始化
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "超级管理员登录"
ADMIN_ID="$(json_field id)"
http_call POST /v1/admins/create '{"admin":{"username":"cs05","password":"Init@12345","role":"cs","name":"客服小陈"}}'
assert_status 200 "创建客服账号"
login_jar "$CS_JAR" cs05 "Init@12345"
assert_status 200 "客服登录"

# 3. 鉴权：未登录 401、客服后台接口 403、机构端仅接受机构 Bearer
http_call GET /v1/institution/claims "" 0
assert_status 401 "未登录访问机构认领列表"
assert_reason UNAUTHENTICATED "未登录访问机构认领列表"
http_call POST /v1/institution/claims '{"event_id":"01920000-0000-7000-8000-000000000001","player_name":"x","id_card":"y"}' 0
assert_status 401 "未登录提交认领申请"
assert_reason UNAUTHENTICATED "未登录提交认领申请"
http_call GET /v1/institution-claims "" 0
assert_status 401 "未登录访问后台认领列表"
assert_reason UNAUTHENTICATED "未登录访问后台认领列表"
jar_call "$CS_JAR" GET /v1/institution-claims
assert_status 403 "客服查询后台认领列表"
assert_reason PERMISSION_DENIED "客服查询后台认领列表"
jar_call "$CS_JAR" GET /v1/institution-claims/01920000-0000-7000-8000-000000000001
assert_status 403 "客服查询后台认领详情"
assert_reason PERMISSION_DENIED "客服查询后台认领详情"
jar_call "$CS_JAR" POST /v1/institution-claims/01920000-0000-7000-8000-000000000001/approve '{}'
assert_status 403 "客服审核通过认领"
assert_reason PERMISSION_DENIED "客服审核通过认领"
jar_call "$CS_JAR" POST /v1/institution-claims/01920000-0000-7000-8000-000000000001/reject '{"reject_reason":"x"}'
assert_status 403 "客服驳回认领"
assert_reason PERMISSION_DENIED "客服驳回认领"
pass "未登录 401 与客服 403 鉴权正常"

# 4. 基础数据：机构、账号、赛事、选手
http_call POST /v1/institutions '{"name":"认领测试机构甲","referral_code":"CLAIM-A1"}'
assert_status 200 "创建机构甲"
I1="$(json_field id)"
http_call POST /v1/institutions '{"name":"认领测试机构乙","referral_code":"CLAIM-B1"}'
assert_status 200 "创建机构乙"
I2="$(json_field id)"
http_call POST /v1/institutions '{"name":"认领待审核机构","referral_code":"CLAIM-P1"}'
assert_status 200 "创建待审核机构"
IP="$(json_field id)"
http_call POST "/v1/institutions/${I1}/status" '{"status":"active"}'
assert_status 200 "审核通过机构甲"
http_call POST "/v1/institutions/${I2}/status" '{"status":"active"}'
assert_status 200 "审核通过机构乙"

http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${I1}\",\"login_phone\":\"13800138011\",\"password\":\"Init@12345\",\"display_name\":\"甲操作员\"}}"
assert_status 200 "创建机构甲账号"
ACC1="$(json_field id)"
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${I2}\",\"login_phone\":\"13800138012\",\"password\":\"Init@12345\",\"display_name\":\"乙操作员\"}}"
assert_status 200 "创建机构乙账号"
ACC2="$(json_field id)"
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${IP}\",\"login_phone\":\"13800138013\",\"password\":\"Init@12345\",\"display_name\":\"待审操作员\"}}"
assert_status 200 "创建待审核机构账号"
ACCP="$(json_field id)"

inst_login "13800138011" "Init@12345"
assert_status 200 "机构甲登录"
TOKEN1="$(json_field token)"
inst_login "13800138012" "Init@12345"
assert_status 200 "机构乙登录"
TOKEN2="$(json_field token)"
inst_login "13800138013" "Init@12345"
assert_status 200 "待审核机构登录"
PENDING_TOKEN="$(json_field token)"

SEASON_ID="01920000-0000-7000-8000-00000000aaaa"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 机构认领测试赛\",\"level\":\"grade_a\"}}"
assert_status 200 "创建赛事"
E1="$(json_field id)"
http_call POST "/v1/events/${E1}/publish" '{}'
assert_status 200 "发布赛事"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"已下架认领测试赛\",\"level\":\"grade_a\"}}"
assert_status 200 "创建下架测试赛事"
EOFF="$(json_field id)"
http_call POST "/v1/events/${EOFF}/publish" '{}'
assert_status 200 "发布下架测试赛事"
http_call POST "/v1/events/${EOFF}/offline" '{}'
assert_status 200 "下架测试赛事"

http_call POST /v1/players '{"player":{"name":"张小雨","id_type":"id_card","gender":"male"},"id_card":"11010120140101123x"}'
assert_status 200 "创建选手张小雨"
P1="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"李明","id_type":"id_card"},"id_card":"110101201402021234"}'
assert_status 200 "创建选手李明"
P2="$(json_field id)"
# 认领规则：仅已结束赛事可申请；将 E1 标记为 finished（EOFF 保持 offline）
python3 - "$DB_FILE" "$E1" <<'SQL_UPDATE'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1], timeout=5)
con.execute("update events set status='finished' where id=?", (sys.argv[2],))
con.commit()
con.close()
SQL_UPDATE
pass "基础数据准备完成"

# 5. 机构端申请：匹配、校验与唯一约束
bearer_call GET /v1/institution/claimable-events "$TOKEN1"
assert_status 200 "查询可认领赛事"
python3 - "$BODY_FILE" "$E1" "$EOFF" <<'CHECK_EVENTS'
import json, sys
events = json.load(open(sys.argv[1], encoding="utf-8")).get("events") or []
ids = {e.get("id") for e in events}
assert sys.argv[2] in ids, events
assert sys.argv[3] not in ids, events
assert any(e.get("id") == sys.argv[2] and e.get("name") for e in events), events
CHECK_EVENTS
APPLY_BODY="{\"event_id\":\"${E1}\",\"player_name\":\" 张小雨 \",\"id_card\":\"11010120140101123X\",\"id_type\":\"id_card\"}"
bearer_call POST /v1/institution/claims "$TOKEN1" "$APPLY_BODY"
assert_status 200 "机构申请学生成功"
C1="$(json_field id)"
python3 - "$BODY_FILE" "$I1" "$E1" "$P1" "$ACC1" <<'PY' || fail "申请响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id"), d
assert d.get("institutionId") == sys.argv[2], d
assert d.get("eventId") == sys.argv[3], d
assert d.get("playerId") == sys.argv[4], d
assert d.get("nameSnapshot") == "张小雨", d
assert d.get("status") == "pending", d
assert d.get("appliedByAccountId") == sys.argv[5], d
assert d.get("reviewedByAdminId") in (None, ""), d
assert d.get("reviewedAt") in (None, ""), d
assert d.get("rejectReason") in (None, ""), d
assert d.get("createdAt") and d.get("updatedAt"), d
PY

# 重复 pending 申请
bearer_call POST /v1/institution/claims "$TOKEN1" "$APPLY_BODY"
assert_status 409 "重复 pending 申请"
assert_reason INSTITUTION_CLAIM_ALREADY_PENDING "重复 pending 申请"

# 姓名不匹配
bearer_call POST /v1/institution/claims "$TOKEN1" "{\"event_id\":\"${E1}\",\"player_name\":\"张小雨改\",\"id_card\":\"11010120140101123x\",\"id_type\":\"id_card\"}"
assert_status 400 "姓名与证件号不匹配"
assert_reason INSTITUTION_CLAIM_PLAYER_NAME_MISMATCH "姓名与证件号不匹配"

# 未建档
bearer_call POST /v1/institution/claims "$TOKEN1" "{\"event_id\":\"${E1}\",\"player_name\":\"未建档\",\"id_card\":\"110101201499991234\",\"id_type\":\"id_card\"}"
assert_status 404 "未建档选手"
assert_reason INSTITUTION_CLAIM_PLAYER_NOT_REGISTERED "未建档选手"

# 已下架赛事
bearer_call POST /v1/institution/claims "$TOKEN1" "{\"event_id\":\"${EOFF}\",\"player_name\":\"张小雨\",\"id_card\":\"11010120140101123x\",\"id_type\":\"id_card\"}"
assert_status 400 "已下架赛事不可申请"
assert_reason INSTITUTION_CLAIM_EVENT_NOT_AVAILABLE "已下架赛事不可申请"

# 参数校验与赛事不存在
bearer_call POST /v1/institution/claims "$TOKEN1" "{\"event_id\":\"${E1}\",\"player_name\":\"\",\"id_card\":\"11010120140101123x\"}"
assert_status 400 "空姓名"
assert_reason INVALID_INSTITUTION_CLAIM_PARAMETER "空姓名"
bearer_call POST /v1/institution/claims "$TOKEN1" "{\"event_id\":\"${E1}\",\"player_name\":\"张小雨\",\"id_card\":\"11010120140101123x\",\"id_type\":\"bogus\"}"
assert_status 400 "非法证件类型"
assert_reason INVALID_INSTITUTION_CLAIM_PARAMETER "非法证件类型"
bearer_call POST /v1/institution/claims "$TOKEN1" '{"event_id":"01920000-0000-7000-8000-000000009999","player_name":"张小雨","id_card":"11010120140101123x"}'
assert_status 404 "赛事不存在"
assert_reason EVENT_NOT_FOUND "赛事不存在"

# pending 机构禁止发起认领；机构 Bearer 与管理端 token 隔离
bearer_call POST /v1/institution/claims "$PENDING_TOKEN" "$APPLY_BODY"
assert_status 400 "待审核机构不可申请"
assert_reason INSTITUTION_NOT_ACTIVE "待审核机构不可申请"
ADMIN_TOKEN="$(python3 - "$JAR" <<'PY'
import sys
for line in open(sys.argv[1], encoding="utf-8"):
    if "\taccess_token\t" in line:
        print(line.strip().split("\t")[-1])
PY
)"
bearer_call GET /v1/institution/claims "$ADMIN_TOKEN"
assert_status 401 "管理员 Bearer 访问机构认领接口"
bearer_call GET /v1/institution-claims "$TOKEN1"
assert_status 401 "机构 Bearer 访问后台认领接口"
pass "申请匹配、姓名/建档/赛事/参数校验、pending 唯一与机构状态拦截正常"

# 6. 机构端列表/详情/分页与机构隔离
bearer_call POST /v1/institution/claims "$TOKEN1" "{\"event_id\":\"${E1}\",\"player_name\":\"李明\",\"id_card\":\"110101201402021234\",\"id_type\":\"id_card\"}"
assert_status 200 "机构甲申请第二名学生"
C2="$(json_field id)"
bearer_call POST /v1/institution/claims "$TOKEN2" "{\"event_id\":\"${E1}\",\"player_name\":\"张小雨\",\"id_card\":\"11010120140101123x\",\"id_type\":\"id_card\"}"
assert_status 200 "机构乙申请同一学生（pending 按机构唯一）"
C3="$(json_field id)"

bearer_call GET /v1/institution/claims "$TOKEN1"
assert_status 200 "机构甲认领列表"
python3 - "$BODY_FILE" "$C1" "$C2" "$C3" <<'PY' || fail "机构认领列表隔离异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("claims") or []
ids = {x["id"] for x in items}
assert ids == {sys.argv[2], sys.argv[3]}, (ids, sys.argv[2:4])
assert sys.argv[4] not in ids, ids
for x in items:
    assert x["status"] == "pending", x
PY
bearer_call GET "/v1/institution/claims?status=pending&event_id=${E1}" "$TOKEN1"
assert_status 200 "机构认领列表按状态与赛事过滤"
python3 - "$BODY_FILE" "$C1" "$C2" <<'PY' || fail "机构列表过滤异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("claims") or []
assert {x["id"] for x in items} == {sys.argv[2], sys.argv[3]}, items
PY
bearer_call GET "/v1/institution/claims?page_size=1" "$TOKEN1"
assert_status 200 "机构认领列表分页第一页"
NEXT_TOKEN="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("claims") or []
assert len(items) == 1, items
print(d.get("nextPageToken") or "")
PY
)"
if [[ -z "$NEXT_TOKEN" ]]; then
  fail "机构认领分页第一页缺少 nextPageToken"
fi
bearer_call GET "/v1/institution/claims?page_size=1&page_token=${NEXT_TOKEN}" "$TOKEN1"
assert_status 200 "机构认领列表分页第二页"
python3 - "$BODY_FILE" <<'PY' || fail "机构认领分页第二页异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("claims") or []
assert len(items) == 1, items
assert not d.get("nextPageToken"), d
PY
bearer_call GET "/v1/institution/claims/${C1}" "$TOKEN1"
assert_status 200 "机构查询本机构申请详情"
assert_field id "$C1" "机构申请详情 ID"
bearer_call GET "/v1/institution/claims/${C1}" "$TOKEN2"
assert_status 404 "跨机构查询申请详情"
assert_reason INSTITUTION_CLAIM_NOT_FOUND "跨机构查询申请详情"
bearer_call GET "/v1/institution/claims/not-a-uuid" "$TOKEN1"
assert_status 400 "非法认领申请 ID"
assert_reason INVALID_INSTITUTION_CLAIM_ID "非法认领申请 ID"
bearer_call GET "/v1/institution/claims/01920000-0000-7000-8000-000000009999" "$TOKEN1"
assert_status 404 "认领申请不存在"
assert_reason INSTITUTION_CLAIM_NOT_FOUND "认领申请不存在"
pass "机构端列表/过滤/分页/详情与机构隔离正常"

# 7. 取消：仅 pending、仅本机构
bearer_call POST "/v1/institution/claims/${C1}/cancel" "$TOKEN2" '{}'
assert_status 404 "跨机构取消申请"
assert_reason INSTITUTION_CLAIM_NOT_FOUND "跨机构取消申请"
bearer_call POST "/v1/institution/claims/${C1}/cancel" "$TOKEN1" '{}'
assert_status 200 "机构取消 pending 申请"
python3 - "$BODY_FILE" "$C1" <<'PY' || fail "取消申请响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id") == sys.argv[2], d
assert d.get("status") == "canceled", d
assert d.get("reviewedByAdminId") in (None, ""), d
assert d.get("reviewedAt") in (None, ""), d
PY
bearer_call POST "/v1/institution/claims/${C1}/cancel" "$TOKEN1" '{}'
assert_status 409 "重复取消申请"
assert_reason INSTITUTION_CLAIM_NOT_PENDING "重复取消申请"
# 取消后可再次申请同一选手
bearer_call POST /v1/institution/claims "$TOKEN1" "$APPLY_BODY"
assert_status 200 "取消后重新申请"
C4="$(json_field id)"
pass "机构取消与状态流转正常"

# 8. 后台驳回
jar_call "$JAR" POST "/v1/institution-claims/${C4}/reject" '{"reject_reason":"   "}'
assert_status 400 "驳回原因为空"
assert_reason INVALID_INSTITUTION_CLAIM_PARAMETER "驳回原因为空"
jar_call "$JAR" POST "/v1/institution-claims/${C4}/reject" '{"reject_reason":"  资料不符  "}'
assert_status 200 "后台驳回申请"
python3 - "$BODY_FILE" "$C4" "$ADMIN_ID" <<'PY' || fail "驳回响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id") == sys.argv[2], d
assert d.get("status") == "rejected", d
assert d.get("reviewedByAdminId") == sys.argv[3], d
assert d.get("reviewedAt"), d
assert d.get("rejectReason") == "资料不符", d
PY
jar_call "$JAR" POST "/v1/institution-claims/${C4}/reject" '{"reject_reason":"再次驳回"}'
assert_status 409 "重复驳回"
assert_reason INSTITUTION_CLAIM_NOT_PENDING "重复驳回"
jar_call "$JAR" POST "/v1/institution-claims/${C4}/approve" '{}'
assert_status 409 "驳回后不可通过"
assert_reason INSTITUTION_CLAIM_NOT_PENDING "驳回后不可通过"
jar_call "$JAR" GET "/v1/institution-claims/${C4}"
assert_status 200 "后台详情"
assert_field status rejected "后台详情状态 rejected"
pass "后台驳回与仅 pending 可审核正常"

# 9. 审批通过：同事务写归属、同机构幂等、佣金补建调用点
bearer_call POST /v1/institution/claims "$TOKEN1" "$APPLY_BODY"
assert_status 200 "驳回后重新申请"
C5="$(json_field id)"
jar_call "$JAR" POST "/v1/institution-claims/${C5}/approve" '{}'
assert_status 200 "后台审核通过"
python3 - "$BODY_FILE" "$C5" "$ADMIN_ID" <<'PY' || fail "审批通过响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id") == sys.argv[2], d
assert d.get("status") == "approved", d
assert d.get("reviewedByAdminId") == sys.argv[3], d
assert d.get("reviewedAt"), d
assert d.get("rejectReason") in (None, ""), d
PY
http_call GET "/v1/events/${E1}/players/${P1}/institution-attribution"
assert_status 200 "审批通过写入归属"
A1="$(json_field id)"
python3 - "$BODY_FILE" "$I1" "$E1" "$P1" "$C5" "$ADMIN_ID" <<'PY' || fail "审批通过归属字段异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id"), d
assert d.get("institutionId") == sys.argv[2], d
assert d.get("eventId") == sys.argv[3] and d.get("playerId") == sys.argv[4], d
assert d.get("source") == "claim_approved", d
assert d.get("claimId") == sys.argv[5], d
assert d.get("status") == "active", d
assert d.get("createdByAdminId") == sys.argv[6], d
PY

# 同机构已有 active 归属：幂等成功并确保 claim 置 approved，不产生第二条归属
bearer_call POST /v1/institution/claims "$TOKEN1" "$APPLY_BODY"
assert_status 200 "审批通过后同机构再次申请"
C6="$(json_field id)"
jar_call "$JAR" POST "/v1/institution-claims/${C6}/approve" '{}'
assert_status 200 "同机构已有归属幂等审批"
assert_field status approved "同机构幂等审批状态 approved"
http_call GET "/v1/events/${E1}/players/${P1}/institution-attribution"
assert_status 200 "幂等审批后 active 归属"
assert_field id "$A1" "幂等审批复用原归属 ID"
http_call GET "/v1/institution-attributions?filter=event_id%3D%22${E1}%22%20AND%20player_id%3D%22${P1}%22"
assert_status 200 "查询该选手赛事全部归属"
python3 - "$BODY_FILE" "$A1" <<'PY' || fail "同机构幂等审批不应新增归属"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("attributions") or []
assert len(items) == 1 and items[0]["id"] == sys.argv[2], items
PY
pass "审批通过同事务写归属与同机构幂等正常"

# 10. 已有其他机构 active 归属：拒绝并回滚 claim 状态；撤销后可审批
jar_call "$JAR" POST "/v1/institution-claims/${C3}/approve" '{}'
assert_status 409 "已有其他机构归属时拒绝审批"
assert_reason INSTITUTION_CLAIM_ATTRIBUTION_CONFLICT "已有其他机构归属时拒绝审批"
python3 - "$BODY_FILE" <<'PY' || fail "冲突错误应提示撤销"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert "撤销" in (d.get("message") or ""), d
PY
# 审批失败事务回滚：claim 仍为 pending，审批字段为空
jar_call "$JAR" GET "/v1/institution-claims/${C3}"
assert_status 200 "冲突后查询申请"
python3 - "$BODY_FILE" <<'PY' || fail "审批冲突应回滚 claim 状态"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("status") == "pending", d
assert d.get("reviewedByAdminId") in (None, ""), d
assert d.get("reviewedAt") in (None, ""), d
PY
http_call GET "/v1/events/${E1}/players/${P1}/institution-attribution"
assert_status 200 "冲突后原归属保持"
assert_field id "$A1" "冲突后原归属不变"
assert_field institutionId "$I1" "冲突后原归属机构不变"
# 管理员撤销原归属后重新审批通过
jar_call "$JAR" POST "/v1/institution-attributions/${A1}/revoke" '{"reason":"机构变更"}'
assert_status 200 "撤销原归属"
jar_call "$JAR" POST "/v1/institution-claims/${C3}/approve" '{}'
assert_status 200 "撤销后审批通过"
assert_field status approved "撤销后审批状态 approved"
http_call GET "/v1/events/${E1}/players/${P1}/institution-attribution"
assert_status 200 "撤销后新建归属"
A2="$(json_field id)"
python3 - "$BODY_FILE" "$I2" "$E1" "$P1" "$C3" <<'PY' || fail "撤销后新归属字段异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id"), d
assert d.get("institutionId") == sys.argv[2], d
assert d.get("eventId") == sys.argv[3] and d.get("playerId") == sys.argv[4], d
assert d.get("source") == "claim_approved" and d.get("claimId") == sys.argv[5], d
assert d.get("status") == "active", d
PY
if [[ "$A2" == "$A1" ]]; then
  fail "撤销后审批应生成新归属"
fi
pass "其他机构归属冲突拒绝、事务回滚与撤销后通过正常"

# 11. 后台列表过滤与分页
jar_call "$JAR" GET "/v1/institution-claims?filter=institution_id%3D%22${I1}%22&order_by=created_at%20asc"
assert_status 200 "后台按机构过滤认领列表"
python3 - "$BODY_FILE" "$C1" "$C2" "$C4" "$C5" "$C6" <<'PY' || fail "后台列表过滤异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("claims") or []
ids = {x["id"] for x in items}
want = set(sys.argv[2:7])
assert ids == want, (ids, want)
PY
jar_call "$JAR" GET "/v1/institution-claims?filter=status%3D%22pending%22&page_size=1"
assert_status 200 "后台按状态过滤分页"
python3 - "$BODY_FILE" "$C2" <<'PY' || fail "后台按状态过滤结果异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("claims") or []
assert len(items) == 1 and items[0]["id"] == sys.argv[2], items
assert items[0]["status"] == "pending", items
PY
pass "后台列表过滤与分页正常"

# 12. admin_logs 审计校验
http_call GET "/v1/admin-logs?action=institution.claim.apply&target_id=${C1}"
assert_status 200 "查询机构申请审计"
python3 - "$BODY_FILE" "$C1" <<'PY' || fail "机构申请审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) >= 1, logs
log = logs[0]
assert log.get("action") == "institution.claim.apply", log
assert log.get("targetType") == "institution_student_claim" and log.get("targetId") == sys.argv[2], log
d = json.loads(log.get("detail") or "{}")
assert d.get("before") is None, d
assert d.get("after", {}).get("status") == "pending", d
assert d.get("after", {}).get("name_snapshot") == "张小雨", d
PY
http_call GET "/v1/admin-logs?action=institution.claim.cancel&target_id=${C1}"
assert_status 200 "查询机构取消审计"
python3 - "$BODY_FILE" "$C1" <<'PY' || fail "机构取消审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
d = json.loads(logs[0].get("detail") or "{}")
assert logs[0].get("action") == "institution.claim.cancel", logs[0]
assert d.get("before", {}).get("status") == "pending", d
assert d.get("after", {}).get("status") == "canceled", d
PY
http_call GET "/v1/admin-logs?action=admin.institution_claim.reject&target_id=${C4}"
assert_status 200 "查询后台驳回审计"
python3 - "$BODY_FILE" "$C4" "$ADMIN_ID" <<'PY' || fail "后台驳回审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
log = logs[0]
assert log.get("action") == "admin.institution_claim.reject", log
assert log.get("adminId") == sys.argv[3], log
assert log.get("targetId") == sys.argv[2], log
d = json.loads(log.get("detail") or "{}")
assert d.get("reason") == "资料不符", d
assert d.get("after", {}).get("reject_reason") == "资料不符", d
assert d.get("after", {}).get("status") == "rejected", d
PY
http_call GET "/v1/admin-logs?action=admin.institution_claim.approve&target_id=${C5}"
assert_status 200 "查询后台通过审计"
python3 - "$BODY_FILE" "$C5" "$ADMIN_ID" "$A1" <<'PY' || fail "后台通过审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
log = logs[0]
assert log.get("action") == "admin.institution_claim.approve", log
assert log.get("adminId") == sys.argv[3], log
d = json.loads(log.get("detail") or "{}")
assert d.get("attribution_id") == sys.argv[4], d
assert d.get("attribution_source") == "claim_approved", d
assert d.get("attribution_reused") is False, d
assert d.get("before", {}).get("status") == "pending", d
assert d.get("after", {}).get("status") == "approved", d
PY
http_call GET "/v1/admin-logs?action=admin.institution_claim.approve&target_id=${C6}"
assert_status 200 "查询同机构幂等审批审计"
python3 - "$BODY_FILE" "$A1" <<'PY' || fail "同机构幂等审批审计异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
d = json.loads(logs[0].get("detail") or "{}")
assert d.get("attribution_id") == sys.argv[2], d
assert d.get("attribution_reused") is True, d
PY
pass "admin_logs 审计（申请/取消/驳回/通过/幂等归属）正常"

# 13. 数据库结构、部分唯一索引、三个索引、CHECK、落库与事务回滚校验
python3 - "$DB_FILE" "$ADMIN_ID" "$I1" "$I2" "$E1" "$P1" "$P2" "$ACC1" \
  "$C1" "$C2" "$C3" "$C4" "$C5" "$C6" "$A1" "$A2" <<'PY' || fail "数据库结构与数据校验失败"
import json, sqlite3, sys
(db, admin_id, i1, i2, e1, p1, p2, acc1, c1, c2, c3, c4, c5, c6, a1, a2) = sys.argv[1:17]
con = sqlite3.connect(db)

tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "institution_student_claims" in tables, tables

cols = [c[1] for c in con.execute('pragma table_info("institution_student_claims")')]
for c in ("id", "institution_id", "event_id", "player_id", "name_snapshot", "status",
          "applied_by_account_id", "reviewed_by_admin_id", "reviewed_at", "reject_reason",
          "created_at", "updated_at"):
    assert c in cols, cols

idx = {r[0]: (r[1] or "") for r in con.execute("select name, sql from sqlite_master where type='index'")}
uq = idx.get("uq_claims_pending", "")
uq_up = uq.upper()
assert "UNIQUE" in uq_up and "WHERE" in uq_up and "STATUS = 'PENDING'" in uq_up, uq
assert "INSTITUTION_ID" in uq_up and "EVENT_ID" in uq_up and "PLAYER_ID" in uq_up, uq
es = idx.get("idx_institution_student_claims_event_status", "").upper()
assert "EVENT_ID" in es and "STATUS" in es, es
is_ = idx.get("idx_institution_student_claims_institution_status", "").upper()
assert "INSTITUTION_ID" in is_ and "STATUS" in is_, is_
assert "idx_institution_student_claims_player" in idx, idx.keys()

# 落库数据校验
rows = {r[0]: r for r in con.execute(
    "select id, institution_id, event_id, player_id, name_snapshot, status, applied_by_account_id, "
    "reviewed_by_admin_id, reviewed_at, reject_reason from institution_student_claims")}
assert set(rows) == {c1, c2, c3, c4, c5, c6}, (set(rows), {c1, c2, c3, c4, c5, c6})
r1 = rows[c1]
assert r1[1] == i1 and r1[2] == e1 and r1[3] == p1 and r1[4] == "张小雨" and r1[5] == "canceled", r1
assert r1[6] == acc1 and r1[7] is None and r1[8] is None and r1[9] is None, r1
r2 = rows[c2]
assert r2[1] == i1 and r2[3] == p2 and r2[5] == "pending" and r2[7] is None, r2
r3 = rows[c3]
assert r3[1] == i2 and r3[3] == p1 and r3[5] == "approved" and r3[7] == admin_id and r3[8] is not None, r3
r4 = rows[c4]
assert r4[1] == i1 and r4[5] == "rejected" and r4[7] == admin_id and r4[8] is not None and r4[9] == "资料不符", r4
r5 = rows[c5]
assert r5[1] == i1 and r5[5] == "approved" and r5[7] == admin_id and r5[8] is not None and r5[9] is None, r5
r6 = rows[c6]
assert r6[1] == i1 and r6[5] == "approved" and r6[7] == admin_id, r6

# 归属落库：A1 revoked (inst1/claim C5), A2 active (inst2/claim C3)
arows = {r[0]: r for r in con.execute(
    "select id, event_id, player_id, institution_id, source, claim_id, status, created_by_admin_id "
    "from event_student_institutions")}
assert set(arows) == {a1, a2}, arows
a1r, a2r = arows[a1], arows[a2]
assert a1r[1] == e1 and a1r[2] == p1 and a1r[3] == i1 and a1r[4] == "claim_approved" and a1r[5] == c5, a1r
assert a1r[6] == "revoked" and a1r[7] == admin_id, a1r
assert a2r[1] == e1 and a2r[2] == p1 and a2r[3] == i2 and a2r[4] == "claim_approved" and a2r[5] == c3, a2r
assert a2r[6] == "active" and a2r[7] == admin_id, a2r

# 数据库层部分唯一约束与 CHECK 真实生效
NOW = "2026-01-01 00:00:00"
INS = ("insert into institution_student_claims "
       "(id, institution_id, event_id, player_id, name_snapshot, status, applied_by_account_id, created_at, updated_at) "
       "values (?, ?, ?, ?, ?, ?, ?, ?, ?)")
def expect_integrity_error(sql, params=()):
    try:
        con.execute(sql, params)
        con.commit()
    except sqlite3.IntegrityError:
        con.rollback()
        return
    raise AssertionError("期望数据库约束拒绝: " + sql)

# C2 为 pending（i1,e1,p2），同元组再来一条 pending 应被部分唯一拒绝
expect_integrity_error(INS, ("01920000-0000-7000-8000-00000000cc01", i1, e1, p2, "李明", "pending", acc1, NOW, NOW))
# 非 pending 同元组允许共存
probe = "01920000-0000-7000-8000-00000000cc02"
con.execute(INS, (probe, i1, e1, p2, "李明", "canceled", acc1, NOW, NOW))
con.commit()
con.execute("delete from institution_student_claims where id = ?", (probe,))
con.commit()
# 非法状态被 CHECK 约束拒绝
expect_integrity_error(INS, ("01920000-0000-7000-8000-00000000cc03", i2, e1, p2, "李明", "bogus", acc1, NOW, NOW))

# admin_logs 落库校验
log_rows = con.execute(
    "select admin_id, action, target_type, target_id, detail from admin_logs where target_type = 'institution_student_claim'").fetchall()
actions = {r[1] for r in log_rows}
for want in ("institution.claim.apply", "institution.claim.cancel",
             "admin.institution_claim.approve", "admin.institution_claim.reject"):
    assert want in actions, actions
for admin, action, target_type, target_id, detail in log_rows:
    assert target_type == "institution_student_claim", (action, target_type)
    d = json.loads(detail)
    if action.startswith("admin."):
        assert admin == admin_id, (action, admin)
    else:
        assert admin is None, (action, admin)
    assert "before" in d and "after" in d, (action, d)
PY
pass "数据库表结构、部分唯一索引、三个索引、CHECK、落库与事务回滚校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
