#!/usr/bin/env bash
# 小程序资料接口（T28）流程测试脚本
# 覆盖：/v1/miniapp 用户 Bearer 鉴权边界 -> 本人/非本人隔离（不泄露存在性） ->
#       文本资料局部更新/清空/校验/敏感词过滤 -> 状态与截止只读限制 ->
#       照片与音频 PUT/POST 上传、替换、静态访问、旧文件清理、uploaded_by_user_id ->
#       完成度实时计算与数据库落库断言。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18128}"
GRPC_PORT="${GRPC_PORT:-19128}"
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
UPLOAD_DIR="$TMP_DIR/uploads"
CONF_DIR="$TMP_DIR/conf"
mkdir -p "$CONF_DIR" "$UPLOAD_DIR"
cat > "$CONF_DIR/config.yaml" <<EOF
server:
  http:
    addr: 127.0.0.1:${HTTP_PORT}
    timeout: 10s
  grpc:
    addr: 127.0.0.1:${GRPC_PORT}
    timeout: 10s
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
    tail -40 "$TMP_DIR/server.log" >&2
  fi
  exit 1
}
pass() {
  pass_count=$((pass_count + 1))
  echo "PASS: $*"
}

HTTP_STATUS=""
# 管理员请求（cookie）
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

# 小程序用户请求：$1=method $2=path $3=token $4=data
bearer_call() {
  local method="$1" path="$2" token="$3" data="${4:-}"
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -H 'Accept: application/protojson' -H 'Content-Type: application/json' \
    -H "Authorization: Bearer ${token}")
  if [[ -n "$data" ]]; then
    args+=(--data "$data")
  fi
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "请求失败 ${method} ${path}"
}

# 上传文件：$1=method $2=token $3=reg $4=kind $5=file $6=filename
bearer_upload() {
  local method="$1" token="$2" reg="$3" kind="$4" file="$5" filename="$6"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -H 'Accept: application/protojson' -H "Authorization: Bearer ${token}" \
    -F "${kind}=@${file};filename=${filename}" \
    "${BASE}/v1/miniapp/registrations/${reg}/materials/${kind}")" || fail "上传失败 ${method} ${kind}"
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

db_set_setting() {
  python3 - "$DB_FILE" "$1" "$2" <<'PY'
import sqlite3, sys
db, key, value = sys.argv[1:4]
con = sqlite3.connect(db, timeout=5)
con.execute(
    "INSERT INTO settings(key, value, created_at, updated_at) VALUES (?, ?, '2027-01-01T00:00:00Z', '2027-01-01T00:00:00Z') "
    "ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at",
    (key, value),
)
con.commit()
con.close()
PY
}

db_del_setting() {
  python3 - "$DB_FILE" "$1" <<'PY'
import sqlite3, sys
db, key = sys.argv[1:3]
con = sqlite3.connect(db, timeout=5)
con.execute("DELETE FROM settings WHERE key = ?", (key,))
con.commit()
con.close()
PY
}

# 1. 构建并启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
UWUM_UPLOAD_DIR="$UPLOAD_DIR" WECHAT_AUTH_MOCK=1 WECHAT_MP_APPID=wxmockapp \
  WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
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

# 2. 管理员登录与小程序用户准备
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

http_call POST /v1/auth/wx-login '{"code":"mock:openid-mat-1:union-mat-1","nickname":"资料用户1"}' 0
assert_status 200 "用户1登录"
USER1_TOKEN="$(json_path token)"
USER1_ID="$(json_path user.id)"
http_call POST /v1/auth/wx-login '{"code":"mock:openid-mat-2:union-mat-2","nickname":"资料用户2"}' 0
assert_status 200 "用户2登录"
USER2_TOKEN="$(json_path token)"
USER2_ID="$(json_path user.id)"
[[ -n "$USER1_TOKEN" && -n "$USER1_ID" && -n "$USER2_TOKEN" && -n "$USER2_ID" ]] || fail "用户登录响应异常"
pass "管理员与小程序用户准备完成"

# 3. 赛季/赛事/组别准备
http_call POST /v1/seasons '{"season":{"name":"2027 资料赛季"}}'
assert_status 200 "创建赛季"
SEASON_ID="$(json_path id)"
http_call POST "/v1/seasons/${SEASON_ID}/activate" '{}'
assert_status 200 "激活赛季"

event_body() {
  python3 - "$SEASON_ID" "$1" <<'PY'
import datetime, json, sys
season_id, name = sys.argv[1:3]
now = datetime.datetime.now(datetime.timezone.utc)
fmt = lambda d: d.isoformat().replace("+00:00", "Z")
reg_start = now - datetime.timedelta(hours=1)
reg_end = now + datetime.timedelta(hours=240)
lottery = reg_end + datetime.timedelta(hours=24)
material = reg_end + datetime.timedelta(hours=240)
start = reg_end + datetime.timedelta(hours=360)
print(json.dumps({"event": {
    "season_id": season_id,
    "name": name,
    "level": "grade_a",
    "city": "上海",
    "venue": "上海国际舞蹈中心",
    "event_date": fmt(start + datetime.timedelta(hours=12)),
    "fee": 98000,
    "reg_start_at": fmt(reg_start),
    "reg_end_at": fmt(reg_end),
    "lottery_at": fmt(lottery),
    "material_check_at": fmt(material),
    "start_at": fmt(start),
}}, ensure_ascii=False))
PY
}

http_call POST /v1/events "$(event_body "2027 小程序资料测试赛")"
assert_status 200 "创建赛事"
EVENT_ID="$(json_path id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建组别"
GROUP_ID="$(json_path id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"
pass "赛季/赛事/组别准备完成"

# 4. 用户提交报名（待支付 -> 支付回调激活）
REG_BODY="{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"dance_type\":\"classical\",\"player_name\":\"资料选手\",\"id_type\":\"id_card\",\"id_card_no\":\"110101201601011234\",\"contact_phone\":\"13900001111\",\"request_id\":\"mat-req-1\"}"
bearer_call POST /v1/miniapp/registrations "$USER1_TOKEN" "$REG_BODY"
assert_status 200 "用户1提交报名"
REG_ID="$(json_path registration.registrationId)"
ORDER_ID="$(json_path order.orderId)"
PLAYER_NO="$(json_path registration.playerNo)"
[[ -n "$REG_ID" && -n "$ORDER_ID" && -n "$PLAYER_NO" ]] || fail "报名响应缺少 registrationId/orderId/playerNo"

# 未支付（pending_payment）状态：任何资料修改都拒绝
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" '{"program_name":"节目"}'
assert_status 400 "待支付报名更新文本"
assert_reason INVALID_MATERIAL_STATUS "待支付报名更新文本"
pass "待支付报名资料修改被拒绝"

# 支付成功回调：订单 paid + 报名单 active
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER_ID}\",\"transaction_id\":\"4200002801\",\"amount\":98000,\"status\":\"success\",\"raw_callback\":\"{\\\"trade_state\\\":\\\"SUCCESS\\\"}\"}"
assert_status 200 "支付成功回调"
http_call GET "/v1/registrations/${REG_ID}"
assert_status 200 "确认报名状态"
assert_field status active "报名单已激活"
pass "报名单激活为 active"

# 5. 鉴权边界：无 token 401 / 管理员 token 403 / 管理员 cookie 401
bearer_call GET "/v1/miniapp/registrations/${REG_ID}/materials" "" ""
assert_status 401 "无 token 读取资料"
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$ADMIN_TOKEN" '{"program_name":"x"}'
assert_status 403 "管理员 token 访问小程序接口"
assert_reason PERMISSION_DENIED "管理员 token 访问小程序接口"
http_call GET "/v1/miniapp/registrations/${REG_ID}/materials" "" 1
assert_status 401 "管理员 cookie 访问小程序资料接口"
bearer_call GET "/v1/miniapp/registrations/${REG_ID}/materials" "invalid.token.value" ""
assert_status 401 "非法 token 访问小程序资料接口"
pass "小程序用户接口鉴权边界正常"

# 6. 本人读取初始快照与完成度
bearer_call GET "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" ""
assert_status 200 "本人读取资料快照"
assert_field registrationId "$REG_ID" "快照报名 ID"
assert_field contactPhone 13900001111 "初始联系电话"
assert_field readonly false "未截止不只读"
python3 - "$BODY_FILE" <<'PY' || fail "初始资料完成度异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
st = d.get("materialStatus") or {}
assert st.get("total") == 8, st
assert st.get("completed") == 1, st
assert st.get("missing") == ["photo", "audio", "program_name", "teacher_name", "express_address", "work_intro", "special_req"], st
assert not d.get("photo") and not d.get("audio"), d
assert d.get("materialDeadline"), d
PY
pass "本人初始资料快照与完成度正常（1/8）"

# 7. 非本人隔离：读写上传均按不存在（404）处理
bearer_call GET "/v1/miniapp/registrations/${REG_ID}/materials" "$USER2_TOKEN" ""
assert_status 404 "非本人读取资料"
assert_reason REGISTRATION_NOT_FOUND "非本人读取资料"
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER2_TOKEN" '{"program_name":"越权节目"}'
assert_status 404 "非本人更新文本"
assert_reason REGISTRATION_NOT_FOUND "非本人更新文本"
pass "非本人文本读写隔离正常"

# 8. 文本资料局部更新/清空/校验
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" '{"program_name":" 春闺梦 ","teacher_name":"王老师"}'
assert_status 200 "本人更新文本资料"
assert_field programName 春闺梦 "节目名去空白"
assert_field teacherName 王老师 "指导教师"
assert_field contactPhone 13900001111 "未提交电话不变"
python3 - "$BODY_FILE" <<'PY' || fail "更新后完成度异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
st = d.get("materialStatus") or {}
assert st.get("completed") == 3, st
assert st.get("missing") == ["photo", "audio", "express_address", "work_intro", "special_req"], st
PY
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" '{"express_address":"上海市徐汇区","work_intro":"作品说明","special_req":"需要道具"}'
assert_status 200 "补全文本资料"
python3 - "$BODY_FILE" <<'PY' || fail "补全文本后完成度异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("programName") == "春闺梦" and d.get("teacherName") == "王老师", d
st = d.get("materialStatus") or {}
assert st.get("completed") == 6, st
assert st.get("missing") == ["photo", "audio"], st
PY

# 空串清空字段
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" '{"program_name":""}'
assert_status 200 "清空节目名"
python3 - "$BODY_FILE" <<'PY' || fail "空串清空字段异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("programName") in (None, ""), d
assert d.get("teacherName") == "王老师", d
st = d.get("materialStatus") or {}
assert st.get("completed") == 5, st
assert "program_name" in (st.get("missing") or []), st
PY

# 恢复节目名
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" '{"program_name":"春闺梦"}'
assert_status 200 "恢复节目名"
UPDATED_2="$(json_path updatedAt)"

# 空请求不写库、不刷新 updated_at
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" '{}'
assert_status 200 "空更新返回当前快照"
assert_field updatedAt "$UPDATED_2" "空更新不应刷新 updated_at"
assert_field programName 春闺梦 "空更新保留原值"

# 参数与格式校验
LONG_PROGRAM="$(python3 -c 'print("字"*51)')"
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" "{\"program_name\":\"${LONG_PROGRAM}\"}"
assert_status 400 "节目名超长"
assert_reason INVALID_MATERIAL_PARAMETER "节目名超长"
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" '{"contact_phone":"12345"}'
assert_status 400 "手机号非法"
assert_reason INVALID_MATERIAL_PARAMETER "手机号非法"
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" 'not-json'
assert_status 400 "请求体不是合法 JSON"
assert_reason INVALID_MATERIAL_PARAMETER "请求体不是合法 JSON"
bearer_call PUT "/v1/miniapp/registrations/not-a-uuid/materials" "$USER1_TOKEN" '{"program_name":"x"}'
assert_status 400 "非法报名 ID"
assert_reason INVALID_REGISTRATION_ID "非法报名 ID"

# 敏感词过滤（T35 配置复用）
db_set_setting sensitive_words '["禁词","banned"]'
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" '{"program_name":"这是禁词节目"}'
assert_status 400 "命中敏感词"
assert_reason MATERIAL_CONTAINS_SENSITIVE_WORD "命中敏感词"
bearer_call GET "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" ""
assert_field programName 春闺梦 "敏感词命中不应覆盖原值"
db_del_setting sensitive_words
pass "本人文本资料更新/清空/校验/敏感词过滤正常"

# 9. 生成测试媒体文件
PHOTO1="$TMP_DIR/photo1.png"
PHOTO2="$TMP_DIR/photo2.png"
BAD_JPG="$TMP_DIR/bad.jpg"
BAD_PNG="$TMP_DIR/bad.png"
AUDIO1="$TMP_DIR/dance1.mp3"
AUDIO2="$TMP_DIR/dance2.mp3"
BAD_MP3="$TMP_DIR/bad.mp3"
python3 - "$PHOTO1" "$PHOTO2" "$BAD_JPG" "$BAD_PNG" "$AUDIO1" "$AUDIO2" "$BAD_MP3" <<'PY'
import struct, sys, zlib

def make_png(path, w, h, rgb):
    raw = b"".join(b"\x00" + bytes(rgb) * w for _ in range(h))
    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data) & 0xffffffff)
    png = (b"\x89PNG\r\n\x1a\n"
           + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0))
           + chunk(b"IDAT", zlib.compress(raw))
           + chunk(b"IEND", b""))
    with open(path, "wb") as f:
        f.write(png)

def make_mp3(path, frames):
    frame = bytearray(417)
    frame[0:4] = bytes([0xFF, 0xFB, 0x90, 0x00])
    with open(path, "wb") as f:
        for _ in range(frames):
            f.write(frame)

photo1, photo2, bad_jpg, bad_png, audio1, audio2, bad_mp3 = sys.argv[1:8]
make_png(photo1, 64, 48, (200, 30, 30))
make_png(photo2, 80, 60, (30, 30, 200))
with open(bad_jpg, "wb") as f:
    f.write(open(photo1, "rb").read())
with open(bad_png, "wb") as f:
    f.write(b"this is not an image")
make_mp3(audio1, 10)
make_mp3(audio2, 12)
with open(bad_mp3, "wb") as f:
    f.write(b"not an mp3 file")
PY
pass "测试媒体文件生成完成"

# 10. 照片上传 / 静态访问 / 覆盖替换（PUT 与 POST）
bearer_upload PUT "$USER1_TOKEN" "$REG_ID" photo "$PHOTO1" id1.png
assert_status 200 "PUT 上传证件照"
PHOTO1_PATH="$(python3 - "$BODY_FILE" "$USER1_ID" "$EVENT_ID" "$PLAYER_NO" "$PHOTO1" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
user_id, event_id, player_no, src = sys.argv[2:6]
p = d.get("photo") or {}
assert p.get("kind") == "photo", p
assert p.get("status") == "active", p
assert p.get("originalName") == "id1.png", p
assert p.get("mimeType") == "image/png", p
assert p.get("uploadedByUserId") == user_id, p
assert not p.get("uploadedByAdminId"), p
assert p.get("url") == "/static/" + p.get("path"), p
assert p.get("path", "").startswith(f"materials/{event_id}/{player_no}/"), p
assert int(p.get("sizeBytes")) == len(open(src, "rb").read()), p
st = d.get("materialStatus") or {}
assert st.get("completed") == 7, st
assert st.get("missing") == ["audio"], st
print(p["path"])
PY
)" || fail "上传照片响应异常"
echo "photo1 path=${PHOTO1_PATH}"
HTTP_STATUS="$(curl -sS -o "$TMP_DIR/dl_photo1" -w '%{http_code}' "${BASE}/static/${PHOTO1_PATH}")"
[[ "$HTTP_STATUS" == "200" ]] || fail "静态访问证件照失败: HTTP ${HTTP_STATUS}"
cmp -s "$PHOTO1" "$TMP_DIR/dl_photo1" || fail "证件照静态内容不一致"
AVATAR_FILES="$(find "$UPLOAD_DIR/avatars/${PLAYER_NO}" -type f 2>/dev/null | wc -l | tr -d ' ')"
[[ "$AVATAR_FILES" == "1" ]] || fail "头像副本文件数应为 1，实际 ${AVATAR_FILES}"

# POST 通道替换照片（wx.uploadFile 语义）
bearer_upload POST "$USER1_TOKEN" "$REG_ID" photo "$PHOTO2" id2.png
assert_status 200 "POST 替换证件照"
PHOTO2_PATH="$(python3 - "$BODY_FILE" "$USER1_ID" "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
p = d.get("photo") or {}
assert p.get("originalName") == "id2.png", p
assert p.get("uploadedByUserId") == sys.argv[2], p
assert not p.get("uploadedByAdminId"), p
print(p["path"])
PY
)" || fail "替换照片响应异常"
[[ "$PHOTO2_PATH" != "$PHOTO1_PATH" ]] || fail "替换照片应生成新路径"
[ ! -e "$UPLOAD_DIR/${PHOTO1_PATH}" ] || fail "旧照片文件应被清理"
[ -e "$UPLOAD_DIR/${PHOTO2_PATH}" ] || fail "新照片文件应存在"
AVATAR_FILES="$(find "$UPLOAD_DIR/avatars/${PLAYER_NO}" -type f | wc -l | tr -d ' ')"
[[ "$AVATAR_FILES" == "1" ]] || fail "替换后头像副本应仍为 1 个，实际 ${AVATAR_FILES}"
HTTP_STATUS="$(curl -sS -o /dev/null -w '%{http_code}' "${BASE}/static/${PHOTO1_PATH}")"
[[ "$HTTP_STATUS" == "404" ]] || fail "旧照片 URL 应返回 404，实际 ${HTTP_STATUS}"

# 错误文件与越权上传不影响已有照片
bearer_upload PUT "$USER1_TOKEN" "$REG_ID" photo "$BAD_JPG" bad.jpg
assert_status 400 "扩展名与内容不一致"
assert_reason INVALID_MATERIAL_FILE "扩展名与内容不一致"
bearer_upload PUT "$USER1_TOKEN" "$REG_ID" photo "$BAD_PNG" bad.png
assert_status 400 "伪造 PNG 内容"
assert_reason INVALID_MATERIAL_FILE "伪造 PNG 内容"
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
  -H 'Accept: application/protojson' -H "Authorization: Bearer ${USER1_TOKEN}" \
  -F 'unused=1' "${BASE}/v1/miniapp/registrations/${REG_ID}/materials/photo")" || fail "缺少文件请求失败"
[[ "$HTTP_STATUS" == "400" ]] || fail "未选择文件应返回 400，实际 ${HTTP_STATUS}"
assert_reason INVALID_MATERIAL_FILE "未选择文件"
bearer_upload PUT "$USER2_TOKEN" "$REG_ID" photo "$PHOTO1" other.png
assert_status 404 "非本人上传照片"
assert_reason REGISTRATION_NOT_FOUND "非本人上传照片"
bearer_call GET "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" ""
assert_field photo.path "$PHOTO2_PATH" "失败/越权上传不应覆盖照片"
pass "照片上传/静态访问/覆盖替换/错误与越权校验正常"

# 11. 音频上传 / 替换（POST 首次，PUT 替换）
bearer_upload POST "$USER1_TOKEN" "$REG_ID" audio "$AUDIO1" dance1.mp3
assert_status 200 "POST 上传音频"
AUDIO1_PATH="$(python3 - "$BODY_FILE" "$USER1_ID" "$EVENT_ID" "$PLAYER_NO" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
user_id, event_id, player_no = sys.argv[2:5]
a = d.get("audio") or {}
assert a.get("kind") == "audio", a
assert a.get("status") == "active", a
assert a.get("originalName") == "dance1.mp3", a
assert a.get("mimeType") == "audio/mpeg", a
assert a.get("uploadedByUserId") == user_id, a
assert not a.get("uploadedByAdminId"), a
assert a.get("url") == "/static/" + a.get("path"), a
assert a.get("path", "").startswith(f"materials/{event_id}/{player_no}/"), a
assert a.get("path", "").endswith(".mp3"), a
st = d.get("materialStatus") or {}
assert st.get("completed") == 8 and st.get("missing") == [], st
print(a["path"])
PY
)" || fail "上传音频响应异常"
HTTP_STATUS="$(curl -sS -o "$TMP_DIR/dl_audio1" -w '%{http_code}' "${BASE}/static/${AUDIO1_PATH}")"
[[ "$HTTP_STATUS" == "200" ]] || fail "静态访问音频失败: HTTP ${HTTP_STATUS}"
cmp -s "$AUDIO1" "$TMP_DIR/dl_audio1" || fail "音频静态内容不一致"

bearer_upload PUT "$USER1_TOKEN" "$REG_ID" audio "$AUDIO2" dance2.mp3
assert_status 200 "PUT 替换音频"
AUDIO2_PATH="$(json_path audio.path)"
[[ "$AUDIO2_PATH" != "$AUDIO1_PATH" ]] || fail "替换音频应生成新路径"
assert_field audio.originalName dance2.mp3 "替换音频文件名"
assert_field audio.uploadedByUserId "$USER1_ID" "替换音频归属"
[ ! -e "$UPLOAD_DIR/${AUDIO1_PATH}" ] || fail "旧音频文件应被清理"
[ -e "$UPLOAD_DIR/${AUDIO2_PATH}" ] || fail "新音频文件应存在"
HTTP_STATUS="$(curl -sS -o /dev/null -w '%{http_code}' "${BASE}/static/${AUDIO1_PATH}")"
[[ "$HTTP_STATUS" == "404" ]] || fail "旧音频 URL 应返回 404，实际 ${HTTP_STATUS}"

bearer_upload PUT "$USER1_TOKEN" "$REG_ID" audio "$BAD_MP3" bad.mp3
assert_status 400 "非法音频内容"
assert_reason INVALID_MATERIAL_FILE "非法音频内容"
bearer_upload PUT "$USER2_TOKEN" "$REG_ID" audio "$AUDIO1" other.mp3
assert_status 404 "非本人上传音频"
assert_reason REGISTRATION_NOT_FOUND "非本人上传音频"
bearer_call GET "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" ""
assert_field audio.path "$AUDIO2_PATH" "失败/越权上传不应覆盖音频"
pass "音频上传/静态访问/覆盖替换/错误与越权校验正常"

# 12. 资料截止后只读：GET 仍可读（readonly=true），文本/上传均拒绝
python3 - "$DB_FILE" "$EVENT_ID" <<'PY'
import sqlite3, sys
db, event_id = sys.argv[1:3]
con = sqlite3.connect(db, timeout=5)
con.execute("UPDATE events SET material_check_at = '2020-01-01T00:00:00Z' WHERE id = ?", (event_id,))
con.commit()
con.close()
PY
bearer_call GET "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" ""
assert_status 200 "截止后读取资料"
assert_field readonly true "截止后只读标记"
assert_field photo.path "$PHOTO2_PATH" "截止后仍可查看照片"
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" '{"program_name":"截止后修改"}'
assert_status 400 "截止后更新文本"
assert_reason MATERIAL_DEADLINE_PASSED "截止后更新文本"
bearer_upload PUT "$USER1_TOKEN" "$REG_ID" photo "$PHOTO1" late.png
assert_status 400 "截止后上传照片"
assert_reason MATERIAL_DEADLINE_PASSED "截止后上传照片"
bearer_upload POST "$USER1_TOKEN" "$REG_ID" audio "$AUDIO1" late.mp3
assert_status 400 "截止后上传音频"
assert_reason MATERIAL_DEADLINE_PASSED "截止后上传音频"
# 非本人在截止后仍返回不存在
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER2_TOKEN" '{"program_name":"x"}'
assert_status 404 "截止后非本人仍为不存在"
assert_reason REGISTRATION_NOT_FOUND "截止后非本人仍为不存在"
pass "截止后只读与越权隔离正常"

# 13. 非有效状态（退赛）拒绝修改
http_call POST "/v1/registrations/${REG_ID}/withdraw" '{}'
assert_status 200 "管理员退赛"
assert_field status withdrawn "报名单已退赛"
bearer_call PUT "/v1/miniapp/registrations/${REG_ID}/materials" "$USER1_TOKEN" '{"program_name":"退赛后修改"}'
assert_status 400 "退赛后更新文本"
assert_reason INVALID_MATERIAL_STATUS "退赛后更新文本"
bearer_upload PUT "$USER1_TOKEN" "$REG_ID" photo "$PHOTO1" withdrawn.png
assert_status 400 "退赛后上传照片"
assert_reason INVALID_MATERIAL_STATUS "退赛后上传照片"
pass "非有效状态拒绝修改正常"

# 14. 数据库落库与文件清理校验
python3 - "$DB_FILE" "$UPLOAD_DIR" "$REG_ID" "$USER1_ID" "$EVENT_ID" "$PLAYER_NO" "$PHOTO2_PATH" "$AUDIO2_PATH" "$PHOTO1_PATH" "$AUDIO1_PATH" <<'PY' || fail "数据库与文件校验失败"
import os, sqlite3, sys
db, upload_dir, reg_id, user_id, event_id, player_no, photo2, audio2, photo1, audio1 = sys.argv[1:11]
con = sqlite3.connect(db)

form = con.execute(
    "select program_name, teacher_name, express_address, work_intro, special_req from registration_forms where registration_id = ?",
    (reg_id,),
).fetchone()
# 截止后与退赛后的修改都被拒绝，文本保持最后一次成功写入状态
assert form is not None, "registration_forms 缺失"
assert form[0] == "春闺梦" and form[1] == "王老师", form
assert form[2] == "上海市徐汇区", form
assert form[3] == "作品说明" and form[4] == "需要道具", form
# 联系电话存于 registrations 表（registration_forms 无 contact_phone 列）
contact_row = con.execute(
    "select contact_phone from registrations where id = ?",
    (reg_id,),
).fetchone()
assert contact_row is not None and contact_row[0] == "13900001111", contact_row

rows = con.execute(
    "select kind, path, original_name, mime_type, uploaded_by_user_id, uploaded_by_admin_id, status, deleted_at from registration_materials where registration_id = ? order by kind, uploaded_at",
    (reg_id,),
).fetchall()
photos = [r for r in rows if r[0] == "photo"]
audios = [r for r in rows if r[0] == "audio"]
assert len(photos) == 2, photos
assert len(audios) == 2, audios
assert sorted(p[6] for p in photos) == ["active", "deleted"], photos
assert sorted(a[6] for a in audios) == ["active", "deleted"], audios
for r in rows:
    assert r[4] == user_id, r
    assert r[5] is None, r
active_photo = next(p for p in photos if p[6] == "active")
deleted_photo = next(p for p in photos if p[6] == "deleted")
assert active_photo[1] == photo2 and active_photo[2] == "id2.png" and active_photo[3] == "image/png", active_photo
assert active_photo[1].startswith(f"materials/{event_id}/{player_no}/"), active_photo
assert deleted_photo[1] == photo1 and deleted_photo[7] is not None, deleted_photo
active_audio = next(a for a in audios if a[6] == "active")
deleted_audio = next(a for a in audios if a[6] == "deleted")
assert active_audio[1] == audio2 and active_audio[2] == "dance2.mp3" and active_audio[3] == "audio/mpeg", active_audio
assert deleted_audio[1] == audio1 and deleted_audio[7] is not None, deleted_audio
assert os.path.isfile(os.path.join(upload_dir, active_photo[1])), active_photo[1]
assert os.path.isfile(os.path.join(upload_dir, active_audio[1])), active_audio[1]
assert not os.path.exists(os.path.join(upload_dir, deleted_photo[1])), deleted_photo[1]
assert not os.path.exists(os.path.join(upload_dir, deleted_audio[1])), deleted_audio[1]
avatar_path = con.execute("select avatar_path from players where player_no = ?", (player_no,)).fetchone()[0]
assert avatar_path and avatar_path.startswith(f"avatars/{player_no}/"), avatar_path
assert os.path.isfile(os.path.join(upload_dir, avatar_path)), avatar_path
PY
pass "数据库落库、uploaded_by_user_id、替换留痕与文件清理校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
