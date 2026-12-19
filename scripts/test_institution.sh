#!/usr/bin/env bash
# 机构实体与后台管理（institutions）流程测试脚本
# 覆盖：创建/归一化/默认比例 -> 参数校验与唯一约束 -> 详情与按推荐码查询 ->
#       编辑（fieldmask/清空可空字段/不可改状态）-> 状态流转（审核/停用/重新启用需审核）->
#       AIP 过滤/排序/分页 -> 鉴权（未登录 401、cs 403）-> admin_logs 审计 ->
#       数据库表结构/唯一索引/CHECK 约束/落库数据校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18101}"
GRPC_PORT="${GRPC_PORT:-19101}"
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
"$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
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

# 2. 管理员登录与鉴权
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "超级管理员登录"
ADMIN_ID="$(json_field id)"

http_call GET /v1/institutions "" 0
assert_status 401 "未登录访问机构列表"
assert_reason UNAUTHENTICATED "未登录访问机构列表"
http_call POST /v1/institutions '{"name":"未登录创建"}' 0
assert_status 401 "未登录创建机构"
assert_reason UNAUTHENTICATED "未登录创建机构"

# 创建客服账号并登录，验证 cs 无机构管理权限
http_call POST /v1/admins/create '{"admin":{"username":"cs01","password":"Init@12345","role":"cs","name":"客服小李"}}'
assert_status 200 "创建客服账号"
login_jar "$CS_JAR" cs01 "Init@12345"
assert_status 200 "客服登录"
jar_call "$CS_JAR" GET /v1/institutions
assert_status 403 "客服查看机构列表"
assert_reason PERMISSION_DENIED "客服查看机构列表"
jar_call "$CS_JAR" POST /v1/institutions '{"name":"客服创建机构"}'
assert_status 403 "客服创建机构"
assert_reason PERMISSION_DENIED "客服创建机构"
jar_call "$CS_JAR" PUT /v1/institutions/01920000-0000-7000-8000-000000000001 '{"institution":{"name":"x"},"update_mask":"name"}'
assert_status 403 "客服编辑机构"
assert_reason PERMISSION_DENIED "客服编辑机构"
jar_call "$CS_JAR" POST /v1/institutions/01920000-0000-7000-8000-000000000001/status '{"status":"active"}'
assert_status 403 "客服更新机构状态"
assert_reason PERMISSION_DENIED "客服更新机构状态"
pass "管理员登录、未登录 401 与客服 403 鉴权正常"

# 3. 创建机构与参数校验
http_call POST /v1/institutions '{"name":" 小天鹅舞蹈工作室 ","short_name":" 小天鹅 ","contact_name":" 王老师 ","contact_phone":" 13800138000 ","referral_code":" xte-2026 "}'
assert_status 200 "创建机构一（省略 commission_rate 使用默认值）"
I1="$(json_field id)"
python3 - "$BODY_FILE" <<'PY' || fail "创建机构一响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("id"), d
assert d.get("name") == "小天鹅舞蹈工作室", d
assert d.get("shortName") == "小天鹅", d
assert d.get("contactName") == "王老师", d
assert d.get("contactPhone") == "13800138000", d
assert d.get("referralCode") == "XTE-2026", d
assert d.get("commissionRate") == 1000, d
assert d.get("status") == "pending", d
assert d.get("createdAt") and d.get("updatedAt"), d
PY

http_call POST /v1/institutions '{"name":"星辰艺术中心","referral_code":"STAR-001","commission_rate":0}'
assert_status 200 "创建机构二（显式比例 0）"
I2="$(json_field id)"
assert_field commissionRate 0 "机构二比例 0"
assert_field status pending "机构二初始状态 pending"
python3 - "$BODY_FILE" <<'PY' || fail "机构二可选字段应为空"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("shortName") in (None, ""), d
assert d.get("contactName") in (None, ""), d
assert d.get("contactPhone") in (None, ""), d
PY

http_call POST /v1/institutions '{"name":"飞跃舞蹈","referral_code":"FLY-001","commission_rate":2500,"contact_name":"张老师"}'
assert_status 200 "创建机构三"
I3="$(json_field id)"
assert_field commissionRate 2500 "机构三比例"
assert_field contactName 张老师 "机构三联系人"

http_call POST /v1/institutions '{"name":"无推荐码机构","commission_rate":1000}'
assert_status 200 "创建无推荐码机构"
I4="$(json_field id)"
python3 - "$BODY_FILE" <<'PY' || fail "无推荐码机构响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("referralCode") in (None, ""), d
PY

# 唯一约束
http_call POST /v1/institutions '{"name":"小天鹅舞蹈工作室"}'
assert_status 409 "重复机构名称"
assert_reason INSTITUTION_NAME_EXISTS "重复机构名称"
http_call POST /v1/institutions '{"name":"重复推荐码机构","referral_code":"xte-2026"}'
assert_status 409 "重复推荐码（归一化后大小写一致）"
assert_reason INSTITUTION_REFERRAL_CODE_EXISTS "重复推荐码"

# 字段校验
http_call POST /v1/institutions '{"name":"   "}'
assert_status 400 "空机构名称"
assert_reason INVALID_INSTITUTION_PARAMETER "空机构名称"
http_call POST /v1/institutions '{"name":"非法推荐码","referral_code":"bad code"}'
assert_status 400 "推荐码含空格"
assert_reason INVALID_INSTITUTION_PARAMETER "推荐码含空格"
http_call POST /v1/institutions '{"name":"非法推荐码","referral_code":"a"}'
assert_status 400 "推荐码过短"
assert_reason INVALID_INSTITUTION_PARAMETER "推荐码过短"
http_call POST /v1/institutions '{"name":"非法比例","commission_rate":10001}'
assert_status 400 "比例超上限"
assert_reason INVALID_INSTITUTION_PARAMETER "比例超上限"
http_call POST /v1/institutions '{"name":"非法比例","commission_rate":-1}'
assert_status 400 "比例负数"
assert_reason INVALID_INSTITUTION_PARAMETER "比例负数"
LONG_NAME="$(python3 -c 'print("机"*101)')"
http_call POST /v1/institutions "{\"name\":\"${LONG_NAME}\"}"
assert_status 400 "名称超长"
assert_reason INVALID_INSTITUTION_PARAMETER "名称超长"
pass "机构创建、归一化、默认比例、校验与唯一约束正常"

# 4. 详情与按推荐码查询
http_call GET "/v1/institutions/${I1}"
assert_status 200 "机构详情"
assert_field id "$I1" "机构详情 ID"
assert_field referralCode XTE-2026 "机构详情推荐码"
http_call GET /v1/institutions/not-a-uuid
assert_status 400 "非法机构 ID"
assert_reason INVALID_INSTITUTION_ID "非法机构 ID"
http_call GET /v1/institutions/01920000-0000-7000-8000-000000009999
assert_status 404 "机构不存在"
assert_reason INSTITUTION_NOT_FOUND "机构不存在"

http_call GET /v1/institutions/by-referral-code/xte-2026
assert_status 200 "按推荐码查询（小写归一化）"
assert_field id "$I1" "按推荐码查询返回机构一"
http_call GET /v1/institutions/by-referral-code/STAR-001
assert_status 200 "按推荐码查询机构二"
assert_field id "$I2" "按推荐码查询返回机构二"
http_call GET /v1/institutions/by-referral-code/NOPE-99
assert_status 404 "推荐码不存在"
assert_reason INSTITUTION_NOT_FOUND "推荐码不存在"
http_call GET /v1/institutions/by-referral-code/a
assert_status 400 "推荐码格式非法"
assert_reason INVALID_INSTITUTION_PARAMETER "推荐码格式非法"
pass "机构详情与按推荐码查询正常"

# 5. 编辑机构
http_call PUT "/v1/institutions/${I3}" '{"institution":{"contact_name":" 李老师 ","commission_rate":3000},"update_mask":"contactName,commissionRate"}'
assert_status 200 "编辑机构三（fieldmask 局部更新）"
python3 - "$BODY_FILE" <<'PY' || fail "编辑机构三响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("name") == "飞跃舞蹈", d
assert d.get("referralCode") == "FLY-001", d
assert d.get("contactName") == "李老师", d
assert d.get("contactPhone") in (None, ""), d
assert d.get("commissionRate") == 3000, d
assert d.get("status") == "pending", d
PY

# 编辑接口不能修改状态
http_call PUT "/v1/institutions/${I3}" '{"institution":{"name":"飞跃舞蹈","status":"active"},"update_mask":"name,status"}'
assert_status 200 "编辑接口忽略 status 字段"
assert_field status pending "编辑后状态仍为 pending"

# 清空可空字段
http_call PUT "/v1/institutions/${I3}" '{"institution":{},"update_mask":"contactName"}'
assert_status 200 "清空机构联系人"
python3 - "$BODY_FILE" <<'PY' || fail "清空联系人响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("contactName") in (None, ""), d
assert d.get("commissionRate") == 3000, d
PY

# 编辑校验与唯一冲突
http_call PUT "/v1/institutions/${I3}" '{"institution":{"name":"小天鹅舞蹈工作室"},"update_mask":"name"}'
assert_status 409 "编辑为重复名称"
assert_reason INSTITUTION_NAME_EXISTS "编辑为重复名称"
http_call PUT "/v1/institutions/${I3}" '{"institution":{"referral_code":"star-001"},"update_mask":"referralCode"}'
assert_status 409 "编辑为重复推荐码"
assert_reason INSTITUTION_REFERRAL_CODE_EXISTS "编辑为重复推荐码"
http_call PUT "/v1/institutions/${I3}" '{"institution":{"commission_rate":10001},"update_mask":"commissionRate"}'
assert_status 400 "编辑比例超上限"
assert_reason INVALID_INSTITUTION_PARAMETER "编辑比例超上限"
http_call PUT "/v1/institutions/not-a-uuid" '{"institution":{"name":"x"},"update_mask":"name"}'
assert_status 400 "编辑非法机构 ID"
assert_reason INVALID_INSTITUTION_ID "编辑非法机构 ID"
http_call PUT /v1/institutions/01920000-0000-7000-8000-000000009999 '{"institution":{"name":"x"},"update_mask":"name"}'
assert_status 404 "编辑不存在机构"
assert_reason INSTITUTION_NOT_FOUND "编辑不存在机构"
pass "机构编辑、fieldmask、清空可空字段与冲突校验正常"

# 6. 状态流转
# I1: pending -> active
http_call POST "/v1/institutions/${I1}/status" '{"status":"active"}'
assert_status 200 "审核通过 pending -> active"
assert_field status active "审核通过后状态"
# I1: active -> disabled
http_call POST "/v1/institutions/${I1}/status" '{"status":"disabled"}'
assert_status 200 "直接停用 active -> disabled"
assert_field status disabled "停用后状态"
# I1: disabled -> active 拒绝（需重新审核）
http_call POST "/v1/institutions/${I1}/status" '{"status":"active"}'
assert_status 400 "停用后不能直接启用"
assert_reason INVALID_INSTITUTION_STATUS "停用后不能直接启用"
http_call GET "/v1/institutions/${I1}"
assert_field status disabled "非法流转后状态保持不变"
# I1: disabled -> pending 重新启用待审核
http_call POST "/v1/institutions/${I1}/status" '{"status":"pending"}'
assert_status 200 "停用后重新启用回到 pending"
assert_field status pending "重新启用后状态 pending"
# I1: pending -> active
http_call POST "/v1/institutions/${I1}/status" '{"status":"active"}'
assert_status 200 "再次审核通过"
assert_field status active "再次审核通过状态 active"
# I1: active -> pending 拒绝
http_call POST "/v1/institutions/${I1}/status" '{"status":"pending"}'
assert_status 400 "active 不能直接回到 pending"
assert_reason INVALID_INSTITUTION_STATUS "active 不能直接回到 pending"
# I2: pending -> disabled
http_call POST "/v1/institutions/${I2}/status" '{"status":"disabled"}'
assert_status 200 "待审核机构停用 pending -> disabled"
assert_field status disabled "机构二状态 disabled"
# 未知状态/不存在/非法 ID
http_call POST "/v1/institutions/${I3}/status" '{"status":"bogus"}'
assert_status 400 "未知状态值"
assert_reason INVALID_INSTITUTION_STATUS "未知状态值"
http_call POST "/v1/institutions/${I3}/status" '{"status":"  "}'
assert_status 400 "空白状态值"
assert_reason INVALID_INSTITUTION_STATUS "空白状态值"
http_call POST /v1/institutions/01920000-0000-7000-8000-000000009999/status '{"status":"active"}'
assert_status 404 "更新不存在机构状态"
assert_reason INSTITUTION_NOT_FOUND "更新不存在机构状态"
http_call POST /v1/institutions/not-a-uuid/status '{"status":"active"}'
assert_status 400 "更新非法机构 ID 状态"
assert_reason INVALID_INSTITUTION_ID "更新非法机构 ID 状态"
pass "机构状态流转（审核/停用/重新启用需审核）正常"

# 7. 列表过滤、排序与分页
# 当前状态：I1 active(1000), I2 disabled(0), I3 pending(3000), I4 pending(1000)
http_call GET '/v1/institutions?page_size=10'
assert_status 200 "机构列表"
python3 - "$BODY_FILE" "$I1" "$I2" "$I3" "$I4" <<'PY' || fail "机构列表响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("institutions") or []
assert len(items) == 4, items
assert not d.get("nextPageToken"), d
by_id = {x["id"]: x for x in items}
assert by_id[sys.argv[2]]["status"] == "active", by_id[sys.argv[2]]
assert by_id[sys.argv[3]]["status"] == "disabled" and by_id[sys.argv[3]]["commissionRate"] == 0, by_id[sys.argv[3]]
assert by_id[sys.argv[4]]["status"] == "pending" and by_id[sys.argv[4]]["commissionRate"] == 3000, by_id[sys.argv[4]]
assert by_id[sys.argv[5]]["status"] == "pending", by_id[sys.argv[5]]
PY

http_call GET '/v1/institutions?filter=status%3D%22active%22'
assert_status 200 "按状态过滤 active"
python3 - "$BODY_FILE" "$I1" <<'PY' || fail "按状态过滤 active 异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("institutions") or []
assert len(items) == 1 and items[0]["id"] == sys.argv[2], items
PY
http_call GET '/v1/institutions?filter=status%3D%22pending%22'
assert_status 200 "按状态过滤 pending"
python3 - "$BODY_FILE" "$I3" "$I4" <<'PY' || fail "按状态过滤 pending 异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("institutions") or []
assert {x["id"] for x in items} == {sys.argv[2], sys.argv[3]}, items
PY
http_call GET '/v1/institutions?filter=commission_rate%3E%3D2500'
assert_status 200 "按比例过滤"
python3 - "$BODY_FILE" "$I3" <<'PY' || fail "按比例过滤异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("institutions") or []
assert len(items) == 1 and items[0]["id"] == sys.argv[2], items
PY
http_call GET '/v1/institutions?filter=referral_code%3D%22FLY-001%22'
assert_status 200 "按推荐码过滤"
python3 - "$BODY_FILE" "$I3" <<'PY' || fail "按推荐码过滤异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("institutions") or []
assert len(items) == 1 and items[0]["id"] == sys.argv[2], items
PY

http_call GET '/v1/institutions?order_by=commission_rate%20desc'
assert_status 200 "按比例降序排序"
python3 - "$BODY_FILE" "$I3" "$I2" <<'PY' || fail "排序结果异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("institutions") or []
assert len(items) == 4, items
assert items[0]["id"] == sys.argv[2] and items[0]["commissionRate"] == 3000, items
assert items[-1]["id"] == sys.argv[3] and items[-1]["commissionRate"] == 0, items
PY

http_call GET '/v1/institutions?page_size=3&order_by=commission_rate%20desc'
assert_status 200 "分页第一页"
NEXT_TOKEN="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("institutions") or []
assert len(items) == 3, items
print(json.load(open(sys.argv[1], encoding="utf-8")).get("nextPageToken") or "")
PY
)"
if [[ -z "$NEXT_TOKEN" ]]; then
  fail "分页第一页缺少 nextPageToken"
fi
http_call GET "/v1/institutions?page_size=3&order_by=commission_rate%20desc&page_token=${NEXT_TOKEN}"
assert_status 200 "分页第二页"
python3 - "$BODY_FILE" <<'PY' || fail "分页第二页异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("institutions") or []
assert len(items) == 1, items
assert not d.get("nextPageToken"), d
PY
pass "机构列表过滤、排序与分页正常"

# 8. 操作日志（admin_logs）接口校验
http_call GET "/v1/admin-logs?action=admin.institution.create&target_id=${I1}"
assert_status 200 "查询机构创建日志"
python3 - "$BODY_FILE" "$I1" "$ADMIN_ID" <<'PY' || fail "机构创建日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
log = logs[0]
assert log.get("action") == "admin.institution.create", log
assert log.get("targetType") == "institution" and log.get("targetId") == sys.argv[2], log
assert log.get("adminId") == sys.argv[3] and log.get("adminName") == "admin", log
detail = json.loads(log.get("detail") or "{}")
assert detail.get("before") is None, detail
assert detail.get("after", {}).get("name") == "小天鹅舞蹈工作室", detail
assert detail.get("after", {}).get("status") == "pending", detail
assert detail.get("after", {}).get("referral_code") == "XTE-2026", detail
PY

http_call GET "/v1/admin-logs?action=admin.institution.update&target_id=${I3}&page_size=10"
assert_status 200 "查询机构编辑日志"
python3 - "$BODY_FILE" "$I3" <<'PY' || fail "机构编辑日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 3, logs
for log in logs:
    assert log.get("action") == "admin.institution.update", log
    assert log.get("targetType") == "institution" and log.get("targetId") == sys.argv[2], log
    detail = json.loads(log.get("detail") or "{}")
    assert "before" in detail and "after" in detail, detail
    assert detail["before"] and detail["after"], detail
# 其中第一条变更记录了联系人张老师 -> 李老师与比例 2500 -> 3000
found = False
for log in logs:
    detail = json.loads(log.get("detail") or "{}")
    if detail["before"].get("contact_name") == "张老师" and detail["after"].get("contact_name") == "李老师":
        assert detail["before"].get("commission_rate") == 2500, detail
        assert detail["after"].get("commission_rate") == 3000, detail
        found = True
assert found, logs
PY

http_call GET "/v1/admin-logs?action=admin.institution.status&target_id=${I1}&page_size=10"
assert_status 200 "查询机构状态日志"
python3 - "$BODY_FILE" "$I1" <<'PY' || fail "机构状态日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 4, logs
transitions = set()
for log in logs:
    assert log.get("action") == "admin.institution.status", log
    assert log.get("targetType") == "institution" and log.get("targetId") == sys.argv[2], log
    detail = json.loads(log.get("detail") or "{}")
    assert detail.get("before") and detail.get("after"), detail
    transitions.add((detail["before"].get("status"), detail["after"].get("status")))
want = {("pending", "active"), ("active", "disabled"), ("disabled", "pending"), ("pending", "active")}
assert transitions == want, transitions
PY
pass "机构写操作审计日志（create/update/status）正常"

# 9. 数据库结构、索引、约束与落库数据校验
python3 - "$DB_FILE" "$ADMIN_ID" "$I1" "$I2" "$I3" "$I4" <<'PY' || fail "数据库结构与数据校验失败"
import json, sqlite3, sys
db, admin_id, i1, i2, i3, i4 = sys.argv[1:7]
con = sqlite3.connect(db)

tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
for t in ("institutions", "admin_logs"):
    assert t in tables, (t, tables)

cols = [c[1] for c in con.execute('pragma table_info("institutions")')]
for c in ("id", "name", "short_name", "contact_name", "contact_phone", "referral_code",
          "commission_rate", "status", "created_at", "updated_at"):
    assert c in cols, cols

idx = {r[0]: (r[1] or "") for r in con.execute("select name, sql from sqlite_master where type='index'")}
for name in ("uq_institutions_name", "uq_institutions_referral_code"):
    assert name in idx and "UNIQUE" in idx[name].upper(), (name, idx.keys())

table_sql = con.execute("select sql from sqlite_master where type='table' and name='institutions'").fetchone()[0]
upper_sql = table_sql.upper()
assert "CHECK" in upper_sql and "10000" in table_sql and "commission_rate" in table_sql, table_sql
assert "pending" in table_sql, table_sql

rows = {r[0]: r for r in con.execute(
    "select id, name, short_name, contact_name, contact_phone, referral_code, commission_rate, status, created_at, updated_at from institutions")}
assert len(rows) == 4, rows

r1 = rows[i1]
assert r1[1] == "小天鹅舞蹈工作室" and r1[2] == "小天鹅", r1
assert r1[3] == "王老师" and r1[4] == "13800138000", r1
assert r1[5] == "XTE-2026" and r1[6] == 1000 and r1[7] == "active", r1
assert r1[8] is not None and r1[9] is not None, r1

r2 = rows[i2]
assert r2[1] == "星辰艺术中心" and r2[5] == "STAR-001", r2
assert r2[6] == 0 and r2[7] == "disabled", r2
assert r2[2] is None and r2[3] is None and r2[4] is None, r2

r3 = rows[i3]
assert r3[1] == "飞跃舞蹈" and r3[5] == "FLY-001", r3
assert r3[3] is None and r3[4] is None, r3
assert r3[6] == 3000 and r3[7] == "pending", r3

r4 = rows[i4]
assert r4[5] is None and r4[6] == 1000 and r4[7] == "pending", r4

# 数据库唯一索引与 CHECK 约束真实生效
def expect_integrity_error(sql, params=()):
    try:
        con.execute(sql, params)
        con.commit()
    except sqlite3.IntegrityError:
        con.rollback()
        return
    raise AssertionError("期望数据库约束拒绝: " + sql)

expect_integrity_error(
    "insert into institutions (id, name, referral_code, commission_rate, status) values (?, ?, ?, ?, ?)",
    ("01920000-0000-7000-8000-00000000aa01", "小天鹅舞蹈工作室", "NEW-001", 1000, "pending"))
expect_integrity_error(
    "insert into institutions (id, name, referral_code, commission_rate, status) values (?, ?, ?, ?, ?)",
    ("01920000-0000-7000-8000-00000000aa02", "新机构A", "XTE-2026", 1000, "pending"))
expect_integrity_error(
    "insert into institutions (id, name, commission_rate, status) values (?, ?, ?, ?)",
    ("01920000-0000-7000-8000-00000000aa03", "非法比例机构", 10001, "pending"))
expect_integrity_error(
    "update institutions set commission_rate = -1 where id = ?", (i1,))

# admin_logs 落库校验
log_rows = con.execute(
    "select admin_id, action, target_type, target_id, detail, created_at from admin_logs where target_type = 'institution'").fetchall()
assert log_rows, "缺少机构审计日志"
by_action = {}
for admin, action, target_type, target_id, detail, created_at in log_rows:
    assert admin == admin_id, (admin, admin_id)
    assert target_type == "institution" and created_at is not None
    d = json.loads(detail)
    assert "before" in d and "after" in d, d
    by_action.setdefault(action, []).append((target_id, d))

creates = [x for x in by_action.get("admin.institution.create", []) if x[0] == i1]
assert len(creates) == 1, by_action
assert creates[0][1]["before"] is None and creates[0][1]["after"]["referral_code"] == "XTE-2026", creates
updates = [x for x in by_action.get("admin.institution.update", []) if x[0] == i3]
assert len(updates) == 3, updates
statuses = [x for x in by_action.get("admin.institution.status", []) if x[0] == i1]
assert len(statuses) == 4, statuses
assert len([1 for x in by_action.get("admin.institution.create", [])]) == 4, by_action
PY
pass "数据库表结构、唯一索引、CHECK 约束、落库数据与审计日志校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
