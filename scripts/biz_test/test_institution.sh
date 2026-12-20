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

# ==================== T11 机构域全流程收口 ====================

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

inst_login() {
  local phone="$1" password="$2"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    --data "{\"login_phone\":\"${phone}\",\"password\":\"${password}\"}" \
    "${BASE}/v1/institution/auth/login")" || fail "机构登录请求失败 ${phone}"
}

sql_run() {
  python3 - "$DB_FILE" "$@" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1], timeout=5)
con.execute(sys.argv[2], tuple(sys.argv[3:]))
con.commit()
con.close()
PY
}

# 10. 机构账号与独立登录：当前账号信息、密码错误、pending 机构拦截、停用账号
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${I1}\",\"login_phone\":\"13800138210\",\"password\":\"Init@12345\",\"display_name\":\"小天鹅操作员\"}}"
assert_status 200 "创建机构甲账号"
ACCT1="$(json_field id)"
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${I3}\",\"login_phone\":\"13800138213\",\"password\":\"Init@12345\",\"display_name\":\"待审核机构操作员\"}}"
assert_status 200 "创建 pending 机构账号"
ACCT3="$(json_field id)"
inst_login "13800138210" "Wrong@123"
assert_status 401 "机构登录密码错误"
assert_reason INVALID_INSTITUTION_CREDENTIALS "机构登录密码错误"
inst_login "13800138210" "Init@12345"
assert_status 200 "机构甲登录"
TOKEN1="$(json_field token)"
inst_login "13800138213" "Init@12345"
assert_status 200 "pending 机构登录"
TOKEN3="$(json_field token)"

bearer_call GET /v1/institution/auth/current "$TOKEN1"
assert_status 200 "机构甲查询当前身份"
python3 - "$BODY_FILE" "$I1" "$ACCT1" <<'PY' || fail "机构端当前身份异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d["institution"]["id"] == sys.argv[2] and d["institution"]["status"] == "active", d
assert d["account"]["id"] == sys.argv[3] and d["account"]["status"] == "active", d
assert d["account"].get("loginPhoneMasked") and not d["account"].get("loginPhone"), d
PY

# 停用账号禁止登录
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${I1}\",\"login_phone\":\"13800138211\",\"password\":\"Init@12345\",\"display_name\":\"待停用账号\"}}"
assert_status 200 "创建待停用机构账号"
ACCT1B="$(json_field id)"
http_call POST "/v1/institution-accounts/${ACCT1B}/disable" '{}'
assert_status 200 "停用机构账号"
inst_login "13800138211" "Init@12345"
assert_status 403 "停用机构账号登录"
assert_reason INSTITUTION_ACCOUNT_DISABLED "停用机构账号登录"

# 交叉身份：机构 token 不能访问后台、管理员 cookie 不能访问机构端接口
bearer_call GET /v1/institutions "$TOKEN1"
assert_status 401 "机构 token 访问后台机构列表"
bearer_call GET /v1/institution-claims "$TOKEN1"
assert_status 401 "机构 token 访问后台认领列表"
http_call GET /v1/institution/commissions "" 1
assert_status 401 "管理员 cookie 访问机构端佣金"
http_call GET /v1/institution/balance "" 1
assert_status 401 "管理员 cookie 访问机构端余额"
http_call GET /v1/institution/withdrawals "" 1
assert_status 401 "管理员 cookie 访问机构端提现"
pass "机构账号登录、当前身份、停用账号与交叉身份隔离正常"

# 11. 创建第二家 active 机构（用于跨机构越权隔离）
http_call POST /v1/institutions '{"name":"机构乙收口测试","referral_code":"FULL-B1","commission_rate":1000}'
assert_status 200 "创建机构乙"
I5="$(json_field id)"
http_call POST "/v1/institutions/${I5}/status" '{"status":"active"}'
assert_status 200 "审核机构乙"
http_call POST /v1/institution-accounts "{\"account\":{\"institution_id\":\"${I5}\",\"login_phone\":\"13800138215\",\"password\":\"Init@12345\",\"display_name\":\"机构乙操作员\"}}"
assert_status 200 "创建机构乙账号"
ACCT5="$(json_field id)"
inst_login "13800138215" "Init@12345"
assert_status 200 "机构乙登录"
TOKEN5="$(json_field token)"

# 12. 收款账户管理（机构端 + 后台）
bearer_call POST /v1/institution/payout-accounts "$TOKEN1" \
  '{"account":{"channel":"wx_transfer","wx_app_id":"wx-app-full","wx_openid":"oUpF8uMuAJO_M2pxb1Q9zNjWeS6o","payee_name":"张三","is_default":true}}'
assert_status 200 "机构甲创建微信收款账户"
PA1="$(json_field id)"
assert_field verified false "新建收款账户未核验"
bearer_call POST /v1/institution/payout-accounts "$TOKEN1" \
  '{"account":{"channel":"bank_transfer","payee_name":"李四","bank_name":"招商银行北京分行","bank_account":"6222021234567890123","bank_holder":"李四","is_default":true}}'
assert_status 200 "机构甲创建对公收款账户"
PB1="$(json_field id)"
bearer_call GET /v1/institution/payout-accounts "$TOKEN1"
assert_status 200 "机构甲查询收款账户列表"
python3 - "$BODY_FILE" "$PA1" "$PB1" <<'PY' || fail "收款账户列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("accounts") or []
assert len(items) == 2, items
by = {x["id"]: x for x in items}
assert by[sys.argv[2]]["isDefault"] is False and by[sys.argv[3]]["isDefault"] is True, by
PY
bearer_call PUT "/v1/institution/payout-accounts/${PA1}" "$TOKEN1" \
  '{"account":{"channel":"wx_transfer","wx_app_id":"wx-app-full","wx_openid":"oUpF8uMuAJO_M2pxb1Q9zNjWeS6o","payee_name":"张三丰"},"update_mask":"payeeName"}'
assert_status 200 "机构甲更新微信收款账户"
python3 - "$BODY_FILE" <<'PY' || fail "更新收款账户响应异常"
import json, sys
a = json.load(open(sys.argv[1], encoding="utf-8"))
assert a.get("payeeNameMasked") and not a.get("payeeName"), a
assert a.get("verified") is False, a
PY
bearer_call POST "/v1/institution/payout-accounts/${PA1}/set-default" "$TOKEN1" '{}'
assert_status 200 "机构甲设默认微信收款账户"
assert_field isDefault true "设默认后 isDefault"
bearer_call POST "/v1/institution/payout-accounts/${PB1}/disable" "$TOKEN1" '{}'
assert_status 200 "机构甲停用对公收款账户"
assert_field status disabled "停用收款账户状态"
# 后台列表/详情/核验
jar_call "$JAR" GET "/v1/payout-accounts?institution_id=${I1}"
assert_status 200 "后台按机构查询收款账户"
python3 - "$BODY_FILE" <<'PY' || fail "后台收款账户列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("accounts") or []
assert len(items) == 2, items
PY
jar_call "$JAR" GET "/v1/payout-accounts/${PA1}"
assert_status 200 "后台收款账户详情"
assert_field id "$PA1" "后台收款账户详情 ID"
jar_call "$JAR" POST "/v1/payout-accounts/${PA1}/verify" '{"verified":true}'
assert_status 200 "后台核验微信收款账户"
assert_field verified true "核验后 verified"
jar_call "$JAR" POST "/v1/payout-accounts/${PB1}/verify" '{"verified":true}'
assert_status 200 "后台核验对公收款账户"
# 跨机构隔离
bearer_call GET "/v1/institution/payout-accounts/${PA1}" "$TOKEN5"
assert_status 404 "机构乙越权查询机构甲收款账户"
assert_reason INSTITUTION_PAYOUT_ACCOUNT_NOT_FOUND "机构乙越权查询机构甲收款账户"
bearer_call GET /v1/institution/payout-accounts "$TOKEN5"
assert_status 200 "机构乙查询收款账户列表"
python3 - "$BODY_FILE" <<'PY' || fail "机构乙收款账户列表应为空"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("accounts") or []
assert len(items) == 0, items
PY
bearer_call POST /v1/institution/payout-accounts "$TOKEN5" \
  '{"account":{"channel":"wx_transfer","wx_app_id":"wx-app-b","wx_openid":"oOtherInstitutionOpenID","payee_name":"王五"}}'
assert_status 200 "机构乙创建收款账户"
PA5="$(json_field id)"
pass "机构端收款账户增删改查、默认切换与后台核验正常"

# 13. 赛事、返点比例、选手、归属与支付计佣
SEASON_ID="01920000-0000-7000-8000-00000000c111"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 机构域全流程赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事 E1"
E1="$(json_field id)"
http_call POST "/v1/events/${E1}/groups" '{"level":"U11","dance_type":"classical","quota":50}'
assert_status 200 "创建组别 G1"
G1="$(json_field id)"
http_call POST "/v1/events/${E1}/publish" '{}'
assert_status 200 "发布赛事 E1"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 机构乙隔离赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建赛事 E2"
E2="$(json_field id)"
http_call POST "/v1/events/${E2}/groups" '{"level":"U11","dance_type":"classical","quota":50}'
assert_status 200 "创建组别 G2"
G2="$(json_field id)"
http_call POST "/v1/events/${E2}/publish" '{}'
assert_status 200 "发布赛事 E2"

# 赛事专属返点比例
http_call PUT "/v1/events/${E1}/institution-rates/${I1}" '{"commission_rate":2500}'
assert_status 200 "设置机构甲赛事专属比例 2500"
http_call GET "/v1/events/${E1}/institution-rates/${I1}"
assert_status 200 "查询机构甲赛事专属比例"
assert_field commissionRate 2500 "赛事专属比例"
http_call GET "/v1/events/${E1}/institution-rates"
assert_status 200 "按赛事查询返点比例"
http_call GET "/v1/institutions/${I1}/event-rates"
assert_status 200 "按机构查询返点比例"
http_call PUT "/v1/events/${E1}/institution-rates/${I5}" '{"commission_rate":1500}'
assert_status 200 "设置临时返点比例"
http_call DELETE "/v1/events/${E1}/institution-rates/${I5}"
assert_status 200 "删除临时返点比例"

make_player() {
  local name="$1" idcard="$2"
  http_call POST /v1/players "{\"player\":{\"name\":\"${name}\",\"id_type\":\"id_card\"},\"id_card\":\"${idcard}\"}"
  assert_status 200 "创建选手 ${name}"
  json_field id
}
make_registration() {
  local event="$1" group="$2" player="$3"
  http_call POST /v1/registrations "{\"event_id\":\"${event}\",\"group_id\":\"${group}\",\"player_id\":\"${player}\"}"
  assert_status 200 "创建报名单"
  json_field id
}
make_order() {
  local reg="$1" amount="$2"
  http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${reg}\",\"name_snapshot\":\"报名费\",\"unit_price\":${amount},\"quantity\":1}]}"
  assert_status 200 "创建订单"
  json_field id
}
pay_order() {
  local order="$1" amount="$2" txid="$3"
  http_call POST /v1/payments/notify "{\"order_id\":\"${order}\",\"transaction_id\":\"${txid}\",\"amount\":${amount},\"status\":\"success\"}"
  assert_status 200 "支付订单 ${txid}"
}
assign_attr() {
  local event="$1" player="$2" inst="$3"
  http_call POST "/v1/events/${event}/players/${player}/institution-attribution" "{\"institution_id\":\"${inst}\"}"
  assert_status 200 "后台指定归属"
  json_field id
}

P1="$(make_player "收口选手甲" "110101201701014101")"
P2="$(make_player "收口选手乙" "110101201701014102")"
P3="$(make_player "收口选手丙" "110101201701014103")"
P4="$(make_player "收口选手丁" "110101201701014104")"
P5="$(make_player "收口选手戊" "110101201701014105")"
P6="$(make_player "收口选手己" "110101201701014106")"
P7="$(make_player "收口选手庚" "110101201701014107")"
R1="$(make_registration "$E1" "$G1" "$P1")"
R2="$(make_registration "$E1" "$G1" "$P2")"
R5="$(make_registration "$E1" "$G1" "$P5")"
R6="$(make_registration "$E2" "$G2" "$P6")"
R7="$(make_registration "$E1" "$G1" "$P7")"

# 归属：甲 -> 机构甲；己 -> 机构乙；戊 先乙后换机构甲再撤销
A1="$(assign_attr "$E1" "$P1" "$I1")"
A6="$(assign_attr "$E2" "$P6" "$I5")"
A5A="$(assign_attr "$E1" "$P5" "$I5")"
http_call PUT "/v1/events/${E1}/players/${P5}/institution-attribution" "{\"institution_id\":\"${I1}\",\"reason\":\"内部调整\"}"
assert_status 200 "后台更换归属机构"
A5B="$(json_field id)"
http_call POST "/v1/institution-attributions/${A5B}/revoke" '{"reason":"家长申请撤销"}'
assert_status 200 "后台撤销归属"
assert_field status revoked "撤销后归属状态"
A7="$(assign_attr "$E1" "$P7" "$I1")"

# 已支付订单与佣金计提
O1="$(make_order "$R1" 98000)"
pay_order "$O1" 98000 "4200011001"
O2="$(make_order "$R2" 50000)"
pay_order "$O2" 50000 "4200011002"
O7="$(make_order "$R7" 10000)"
pay_order "$O7" 10000 "4200011007"
O6="$(make_order "$R6" 40000)"
pay_order "$O6" 40000 "4200011006"

bearer_call GET "/v1/institution/commissions?order_id=${O1}" "$TOKEN1"
assert_status 200 "机构甲查询订单 O1 佣金"
C1="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1 and int(items[0]["commissionAmount"]) == 24500, items
assert items[0]["institutionId"] and items[0]["status"] == "pending", items
print(items[0]["id"])
PY
)"
bearer_call GET "/v1/institution/commissions?order_id=${O7}" "$TOKEN1"
assert_status 200 "机构甲查询订单 O7 佣金"
C7="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1 and int(items[0]["commissionAmount"]) == 2500, items
print(items[0]["id"])
PY
)"
bearer_call GET "/v1/institution/commissions?order_id=${O6}" "$TOKEN5"
assert_status 200 "机构乙查询订单 O6 佣金"
C6="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1 and int(items[0]["commissionAmount"]) == 4000, items
assert items[0]["institutionId"], items
print(items[0]["id"])
PY
)"
pass "赛事返点比例、归属指定/换机构/撤销与支付计佣正常"

# 14. 机构端申请学生（认领）：申请、列表、详情、取消、后台通过补建佣金、驳回
# 认领规则：仅已结束赛事可申请
sql_run "update events set status='finished' where id=?" "$E1"
bearer_call POST /v1/institution/claims "$TOKEN1" "{\"event_id\":\"${E1}\",\"player_name\":\"收口选手乙\",\"id_card\":\"110101201701014102\",\"id_type\":\"id_card\"}"
assert_status 200 "机构甲提交认领申请（乙）"
CLAIM2="$(json_field id)"
assert_field status pending "认领申请初始状态"
bearer_call POST /v1/institution/claims "$TOKEN1" "{\"event_id\":\"${E1}\",\"player_name\":\"收口选手丙\",\"id_card\":\"110101201701014103\",\"id_type\":\"id_card\"}"
assert_status 200 "机构甲提交认领申请（丙）"
CLAIM3="$(json_field id)"
bearer_call POST /v1/institution/claims "$TOKEN1" "{\"event_id\":\"${E1}\",\"player_name\":\"收口选手丁\",\"id_card\":\"110101201701014104\",\"id_type\":\"id_card\"}"
assert_status 200 "机构甲提交认领申请（丁）"
CLAIM4="$(json_field id)"
bearer_call GET /v1/institution/claims "$TOKEN1"
assert_status 200 "机构甲查询认领列表"
python3 - "$BODY_FILE" "$I1" <<'PY' || fail "机构甲认领列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("claims") or []
assert len(items) == 3 and all(x["institutionId"] == sys.argv[2] for x in items), items
PY
bearer_call GET "/v1/institution/claims/${CLAIM2}" "$TOKEN1"
assert_status 200 "机构甲查询认领详情"
assert_field id "$CLAIM2" "认领详情 ID"
bearer_call POST "/v1/institution/claims/${CLAIM3}/cancel" "$TOKEN1" '{}'
assert_status 200 "机构甲取消认领申请（丙）"
assert_field status canceled "取消后认领状态"
bearer_call GET "/v1/institution/claims/${CLAIM2}" "$TOKEN5"
assert_status 404 "机构乙越权查询机构甲认领"
assert_reason INSTITUTION_CLAIM_NOT_FOUND "机构乙越权查询机构甲认领"
bearer_call GET /v1/institution/claims "$TOKEN5"
assert_status 200 "机构乙查询认领列表"
python3 - "$BODY_FILE" <<'PY' || fail "机构乙认领列表应为空"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("claims") or []
assert len(items) == 0, items
PY
# 后台认领列表/详情/通过（通过后写归属并补建佣金）/驳回
jar_call "$JAR" GET "/v1/institution-claims?institution_id=${I1}"
assert_status 200 "后台按机构筛选认领列表"
python3 - "$BODY_FILE" <<'PY' || fail "后台认领列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("claims") or []
assert len(items) == 3, items
PY
jar_call "$JAR" GET "/v1/institution-claims/${CLAIM2}"
assert_status 200 "后台认领详情"
assert_field id "$CLAIM2" "后台认领详情 ID"
jar_call "$JAR" POST "/v1/institution-claims/${CLAIM2}/approve" '{}'
assert_status 200 "后台审核通过认领（乙）"
assert_field status approved "通过后认领状态"
python3 - "$BODY_FILE" "$ADMIN_ID" <<'PY' || fail "认领通过响应异常"
import json, sys
c = json.load(open(sys.argv[1], encoding="utf-8"))
assert c.get("reviewedByAdminId") == sys.argv[2] and c.get("reviewedAt"), c
PY
http_call GET "/v1/events/${E1}/players/${P2}/institution-attribution"
assert_status 200 "认领通过后查询归属"
A2="$(json_field id)"
assert_field source claim_approved "认领归属来源"
# O2 支付时无归属，认领通过应补建佣金 12500
bearer_call GET "/v1/institution/commissions?order_id=${O2}" "$TOKEN1"
assert_status 200 "查询认领补建佣金"
C2="$(python3 - "$BODY_FILE" "$A2" <<'PY'
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1, items
c = items[0]
assert c["attributionId"] == sys.argv[2], c
assert int(c["commissionAmount"]) == 12500 and c["status"] == "pending", c
print(c["id"])
PY
)"
jar_call "$JAR" POST "/v1/institution-claims/${CLAIM4}/reject" '{"reject_reason":"材料不符"}'
assert_status 200 "后台驳回认领（丁）"
assert_field status rejected "驳回后认领状态"
jar_call "$JAR" POST "/v1/institution-claims/${CLAIM4}/reject" '{"reject_reason":""}'
assert_status 400 "驳回原因为空"
assert_reason INVALID_INSTITUTION_CLAIM_PARAMETER "驳回原因为空"
# pending 机构提交认领应被拒绝
bearer_call POST /v1/institution/claims "$TOKEN3" "{\"event_id\":\"${E1}\",\"player_name\":\"收口选手乙\",\"id_card\":\"110101201701014102\",\"id_type\":\"id_card\"}"
assert_status 400 "pending 机构提交认领"
assert_reason INSTITUTION_NOT_ACTIVE "pending 机构提交认领"
pass "机构申请学生、取消、后台审核通过/驳回与补建佣金正常"

# 15. 我的归属查询与机构端佣金/余额/流水查询
bearer_call GET "/v1/institution/attributions?filter=event_id%3D%22${E1}%22" "$TOKEN1"
assert_status 200 "机构甲查询本机构归属列表（按赛事过滤）"
python3 - "$BODY_FILE" "$I1" "$E1" <<'PY' || fail "机构甲归属列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("attributions") or []
assert len(items) >= 2, items
for a in items:
    assert a["institutionId"] == sys.argv[2] and a["eventId"] == sys.argv[3], a
PY
bearer_call GET "/v1/institution/attributions/${A1}" "$TOKEN1"
assert_status 200 "机构甲查询本机构归属详情"
assert_field id "$A1" "本机构归属详情 ID"
bearer_call GET "/v1/institution/attributions/${A6}" "$TOKEN1"
assert_status 404 "机构甲越权查询机构乙归属"
assert_reason ATTRIBUTION_NOT_FOUND "机构甲越权查询机构乙归属"
bearer_call GET "/v1/institution/attributions/${A1}" "$TOKEN5"
assert_status 404 "机构乙越权查询机构甲归属"
assert_reason ATTRIBUTION_NOT_FOUND "机构乙越权查询机构甲归属"
bearer_call GET "/v1/institution/attributions?filter=institution_id%3D%22${I5}%22" "$TOKEN1"
assert_status 200 "机构甲尝试按他机构过滤归属"
python3 - "$BODY_FILE" <<'PY' || fail "越权过滤不应返回他机构数据"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("attributions") or []
assert len(items) == 0, items
PY

bearer_call GET /v1/institution/commissions "$TOKEN1"
assert_status 200 "机构甲查询本机构佣金列表"
python3 - "$BODY_FILE" "$I1" <<'PY' || fail "机构甲佣金列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 3 and all(x["institutionId"] == sys.argv[2] for x in items), items
PY
bearer_call GET "/v1/institution/commissions/${C1}" "$TOKEN1"
assert_status 200 "机构甲查询本机构佣金详情"
assert_field id "$C1" "本机构佣金详情 ID"
bearer_call GET "/v1/institution/commissions/${C6}" "$TOKEN1"
assert_status 404 "机构甲越权查询机构乙佣金"
assert_reason INSTITUTION_COMMISSION_NOT_FOUND "机构甲越权查询机构乙佣金"
bearer_call GET "/v1/institution/commissions/${C1}" "$TOKEN5"
assert_status 404 "机构乙越权查询机构甲佣金"
assert_reason INSTITUTION_COMMISSION_NOT_FOUND "机构乙越权查询机构甲佣金"
bearer_call GET "/v1/institution/commissions?filter=institution_id%3D%22${I5}%22" "$TOKEN1"
assert_status 200 "机构甲尝试按他机构过滤佣金"
python3 - "$BODY_FILE" <<'PY' || fail "越权过滤不应返回他机构佣金"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 0, items
PY
bearer_call GET /v1/institution/commissions "$TOKEN5"
assert_status 200 "机构乙查询本机构佣金列表"
python3 - "$BODY_FILE" "$I5" <<'PY' || fail "机构乙佣金列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 1 and items[0]["institutionId"] == sys.argv[2], items
PY

bearer_call GET /v1/institution/balance "$TOKEN1"
assert_status 200 "机构甲查询本机构余额"
python3 - "$BODY_FILE" "$I1" <<'PY' || fail "机构甲余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert b["institutionId"] == sys.argv[2], b
assert int(b["pendingAmount"]) == 39500 and int(b["availableAmount"]) == 0, b
PY
bearer_call GET /v1/institution/balance-logs "$TOKEN1"
assert_status 200 "机构甲查询本机构余额流水"
python3 - "$BODY_FILE" "$I1" <<'PY' || fail "机构甲余额流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 3 and all(l["institutionId"] == sys.argv[2] for l in logs), logs
assert all(l["type"] == "commission" for l in logs), logs
PY
bearer_call GET "/v1/institution/balance-logs?type=commission" "$TOKEN5"
assert_status 200 "机构乙查询本机构余额流水"
python3 - "$BODY_FILE" "$I5" <<'PY' || fail "机构乙余额流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1 and logs[0]["institutionId"] == sys.argv[2], logs
PY
bearer_call GET /v1/institution/balance "$TOKEN5"
assert_status 200 "机构乙查询本机构余额"
python3 - "$BODY_FILE" <<'PY' || fail "机构乙余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 4000 and int(b["availableAmount"]) == 0, b
PY
pass "机构端归属/佣金/余额/流水查询与跨机构隔离正常"

# 16. 后台佣金调整/结算/冲正与余额查询/adjust
jar_call "$JAR" POST "/v1/institution-commissions/${C7}/adjust" \
  '{"commission_amount":3000,"reason":"全流程人工调整","idempotency_key":"full-flow-adj-1"}'
assert_status 200 "后台调整 pending 佣金为 3000"
assert_field commissionAmount 3000 "调整后佣金金额"
# E1 标记 finished 且超过退款窗口后结算（E1 下 3 笔佣金：24500 + 12500 + 3000 = 40000）
sql_run "update events set status='finished', updated_at=? where id=?" "2020-01-01 00:00:00 +0000 UTC" "$E1"
jar_call "$JAR" POST /v1/institution-commissions/settle "{\"event_id\":\"${E1}\"}"
assert_status 200 "后台触发 E1 佣金结算"
assert_field settledCount 3 "结算佣金数量"
assert_field settledAmount 40000 "结算佣金金额"
jar_call "$JAR" GET "/v1/institution-balances/${I1}"
assert_status 200 "后台查询机构甲余额"
python3 - "$BODY_FILE" <<'PY' || fail "结算后机构甲余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 0 and int(b["availableAmount"]) == 40000, b
assert int(b["totalEarned"]) == 40000, b
PY
jar_call "$JAR" GET "/v1/institution-balances?filter=institution_id%3D%22${I1}%22"
assert_status 200 "后台余额列表筛选"
python3 - "$BODY_FILE" <<'PY' || fail "后台余额列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("balances") or []
assert len(items) == 1 and int(items[0]["availableAmount"]) == 40000, items
PY
jar_call "$JAR" POST "/v1/institution-commissions/${C2}/reverse" \
  '{"amount":2500,"reason":"全流程人工冲正","idempotency_key":"full-flow-rev-1"}'
assert_status 200 "后台部分冲正已结算佣金"
assert_field status partially_reversed "冲正后佣金状态"
assert_field reversedAmount 2500 "冲正后已冲正金额"
jar_call "$JAR" GET "/v1/institution-commissions/${C2}"
assert_status 200 "后台查询佣金详情"
assert_field reversedAmount 2500 "佣金详情已冲正金额"
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=commission_reverse"
assert_status 200 "后台查询 commission_reverse 流水"
jar_call "$JAR" POST "/v1/institution-balances/${I1}/adjust" \
  '{"available_delta":5000,"remark":"全流程活动补贴"}'
assert_status 200 "后台调整机构甲可提现余额 +5000"
jar_call "$JAR" GET "/v1/institution-balance-logs?institution_id=${I1}&type=adjust"
assert_status 200 "后台查询 adjust 流水"
bearer_call GET /v1/institution/balance "$TOKEN1"
assert_status 200 "机构甲查询调账后余额"
python3 - "$BODY_FILE" <<'PY' || fail "机构甲调账后余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 0 and int(b["availableAmount"]) == 42500, b
assert int(b["totalEarned"]) == 37500, b
PY
bearer_call GET "/v1/institution/balance-logs?type=settle" "$TOKEN1"
assert_status 200 "机构甲查询 settle 流水"
python3 - "$BODY_FILE" <<'PY' || fail "机构甲 settle 流水异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 3, logs
PY
pass "后台佣金调整/结算/冲正与余额查询/adjust 正常"

# 17. 机构提现全流程：提交、幂等、余额不足、列表/详情、后台审核/驳回/打款
sql_run "insert or replace into settings (key, value, created_at, updated_at) values (?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)" "withdrawal_fee" "200"
bearer_call POST /v1/institution/withdrawals "$TOKEN1" '{"amount":5000,"request_id":"full-flow-wd-1","remark":"全流程提现"}'
assert_status 200 "机构甲提交提现 W1"
W1="$(json_field id)"
python3 - "$BODY_FILE" "$I1" <<'PY' || fail "提现 W1 响应异常"
import json, sys
w = json.load(open(sys.argv[1], encoding="utf-8"))
assert w["institutionId"] == sys.argv[2] and w["status"] == "pending", w
assert int(w["amount"]) == 5000 and int(w["fee"]) == 200 and int(w["actualAmount"]) == 4800, w
assert w["payoutChannel"] == "wx_transfer" and w["withdrawalNo"].startswith("WD"), w
PY
bearer_call POST /v1/institution/withdrawals "$TOKEN1" '{"amount":5000,"request_id":"full-flow-wd-1","remark":"全流程提现"}'
assert_status 200 "提现 request_id 幂等重放"
assert_field id "$W1" "幂等重放返回同一提现单"
bearer_call POST /v1/institution/withdrawals "$TOKEN1" '{"amount":999999,"request_id":"full-flow-wd-over"}'
assert_status 400 "提现金额超过可提现余额"
assert_reason INSTITUTION_BALANCE_INSUFFICIENT "提现金额超过可提现余额"
bearer_call GET /v1/institution/withdrawals "$TOKEN1"
assert_status 200 "机构甲查询提现列表"
python3 - "$BODY_FILE" <<'PY' || fail "机构甲提现列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("withdrawals") or []
assert len(items) == 1, items
PY
bearer_call GET "/v1/institution/withdrawals/${W1}" "$TOKEN1"
assert_status 200 "机构甲查询提现详情"
assert_field id "$W1" "机构甲提现详情 ID"
bearer_call GET "/v1/institution/withdrawals/${W1}" "$TOKEN5"
assert_status 404 "机构乙越权查询机构甲提现"
assert_reason INSTITUTION_WITHDRAWAL_NOT_FOUND "机构乙越权查询机构甲提现"
bearer_call GET /v1/institution/withdrawals "$TOKEN5"
assert_status 200 "机构乙查询提现列表"
python3 - "$BODY_FILE" <<'PY' || fail "机构乙提现列表应为空"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("withdrawals") or []
assert len(items) == 0, items
PY
# 第二笔提现用于后台驳回
bearer_call POST /v1/institution/withdrawals "$TOKEN1" '{"amount":1000,"request_id":"full-flow-wd-2"}'
assert_status 200 "机构甲提交提现 W2"
W2="$(json_field id)"
jar_call "$JAR" GET "/v1/institution-withdrawals?institution_id=${I1}"
assert_status 200 "后台按机构查询提现列表"
python3 - "$BODY_FILE" <<'PY' || fail "后台提现列表异常"
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("withdrawals") or []
assert len(items) == 2, items
PY
jar_call "$JAR" GET "/v1/institution-withdrawals/${W1}"
assert_status 200 "后台查询提现详情"
assert_field id "$W1" "后台提现详情 ID"
jar_call "$JAR" POST "/v1/institution-withdrawals/${W2}/reject" '{"reject_reason":"测试驳回"}'
assert_status 200 "后台驳回提现 W2"
assert_field status rejected "驳回后提现状态"
jar_call "$JAR" POST "/v1/institution-withdrawals/${W1}/approve" '{}'
assert_status 200 "后台同意提现 W1"
jar_call "$JAR" POST "/v1/institution-withdrawals/${W1}/pay" '{}'
assert_status 200 "后台打款 W1"
assert_field status paid "打款后提现状态"
bearer_call GET /v1/institution/balance "$TOKEN1"
assert_status 200 "机构甲查询提现后余额"
python3 - "$BODY_FILE" <<'PY' || fail "提现后机构甲余额异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(b["pendingAmount"]) == 0 and int(b["availableAmount"]) == 37500, b
assert int(b["withdrawingAmount"]) == 0 and int(b["totalWithdrawn"]) == 4800, b
PY
bearer_call GET "/v1/institution/balance-logs?type=withdraw_success" "$TOKEN1"
assert_status 200 "机构甲查询提现成功流水"
python3 - "$BODY_FILE" "$W1" <<'PY_DATA'
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
l = logs[0]
assert int(l["amount"]) == 5000 and l["idempotencyKey"] == "withdraw_success:" + sys.argv[2], l
PY_DATA
pass "机构提现提交、幂等、驳回、审批与打款全流程正常"

# 18. 管理员角色矩阵（cs 无机构域管理权限；staff 只读接口可用）与 pending 机构收口
for path in "/v1/institution-accounts" "/v1/payout-accounts" "/v1/institution-claims" \
  "/v1/events/${E1}/institution-rates" "/v1/institution-attributions" \
  "/v1/institution-commissions" "/v1/institution-balances" "/v1/institution-balance-logs" \
  "/v1/institution-withdrawals"; do
  jar_call "$CS_JAR" GET "$path"
  assert_status 403 "客服只读访问机构域后台接口 ${path}"
  assert_reason PERMISSION_DENIED "客服只读访问机构域后台接口 ${path}"
done
jar_call "$CS_JAR" POST "/v1/payout-accounts/${PA1}/verify" '{"verified":true}'
assert_status 403 "客服核验收款账户"
assert_reason PERMISSION_DENIED "客服核验收款账户"
jar_call "$CS_JAR" POST "/v1/institution-claims/${CLAIM2}/approve" '{}'
assert_status 403 "客服审核认领"
assert_reason PERMISSION_DENIED "客服审核认领"
jar_call "$CS_JAR" PUT "/v1/events/${E1}/institution-rates/${I1}" '{"commission_rate":1000}'
assert_status 403 "客服设置返点比例"
assert_reason PERMISSION_DENIED "客服设置返点比例"
jar_call "$CS_JAR" POST "/v1/events/${E1}/players/${P1}/institution-attribution" "{\"institution_id\":\"${I1}\"}"
assert_status 403 "客服指定归属"
assert_reason PERMISSION_DENIED "客服指定归属"
jar_call "$CS_JAR" POST /v1/institution-commissions/settle '{}'
assert_status 403 "客服触发佣金结算"
assert_reason PERMISSION_DENIED "客服触发佣金结算"
jar_call "$CS_JAR" POST "/v1/institution-commissions/${C1}/reverse" '{"amount":1,"reason":"x"}'
assert_status 403 "客服冲正佣金"
assert_reason PERMISSION_DENIED "客服冲正佣金"
jar_call "$CS_JAR" POST "/v1/institution-balances/${I1}/adjust" '{"available_delta":1,"remark":"x"}'
assert_status 403 "客服调账"
assert_reason PERMISSION_DENIED "客服调账"
jar_call "$CS_JAR" POST "/v1/institution-withdrawals/${W1}/approve" '{}'
assert_status 403 "客服同意提现"
assert_reason PERMISSION_DENIED "客服同意提现"
jar_call "$CS_JAR" GET /v1/refund-tickets
assert_status 200 "客服可只读访问 staff 退款工单接口"

# 机构 token 不能访问后台管理接口
for path in "/v1/institution-accounts" "/v1/institution-claims" "/v1/institution-commissions" \
  "/v1/institution-balances" "/v1/institution-withdrawals"; do
  bearer_call GET "$path" "$TOKEN1"
  assert_status 401 "机构 token 访问后台 ${path}"
done
bearer_call POST /v1/institution-commissions/settle "$TOKEN1" '{}'
assert_status 401 "机构 token 触发后台佣金结算"
# 管理员 cookie 不能访问机构端接口
for path in "/v1/institution/auth/current" "/v1/institution/claims" "/v1/institution/attributions" \
  "/v1/institution/commissions" "/v1/institution/balance" "/v1/institution/withdrawals" \
  "/v1/institution/payout-accounts"; do
  http_call GET "$path" "" 1
  assert_status 401 "管理员 cookie 访问机构端 ${path}"
done

# pending 机构：只读接口正常（空数据/零余额），业务写操作被拒绝
bearer_call GET /v1/institution/auth/current "$TOKEN3"
assert_status 200 "pending 机构查询当前身份"
bearer_call GET /v1/institution/balance "$TOKEN3"
assert_status 200 "pending 机构查询余额（零值）"
python3 - "$BODY_FILE" "$I3" <<'PY_DATA'
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert b["institutionId"] == sys.argv[2], b
assert int(b.get("pendingAmount", 0)) == 0 and int(b.get("availableAmount", 0)) == 0, b
PY_DATA
bearer_call GET /v1/institution/commissions "$TOKEN3"
assert_status 200 "pending 机构查询佣金（空）"
python3 - "$BODY_FILE" <<'PY_DATA'
import json, sys
items = json.load(open(sys.argv[1], encoding="utf-8")).get("commissions") or []
assert len(items) == 0, items
PY_DATA
bearer_call GET /v1/institution/attributions "$TOKEN3"
assert_status 200 "pending 机构查询归属（空）"
bearer_call GET /v1/institution/payout-accounts "$TOKEN3"
assert_status 200 "pending 机构查询收款账户（空）"
bearer_call GET /v1/institution/withdrawals "$TOKEN3"
assert_status 200 "pending 机构查询提现（空）"
bearer_call POST /v1/institution/payout-accounts "$TOKEN3" \
  '{"account":{"channel":"wx_transfer","wx_app_id":"wx-p","wx_openid":"oPendingOpenID123","payee_name":"张三"}}'
assert_status 400 "pending 机构创建收款账户"
assert_reason INSTITUTION_NOT_ACTIVE "pending 机构创建收款账户"
bearer_call POST /v1/institution/withdrawals "$TOKEN3" '{"amount":100}'
assert_status 400 "pending 机构提交提现"
assert_reason INSTITUTION_NOT_ACTIVE "pending 机构提交提现"

# 机构登出（审计留痕；token 无状态仍可读取）
bearer_call POST /v1/institution/auth/logout "$TOKEN1" '{}'
assert_status 200 "机构甲登出"
pass "管理员角色矩阵、交叉身份隔离与 pending 机构收口正常"

# 19. 全流程数据与审计日志最终校验
python3 - "$DB_FILE" "$ADMIN_ID" "$I1" "$I5" "$E1" "$E2" \
  "$C1" "$C2" "$C7" "$C6" "$W1" "$W2" "$PA1" "$PB1" "$PA5" \
  "$A1" "$A2" "$A6" "$A5A" "$A5B" "$CLAIM2" "$CLAIM3" "$CLAIM4" "$A7" <<'PY_DATA' || fail "T11 全流程落库/审计校验失败"
import json, sqlite3, sys
(db, admin_id, i1, i5, e1, e2, c1, c2, c7, c6, w1, w2, pa1, pb1, pa5,
 a1, a2, a6, a5a, a5b, claim2, claim3, claim4, a7) = sys.argv[1:25]
con = sqlite3.connect(db)

assert con.execute("select count(*) from institutions").fetchone()[0] == 5
acct_rows = con.execute("select id, institution_id, status from institution_accounts").fetchall()
assert len(acct_rows) == 4, acct_rows
assert sorted(r[2] for r in acct_rows) == ["active", "active", "active", "disabled"], acct_rows

payouts = {r[0]: r for r in con.execute(
    "select id, institution_id, channel, payee_name, verified, is_default, status from institution_payout_accounts")}
assert set(payouts) == {pa1, pb1, pa5}, payouts.keys()
assert payouts[pa1][1:] == (i1, "wx_transfer", "张三丰", 1, 1, "active"), payouts[pa1]
assert payouts[pb1][1:] == (i1, "bank_transfer", "李四", 1, 0, "disabled"), payouts[pb1]
assert payouts[pa5][1:] == (i5, "wx_transfer", "王五", 0, 0, "active"), payouts[pa5]

claims = {r[0]: r for r in con.execute(
    "select id, institution_id, status, reject_reason from institution_student_claims")}
assert set(claims) == {claim2, claim3, claim4}, claims.keys()
assert claims[claim2][1:] == (i1, "approved", None), claims[claim2]
assert claims[claim3][1:] == (i1, "canceled", None), claims[claim3]
assert claims[claim4][1:] == (i1, "rejected", "材料不符"), claims[claim4]

attrs = {r[0]: r for r in con.execute(
    "select id, event_id, institution_id, source, status from event_student_institutions")}
assert set(attrs) == {a1, a2, a6, a5a, a5b, a7}, attrs.keys()
assert attrs[a1][1:] == (e1, i1, "admin", "active"), attrs[a1]
assert attrs[a7][1:] == (e1, i1, "admin", "active"), attrs[a7]
assert attrs[a2][1:] == (e1, i1, "claim_approved", "active"), attrs[a2]
assert attrs[a6][1:] == (e2, i5, "admin", "active"), attrs[a6]
assert attrs[a5a][1:] == (e1, i5, "admin", "revoked"), attrs[a5a]
assert attrs[a5b][1:] == (e1, i1, "admin", "revoked"), attrs[a5b]

commissions = {r[0]: r for r in con.execute(
    "select id, institution_id, event_id, base_amount, commission_rate, commission_amount, reversed_amount, status "
    "from institution_commissions")}
assert set(commissions) == {c1, c2, c7, c6}, commissions.keys()
assert commissions[c1] == (c1, i1, e1, 98000, 2500, 24500, 0, "settled"), commissions[c1]
assert commissions[c2] == (c2, i1, e1, 50000, 2500, 12500, 2500, "partially_reversed"), commissions[c2]
assert commissions[c7] == (c7, i1, e1, 10000, 2500, 3000, 0, "settled"), commissions[c7]
assert commissions[c6] == (c6, i5, e2, 40000, 1000, 4000, 0, "pending"), commissions[c6]

bals = {r[0]: r for r in con.execute(
    "select institution_id, pending_amount, available_amount, withdrawing_amount, total_earned, total_withdrawn "
    "from institution_balances")}
assert bals[i1][1:] == (0, 37500, 0, 37500, 4800), bals[i1]
assert bals[i5][1:] == (4000, 0, 0, 0, 0), bals[i5]
logs = con.execute(
    "select institution_id, type, amount, pending_before, pending_after, available_before, available_after, "
    "withdrawing_before, withdrawing_after, idempotency_key from institution_balance_logs order by rowid asc").fetchall()
i1_logs = [r for r in logs if r[0] == i1]
i5_logs = [r for r in logs if r[0] == i5]
assert len(i1_logs) == 13 and len(i5_logs) == 1, (len(i1_logs), len(i5_logs))
pb = ab = wb = 0
for r in i1_logs:
    assert r[3] == pb and r[5] == ab and r[7] == wb, (r, pb, ab, wb)
    pb, ab, wb = r[4], r[6], r[8]
assert (pb, ab, wb) == (0, 37500, 0), (pb, ab, wb)
keys = {r[9] for r in logs}
assert len(keys) == len(logs)
for key in ("commission:" + c1, "commission:" + c2, "settle:" + c1, "settle:" + c2,
            "commission_reverse:" + c2 + ":manual:full-flow-rev-1",
            "commission_adjust:" + c7 + ":manual:full-flow-adj-1",
            "withdraw_freeze:" + w1, "withdraw_success:" + w1,
            "withdraw_freeze:" + w2, "withdraw_unfreeze:" + w2):
    assert key in keys, (key, list(keys))

withdrawals = {r[0]: r for r in con.execute(
    "select id, institution_id, amount, fee, actual_amount, status, attempts, wx_transfer_id, reject_reason "
    "from institution_withdrawals")}
assert set(withdrawals) == {w1, w2}, withdrawals.keys()
w1_row = withdrawals[w1]
assert w1_row[1:6] == (i1, 5000, 200, 4800, "paid"), w1_row
assert w1_row[6] == 1 and w1_row[7].startswith("mock-transfer-") and w1_row[8] is None, w1_row
assert withdrawals[w2][1:] == (i1, 1000, 200, 800, "rejected", 0, None, "测试驳回"), withdrawals[w2]

audit_rows = con.execute(
    "select admin_id, action, target_type, target_id, detail from admin_logs").fetchall()
actions = {}
for r in audit_rows:
    actions.setdefault(r[1], []).append(r)
required = {
    "institution.account.login", "institution.account.logout",
    "institution.payout_account.create", "institution.payout_account.update",
    "institution.payout_account.set_default", "institution.payout_account.disable",
    "admin.institution_payout_account.verify",
    "institution.claim.apply", "institution.claim.cancel",
    "admin.institution_claim.approve", "admin.institution_claim.reject",
    "admin.institution_attribution.assign", "admin.institution_attribution.change",
    "admin.institution_attribution.revoke",
    "admin.institution_rate.set", "admin.institution_rate.delete",
    "admin.institution_commission.adjust", "admin.institution_commission.settle",
    "admin.institution_commission.reverse",
    "admin.institution_balance.adjust",
    "institution.withdrawal.create", "admin.institution_withdrawal.approve",
    "admin.institution_withdrawal.reject", "admin.institution_withdrawal.pay",
    "admin.institution.create", "admin.institution.status",
}
missing = required - set(actions)
assert not missing, missing
for action, rows in actions.items():
    for r in rows:
        if action.startswith("admin.institution"):
            assert r[0] == admin_id, (action, r)
        elif action.startswith("institution.") or action.startswith("institution_"):
            if action in ("institution.account.login", "institution.account.logout"):
                continue
            assert r[0] is None, (action, r)
        if r[4]:
            assert "Init@12345" not in r[4], r
            assert "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o" not in r[4], (action, r[4])
            assert "6222021234567890123" not in r[4], (action, r[4])
            assert "110101201701014102" not in r[4], (action, r[4])
PY_DATA
pass "T11 全流程数据落库、余额流水连续性与审计覆盖校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"

