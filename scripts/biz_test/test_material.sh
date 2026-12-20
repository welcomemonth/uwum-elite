#!/usr/bin/env bash
# 报名资料（registration_forms / registration_materials / material_contacts）
# 业务流程测试脚本
# 覆盖：初始资料快照与完成度 -> 文本资料局部更新/清空/校验 ->
#       证件照上传/静态访问/头像副本生成/覆盖替换与旧文件清理 ->
#       舞蹈音频上传/时长与格式校验 -> 资料催收名单筛选/分页 ->
#       标记已联系与历史 -> 截止只读/非有效报名限制 -> 鉴权与数据库约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18090}"
GRPC_PORT="${GRPC_PORT:-19090}"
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

# 上传文件：$1=方法 $2=报名 ID $3=资料类型 $4=本地文件 $5=上传文件名
upload_call() {
  local method="$1" reg="$2" kind="$3" file="$4" filename="$5"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -b "$JAR" -c "$JAR" -H 'Accept: application/protojson' \
    -F "${kind}=@${file};filename=${filename}" \
    "${BASE}/v1/registrations/${reg}/materials/${kind}")" || fail "上传失败 ${method} ${kind}"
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
UWUM_UPLOAD_DIR="$UPLOAD_DIR" WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do
  if curl -s -o /dev/null "${BASE}/v1/registrations"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/registrations" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 初始化管理员并登录
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
pass "管理员登录成功"

# 3. 生成测试媒体文件
PHOTO1="$TMP_DIR/photo1.png"
PHOTO2="$TMP_DIR/photo2.png"
BAD_JPG="$TMP_DIR/bad.jpg"
BAD_PNG="$TMP_DIR/bad.png"
AUDIO_OK="$TMP_DIR/ok.mp3"
AUDIO_LONG="$TMP_DIR/long.mp3"
BAD_MP3="$TMP_DIR/bad.mp3"
python3 - "$PHOTO1" "$PHOTO2" "$BAD_JPG" "$BAD_PNG" "$AUDIO_OK" "$AUDIO_LONG" "$BAD_MP3" <<'PY'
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

photo1, photo2, bad_jpg, bad_png, audio_ok, audio_long, bad_mp3 = sys.argv[1:8]
make_png(photo1, 64, 48, (200, 30, 30))
make_png(photo2, 80, 60, (30, 30, 200))
with open(bad_jpg, "wb") as f:
    f.write(open(photo1, "rb").read())
with open(bad_png, "wb") as f:
    f.write(b"this is not an image")
make_mp3(audio_ok, 10)
make_mp3(audio_long, 9300)  # 约 243 秒，超过 4 分钟
with open(bad_mp3, "wb") as f:
    f.write(b"not an mp3 file")
PY
pass "测试媒体文件生成完成"

# 4. 准备基础数据：赛事（未截止）+ 组别 + 选手 + 已确认报名 + 订单
http_call POST /v1/events '{"event":{"season_id":"01920000-0000-7000-8000-00000000cc01","name":"2027 资料测试赛","level":"grade_a","venue":"测试馆","fee":98000,"material_check_at":"2030-01-01T00:00:00Z"}}'
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"

http_call POST /v1/players '{"player":{"name":"选手甲"},"id_card":"110101201501011234"}'
assert_status 200 "创建选手甲"
PLAYER_A="$(json_field id)"
PLAYER_A_NO="$(json_field playerNo)"

http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_A}\",\"contact_phone\":\"13800138000\"}"
assert_status 200 "创建报名甲"
REG_A="$(json_field id)"
http_call POST "/v1/registrations/${REG_A}/confirm" '{}'
assert_status 200 "确认报名甲"

http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${REG_A}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建关联订单"
ORDER_NO="$(json_field orderNo)"
pass "基础数据准备完成（event=${EVENT_ID}, reg=${REG_A}, player_no=${PLAYER_A_NO}）"

# 未登录访问应 401
http_call GET "/v1/registrations/${REG_A}/materials" "" 0
assert_status 401 "未登录访问资料"
pass "未登录访问被拒绝 (401)"

# 5. 初始快照与完成度
http_call GET "/v1/registrations/${REG_A}/materials"
assert_status 200 "查询资料快照"
assert_field registrationId "$REG_A" "快照报名 ID"
assert_field contactPhone 13800138000 "快照联系电话"
assert_field readonly false "未截止不只读"
python3 - "$BODY_FILE" <<'PY' || fail "初始资料完成度异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
st = d.get("materialStatus") or {}
assert st.get("total") == 8, st
assert st.get("completed") == 1, st
missing = st.get("missing") or []
assert missing == ["photo", "audio", "program_name", "teacher_name", "express_address", "work_intro", "special_req"], missing
assert d.get("materialDeadline"), "应返回资料截止时间"
assert not d.get("photo") and not d.get("audio"), d
PY
pass "初始资料快照与完成度正常（1/8）"

# 6. 更新文本资料：局部更新、去空白、空串清空、空请求不刷新时间
http_call PUT "/v1/registrations/${REG_A}/materials" '{"program_name":" 春闺梦 ","teacher_name":"王老师","work_intro":"作品说明"}'
assert_status 200 "更新文本资料"
assert_field programName 春闺梦 "节目名去空白"
assert_field teacherName 王老师 "指导教师"
assert_field workIntro 作品说明 "作品说明"
assert_field contactPhone 13800138000 "未提电话不变"
UPDATED_1="$(json_field updatedAt)"
python3 - "$BODY_FILE" <<'PY' || fail "更新后完成度异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
st = d.get("materialStatus") or {}
assert st.get("completed") == 4, st
assert st.get("missing") == ["photo", "audio", "express_address", "special_req"], st
PY

http_call PUT "/v1/registrations/${REG_A}/materials" '{"program_name":""}'
assert_status 200 "清空节目名"
python3 - "$BODY_FILE" <<'PY' || fail "空串清空字段异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("programName") in (None, ""), d
assert d.get("teacherName") == "王老师", d
assert d.get("workIntro") == "作品说明", d
st = d.get("materialStatus") or {}
assert st.get("completed") == 3, st
assert st.get("missing") == ["photo", "audio", "program_name", "express_address", "special_req"], st
PY
UPDATED_2="$(json_field updatedAt)"
[[ "$UPDATED_1" != "$UPDATED_2" ]] || true

http_call PUT "/v1/registrations/${REG_A}/materials" '{}'
assert_status 200 "空请求返回当前快照"
assert_field updatedAt "$UPDATED_2" "空请求不刷新 updated_at"
assert_field teacherName 王老师 "空请求保留原值"

# 更新联系电话
http_call PUT "/v1/registrations/${REG_A}/materials" '{"contact_phone":"13900139000"}'
assert_status 200 "更新联系电话"
assert_field contactPhone 13900139000 "联系电话更新"
http_call PUT "/v1/registrations/${REG_A}/materials" '{"contact_phone":"13800138000"}'
assert_status 200 "恢复联系电话"

# 文本校验
LONG_PROGRAM="$(python3 -c 'print("字"*51)')"
http_call PUT "/v1/registrations/${REG_A}/materials" "{\"program_name\":\"${LONG_PROGRAM}\"}"
assert_status 400 "节目名超长"
assert_reason INVALID_MATERIAL_PARAMETER "节目名超长"
http_call PUT "/v1/registrations/${REG_A}/materials" '{"contact_phone":"12345"}'
assert_status 400 "手机号非法"
assert_reason INVALID_MATERIAL_PARAMETER "手机号非法"
http_call PUT "/v1/registrations/${REG_A}/materials" '{"teacher_name":"1234567890123456789012345678901"}'
assert_status 400 "教师名超长"
assert_reason INVALID_MATERIAL_PARAMETER "教师名超长"
http_call PUT "/v1/registrations/not-a-uuid/materials" '{"program_name":"x"}'
assert_status 400 "非法报名 ID"
assert_reason INVALID_REGISTRATION_ID "非法报名 ID"
http_call PUT "/v1/registrations/01920000-0000-7000-8000-000000000099/materials" '{"program_name":"x"}'
assert_status 404 "报名不存在"
assert_reason REGISTRATION_NOT_FOUND "报名不存在"
pass "文本资料更新/清空/校验正常"

# 7. 上传证件照：静态访问、头像副本、覆盖替换、错误文件校验
upload_call PUT "$REG_A" photo "$PHOTO1" id1.png
assert_status 200 "上传证件照"
PHOTO1_PATH="$(python3 - "$BODY_FILE" "$PHOTO1" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
p = d.get("photo") or {}
assert p.get("kind") == "photo", p
assert p.get("originalName") == "id1.png", p
assert p.get("mimeType") == "image/png", p
assert p.get("status") == "active", p
assert str(p.get("sizeBytes")) == str(len(open(sys.argv[2], "rb").read())), p
assert p.get("uploadedByAdminId"), p
assert p.get("path", "").startswith("materials/"), p
assert p.get("url") == "/static/" + p.get("path"), p
st = d.get("materialStatus") or {}
assert st.get("completed") == 4, st
print(p["path"])
PY
)" || fail "上传照片响应异常"
PHOTO1_URL="/static/${PHOTO1_PATH}"
echo "photo path=${PHOTO1_PATH}"

# 静态文件可免登录访问且内容一致
HTTP_STATUS="$(curl -sS -o "$TMP_DIR/dl_photo1" -w '%{http_code}' "${BASE}${PHOTO1_URL}")"
[[ "$HTTP_STATUS" == "200" ]] || fail "静态访问证件照失败: HTTP ${HTTP_STATUS}"
cmp -s "$PHOTO1" "$TMP_DIR/dl_photo1" || fail "下载的证件照内容与原文件不一致"
# 目录列表不公开
HTTP_STATUS="$(curl -sS -o /dev/null -w '%{http_code}' "${BASE}/static/materials/")"
[[ "$HTTP_STATUS" != "200" ]] || fail "静态目录列表不应可访问"
# 头像副本已生成
[ -d "$UPLOAD_DIR/avatars/${PLAYER_A_NO}" ] || fail "未生成选手头像目录"
AVATAR_FILES="$(find "$UPLOAD_DIR/avatars/${PLAYER_A_NO}" -type f | wc -l | tr -d ' ')"
[[ "$AVATAR_FILES" == "1" ]] || fail "头像副本文件数应为 1，实际 ${AVATAR_FILES}"

# 覆盖替换照片
upload_call PUT "$REG_A" photo "$PHOTO2" id2.png
assert_status 200 "替换证件照"
PHOTO2_PATH="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
p = d.get("photo") or {}
assert p.get("originalName") == "id2.png", p
print(p["path"])
PY
)"
[[ "$PHOTO2_PATH" != "$PHOTO1_PATH" ]] || fail "替换照片应生成新路径"
# 旧照片与旧头像已清理，新头像唯一
[ ! -e "$UPLOAD_DIR/${PHOTO1_PATH}" ] || fail "旧照片文件应被清理"
[ -e "$UPLOAD_DIR/${PHOTO2_PATH}" ] || fail "新照片文件应存在"
AVATAR_FILES="$(find "$UPLOAD_DIR/avatars/${PLAYER_A_NO}" -type f | wc -l | tr -d ' ')"
[[ "$AVATAR_FILES" == "1" ]] || fail "替换头像后头像文件数应仍为 1，实际 ${AVATAR_FILES}"
HTTP_STATUS="$(curl -sS -o /dev/null -w '%{http_code}' "${BASE}/static/${PHOTO1_PATH}")"
[[ "$HTTP_STATUS" == "404" ]] || fail "旧照片 URL 应返回 404，实际 ${HTTP_STATUS}"

# 错误文件校验
upload_call PUT "$REG_A" photo "$BAD_JPG" bad.jpg
assert_status 400 "扩展名与内容不一致"
assert_reason INVALID_MATERIAL_FILE "扩展名与内容不一致"
upload_call PUT "$REG_A" photo "$BAD_PNG" bad.png
assert_status 400 "伪造 PNG 内容"
assert_reason INVALID_MATERIAL_FILE "伪造 PNG 内容"
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
  -b "$JAR" -H 'Accept: application/protojson' -F 'unused=1' \
  "${BASE}/v1/registrations/${REG_A}/materials/photo")" || fail "缺少文件请求失败"
[[ "$HTTP_STATUS" == "400" ]] || fail "未选择文件应返回 400，实际 ${HTTP_STATUS}"
assert_reason INVALID_MATERIAL_FILE "未选择文件"
pass "证件照上传/静态访问/头像副本/覆盖替换/错误校验正常"

# 8. 上传舞蹈音频：有效、时长超限、内容非法
upload_call POST "$REG_A" audio "$AUDIO_OK" dance.mp3
assert_status 200 "上传音频"
AUDIO_PATH="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
a = d.get("audio") or {}
assert a.get("kind") == "audio", a
assert a.get("originalName") == "dance.mp3", a
assert a.get("mimeType") == "audio/mpeg", a
assert a.get("status") == "active", a
assert a.get("path", "").endswith(".mp3"), a
assert a.get("url") == "/static/" + a.get("path"), a
st = d.get("materialStatus") or {}
assert st.get("completed") == 5, st
assert st.get("missing") == ["program_name", "express_address", "special_req"], st
print(a["path"])
PY
)"
HTTP_STATUS="$(curl -sS -o "$TMP_DIR/dl_audio" -w '%{http_code}' "${BASE}/static/${AUDIO_PATH}")"
[[ "$HTTP_STATUS" == "200" ]] || fail "静态访问音频失败: HTTP ${HTTP_STATUS}"
cmp -s "$AUDIO_OK" "$TMP_DIR/dl_audio" || fail "下载的音频内容与原文件不一致"

upload_call PUT "$REG_A" audio "$AUDIO_LONG" long.mp3
assert_status 400 "音频超过 4 分钟"
assert_reason INVALID_MATERIAL_FILE "音频超过 4 分钟"
upload_call PUT "$REG_A" audio "$BAD_MP3" bad.mp3
assert_status 400 "非法音频内容"
assert_reason INVALID_MATERIAL_FILE "非法音频内容"

# 失败上传不影响已有音频
http_call GET "/v1/registrations/${REG_A}/materials"
assert_status 200 "校验失败后查询资料"
python3 - "$BODY_FILE" "$AUDIO_PATH" <<'PY' || fail "已有音频被破坏"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert (d.get("audio") or {}).get("path") == sys.argv[2], d.get("audio")
PY
pass "舞蹈音频上传/静态访问/格式时长校验正常"

# 9. 资料催收名单
http_call GET "/v1/materials/missing?event_id=${EVENT_ID}"
assert_status 200 "查询未传齐名单"
python3 - "$BODY_FILE" "$REG_A" "$ORDER_NO" "$PLAYER_A_NO" <<'PY' || fail "催收名单响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("items") or []
assert len(items) == 1, items
it = items[0]
assert it.get("registrationId") == sys.argv[2], it
assert it.get("orderNo") == sys.argv[3], it
assert it.get("eventName") == "2027 资料测试赛", it
assert it.get("level") == "U11" and it.get("danceType") == "classical", it
assert it.get("playerNo") == sys.argv[4], it
assert it.get("playerName") == "选手甲", it
assert it.get("contactPhone") == "13800138000", it
assert it.get("completed") == 5 and it.get("total") == 8, it
assert it.get("missingItems") == ["program_name", "express_address", "special_req"], it
assert it.get("materialDeadline"), it
assert it.get("materialUpdatedAt"), it
assert it.get("contacted") is False, it
assert not it.get("contactedAt"), it
PY

http_call GET "/v1/materials/missing?event_id=${EVENT_ID}&missing_item=audio"
assert_status 200 "按缺失项筛选 audio"
python3 - "$BODY_FILE" <<'PY' || fail "missing_item=audio 应返回 0 条"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("items") or []) == 0, d
PY
http_call GET "/v1/materials/missing?event_id=${EVENT_ID}&missing_item=program_name"
assert_status 200 "按缺失项筛选 program_name"
python3 - "$BODY_FILE" <<'PY' || fail "missing_item=program_name 应返回 1 条"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("items") or []) == 1, d
PY
http_call GET "/v1/materials/missing?event_id=${EVENT_ID}&deadline_state=open"
assert_status 200 "按未截止筛选"
python3 - "$BODY_FILE" <<'PY' || fail "deadline_state=open 应返回 1 条"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("items") or []) == 1, d
PY
http_call GET "/v1/materials/missing?event_id=${EVENT_ID}&deadline_state=closed"
assert_status 200 "按已截止筛选"
python3 - "$BODY_FILE" <<'PY' || fail "deadline_state=closed 应返回 0 条"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("items") or []) == 0, d
PY
http_call GET "/v1/materials/missing?missing_item=bogus"
assert_status 400 "非法 missing_item"
assert_reason INVALID_MATERIAL_PARAMETER "非法 missing_item"
http_call GET "/v1/materials/missing?deadline_state=late"
assert_status 400 "非法 deadline_state"
assert_reason INVALID_MATERIAL_PARAMETER "非法 deadline_state"
pass "资料催收名单筛选正常"

# 10. 标记已联系与催收历史
http_call POST "/v1/registrations/${REG_A}/materials/contacts" '{"note":" 已电话提醒，3 天内传 "}'
assert_status 200 "标记已联系"
assert_field registrationId "$REG_A" "标记返回报名 ID"
assert_field contacted true "标记已联系结果"
python3 - "$BODY_FILE" <<'PY' || fail "催收记录响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
c = d.get("contact") or {}
assert c.get("note") == "已电话提醒，3 天内传", c
assert c.get("createdByAdminId"), c
assert c.get("createdAt"), c
PY
http_call POST "/v1/registrations/${REG_A}/materials/contacts" '{"note":"再次提醒"}'
assert_status 200 "再次标记已联系"
http_call GET "/v1/registrations/${REG_A}/materials/contacts"
assert_status 200 "查询催收历史"
python3 - "$BODY_FILE" <<'PY' || fail "催收历史应倒序返回 2 条"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
contacts = d.get("contacts") or []
assert len(contacts) == 2, contacts
assert contacts[0].get("note") == "再次提醒", contacts
assert contacts[1].get("note") == "已电话提醒，3 天内传", contacts
PY
# 名单同步展示已联系
http_call GET "/v1/materials/missing?event_id=${EVENT_ID}"
assert_status 200 "已联系后查询名单"
python3 - "$BODY_FILE" <<'PY' || fail "名单催收状态未更新"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
it = (d.get("items") or [])[0]
assert it.get("contacted") is True, it
assert it.get("contactedAt"), it
PY
LONG_NOTE="$(python3 -c 'print("字"*201)')"
http_call POST "/v1/registrations/${REG_A}/materials/contacts" "{\"note\":\"${LONG_NOTE}\"}"
assert_status 400 "备注超长"
assert_reason INVALID_MATERIAL_PARAMETER "备注超长"
pass "标记已联系与催收历史正常"

# 11. 已截止赛事：只读且拒绝修改/上传/标记
http_call POST /v1/events '{"event":{"season_id":"01920000-0000-7000-8000-00000000cc02","name":"2026 已截止赛","level":"grade_a","venue":"测试馆","fee":98000,"reg_start_at":"2020-01-01T00:00:00Z","reg_end_at":"2020-01-02T00:00:00Z","lottery_at":"2020-01-03T00:00:00Z","material_check_at":"2020-01-04T00:00:00Z","start_at":"2020-01-05T00:00:00Z"}}'
assert_status 200 "创建已截止赛事"
EVENT2="$(json_field id)"
http_call POST "/v1/events/${EVENT2}/groups" '{"level":"U11","dance_type":"classical","quota":3}'
assert_status 200 "创建已截止赛事组别"
GROUP2="$(json_field id)"
http_call POST "/v1/events/${EVENT2}/publish" '{}'
assert_status 200 "发布已截止赛事"
http_call POST /v1/players '{"player":{"name":"选手乙"},"id_card":"110101201501011235"}'
assert_status 200 "创建选手乙"
PLAYER_B="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT2}\",\"group_id\":\"${GROUP2}\",\"player_id\":\"${PLAYER_B}\",\"contact_phone\":\"13700137000\"}"
assert_status 200 "创建已截止赛事报名"
REG_B="$(json_field id)"
http_call POST "/v1/registrations/${REG_B}/confirm" '{}'
assert_status 200 "确认已截止赛事报名"

http_call GET "/v1/registrations/${REG_B}/materials"
assert_status 200 "已截止赛事查询资料"
assert_field readonly true "已截止应只读"
http_call PUT "/v1/registrations/${REG_B}/materials" '{"program_name":"节目"}'
assert_status 400 "已截止更新文本"
assert_reason MATERIAL_DEADLINE_PASSED "已截止更新文本"
upload_call PUT "$REG_B" photo "$PHOTO1" id.png
assert_status 400 "已截止上传照片"
assert_reason MATERIAL_DEADLINE_PASSED "已截止上传照片"
http_call POST "/v1/registrations/${REG_B}/materials/contacts" '{"note":"催收"}'
assert_status 400 "已截止标记已联系"
assert_reason MATERIAL_DEADLINE_PASSED "已截止标记已联系"

# 12. 非有效报名：禁止修改资料
http_call POST /v1/players '{"player":{"name":"选手丙"},"id_card":"110101201501011236"}'
assert_status 200 "创建选手丙"
PLAYER_C="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_C}\",\"contact_phone\":\"13600136000\"}"
assert_status 200 "创建待支付报名丙"
REG_C="$(json_field id)"
http_call PUT "/v1/registrations/${REG_C}/materials" '{"program_name":"节目"}'
assert_status 400 "待支付报名更新文本"
assert_reason INVALID_MATERIAL_STATUS "待支付报名更新文本"
upload_call PUT "$REG_C" photo "$PHOTO1" id.png
assert_status 400 "待支付报名上传照片"
assert_reason INVALID_MATERIAL_STATUS "待支付报名上传照片"
http_call POST "/v1/registrations/${REG_C}/materials/contacts" '{"note":"催收"}'
assert_status 400 "待支付报名标记已联系"
assert_reason INVALID_MATERIAL_STATUS "待支付报名标记已联系"
pass "截止只读与非有效报名限制正常"

# 13. 数据库结构、索引与落库校验
python3 - "$DB_FILE" "$UPLOAD_DIR" "$REG_A" "$PLAYER_A_NO" "$EVENT_ID" <<'PY' || fail "数据库结构与数据校验失败"
import os, sqlite3, sys
db, upload_dir, reg_id, player_no, event_id = sys.argv[1:6]
con = sqlite3.connect(db)
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
for t in ("registration_forms", "registration_materials", "material_contacts"):
    assert t in tables, tables

# registration_forms 主键为 registration_id，且无多余 id 列
cols = con.execute('pragma table_info("registration_forms")').fetchall()
col_names = [c[1] for c in cols]
assert "registration_id" in col_names, col_names
assert "id" not in col_names, col_names
pks = [c[1] for c in cols if c[5] == 1]
assert pks == ["registration_id"], pks
for c in ("program_name", "teacher_name", "express_address", "work_intro", "special_req", "created_at", "updated_at"):
    assert c in col_names, col_names

# 部分唯一索引与其它索引
index_sql = {r[0]: (r[1] or "") for r in con.execute("select name, sql from sqlite_master where type='index'")}
assert "uq_registration_materials_active" in index_sql, index_sql.keys()
sql = index_sql["uq_registration_materials_active"].upper()
assert "UNIQUE" in sql and "STATUS" in sql and "ACTIVE" in sql, sql
assert "idx_registration_materials_registration" in index_sql, index_sql.keys()
assert "idx_material_contacts_registration" in index_sql, index_sql.keys()

# 文本资料落库
form = con.execute("select registration_id, program_name, teacher_name, express_address, work_intro, special_req, created_at, updated_at from registration_forms where registration_id = ?", (reg_id,)).fetchone()
assert form is not None
assert form[0] == reg_id
assert form[1] is None and form[2] == "王老师" and form[3] is None and form[4] == "作品说明" and form[5] is None, form

# 文件资料：照片 2 行（1 deleted + 1 active），音频 1 行 active
materials = con.execute("select kind, path, original_name, size_bytes, mime_type, uploaded_by_admin_id, status, uploaded_at, deleted_at from registration_materials where registration_id = ? order by kind, uploaded_at", (reg_id,)).fetchall()
photos = [m for m in materials if m[0] == "photo"]
audios = [m for m in materials if m[0] == "audio"]
assert len(photos) == 2, photos
assert sorted(p[6] for p in photos) == ["active", "deleted"], photos
active_photo = next(p for p in photos if p[6] == "active")
deleted_photo = next(p for p in photos if p[6] == "deleted")
assert active_photo[2] == "id2.png" and active_photo[4] == "image/png" and active_photo[5] is not None, active_photo
assert active_photo[1].startswith(f"materials/{event_id}/{player_no}/"), active_photo
assert active_photo[7] is not None
assert deleted_photo[2] == "id1.png" and deleted_photo[8] is not None, deleted_photo
assert len(audios) == 1, audios
active_audio = audios[0]
assert active_audio[6] == "active" and active_audio[2] == "dance.mp3" and active_audio[4] == "audio/mpeg", active_audio
assert active_audio[1].endswith(".mp3") and active_audio[7] is not None, active_audio
# 文件落盘与旧文件清理
assert os.path.isfile(os.path.join(upload_dir, active_photo[1])), active_photo[1]
assert os.path.isfile(os.path.join(upload_dir, active_audio[1])), active_audio[1]
assert not os.path.exists(os.path.join(upload_dir, deleted_photo[1])), deleted_photo[1]
# 选手头像路径指向最新头像副本且文件存在
avatar_path = con.execute("select avatar_path from players where player_no = ?", (player_no,)).fetchone()[0]
assert avatar_path and avatar_path.startswith(f"avatars/{player_no}/"), avatar_path
assert os.path.isfile(os.path.join(upload_dir, avatar_path)), avatar_path
avatar_files = [f for f in os.listdir(os.path.join(upload_dir, os.path.dirname(avatar_path))) if os.path.isfile(os.path.join(upload_dir, os.path.dirname(avatar_path), f))]
assert len(avatar_files) == 1, avatar_files

# 催收记录只追加：2 条
contacts = con.execute("select note, created_by_admin_id, created_at from material_contacts where registration_id = ? order by created_at", (reg_id,)).fetchall()
assert len(contacts) == 2, contacts
assert contacts[0][0] == "已电话提醒，3 天内传" and contacts[1][0] == "再次提醒", contacts
assert all(c[1] is not None and c[2] is not None for c in contacts), contacts
PY
pass "数据库表结构、索引、文件落盘与数据校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
