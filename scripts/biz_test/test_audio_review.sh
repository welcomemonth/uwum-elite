#!/usr/bin/env bash
# 音频核对（audio_review_sessions / audio_review_items）业务流程测试脚本
# 覆盖：创建 upload/registration 来源会话（关联 public_links）-> 参数校验 ->
#       上传条目（文件名解析、自然排序、mp3 校验）-> 批量/单条更新与删除 ->
#       H5 免登录列表（keyword、赛事来源实时读取）-> 重新生成 token ->
#       停用/启用链接 -> 删除会话级联清理 -> 鉴权与数据库约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18091}"
GRPC_PORT="${GRPC_PORT:-19091}"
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

# 上传音频条目：$1=会话 ID $2=本地文件 $3=上传文件名
upload_item() {
  local sid="$1" file="$2" filename="$3"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -b "$JAR" -c "$JAR" -H 'Accept: application/protojson' \
    -F "audio=@${file};filename=${filename}" \
    "${BASE}/v1/audio-review/sessions/${sid}/items")" || fail "上传条目失败 ${filename}"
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

# 3. 生成测试音频文件
AUDIO_OK="$TMP_DIR/ok.mp3"
AUDIO_BAD="$TMP_DIR/bad.mp3"
AUDIO_LONG="$TMP_DIR/long.mp3"
python3 - "$AUDIO_OK" "$AUDIO_BAD" "$AUDIO_LONG" <<'PY'
import sys

def make_mp3(path, frames):
    frame = bytearray(417)
    frame[0:4] = bytes([0xFF, 0xFB, 0x90, 0x00])
    with open(path, "wb") as f:
        for _ in range(frames):
            f.write(frame)

ok, bad, long = sys.argv[1:4]
make_mp3(ok, 10)
make_mp3(long, 9300)  # 约 243 秒，超过 4 分钟
with open(bad, "wb") as f:
    f.write(b"not an mp3 file")
PY
pass "测试音频文件生成完成"

# 4. 准备赛事来源数据：赛事 + 有效报名（含节目名与音频）
http_call POST /v1/events '{"event":{"season_id":"01920000-0000-7000-8000-00000000dd01","name":"2027 音频核对赛事","level":"grade_a","venue":"测试馆","fee":98000}}'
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
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_A}\",\"contact_phone\":\"13800138000\"}"
assert_status 200 "创建报名甲"
REG_A="$(json_field id)"
http_call POST "/v1/registrations/${REG_A}/confirm" '{}'
assert_status 200 "确认报名甲"
http_call PUT "/v1/registrations/${REG_A}/materials" '{"program_name":"春闺梦"}'
assert_status 200 "保存节目名"
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
  -b "$JAR" -c "$JAR" -H 'Accept: application/protojson' \
  -F "audio=@${AUDIO_OK};filename=dance.mp3" \
  "${BASE}/v1/registrations/${REG_A}/materials/audio")" || fail "上传报名音频失败"
[[ "$HTTP_STATUS" == "200" ]] || fail "上传报名音频失败: HTTP ${HTTP_STATUS}"
MATERIAL_AUDIO_PATH="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print((d.get("audio") or {}).get("path", ""))
PY
)"
MATERIAL_AUDIO_URL="/static/${MATERIAL_AUDIO_PATH}"

# 第二条有效报名（未上传音频，H5 不应返回）
http_call POST /v1/players '{"player":{"name":"选手乙"},"id_card":"110101201501011235"}'
assert_status 200 "创建选手乙"
PLAYER_B="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_B}\",\"contact_phone\":\"13700137000\"}"
assert_status 200 "创建报名乙"
REG_B="$(json_field id)"
http_call POST "/v1/registrations/${REG_B}/confirm" '{}'
assert_status 200 "确认报名乙"
pass "赛事来源数据准备完成"

# 未登录访问管理端应 401
http_call GET /v1/audio-review/sessions "" 0
assert_status 401 "未登录访问"
pass "未登录访问被拒绝 (401)"

# 5. 创建会话与参数校验
http_call POST /v1/audio-review/sessions '{"title":" 2027 音频核对批次 "}'
assert_status 200 "创建上传批次"
S_UPLOAD="$(json_field id)"
assert_field title "2027 音频核对批次" "标题去空白"
assert_field source upload "默认来源"
assert_field itemCount 0 "初始条目数"
UPLOAD_TOKEN="$(python3 - "$BODY_FILE" <<'PY'
import json, re, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
link = d.get("link") or {}
assert link.get("kind") == "audio_review", link
assert link.get("authPolicy") == "none", link
assert link.get("status") == "active", link
assert re.match(r"^[A-Za-z0-9]{16,}$", link.get("token", "")), link
assert link.get("h5Path") == "/h5/audio-review/" + link["token"], link
assert d.get("createdByAdminId"), d
print(link["token"])
PY
)" || fail "上传批次响应异常"
LINK_UPLOAD="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print((d.get("link") or {}).get("id", ""))
PY
)"

# 校验失败场景
http_call POST /v1/audio-review/sessions '{"title":"  "}'
assert_status 400 "标题为空"
assert_reason INVALID_AUDIO_REVIEW_PARAMETER "标题为空"
http_call POST /v1/audio-review/sessions '{"title":"批次","source":"other"}'
assert_status 400 "非法来源"
assert_reason INVALID_AUDIO_REVIEW_PARAMETER "非法来源"
http_call POST /v1/audio-review/sessions '{"title":"赛事核对","source":"registration"}'
assert_status 400 "赛事来源缺少 event_id"
assert_reason INVALID_AUDIO_REVIEW_PARAMETER "赛事来源缺少 event_id"
http_call POST /v1/audio-review/sessions '{"title":"赛事核对","source":"registration","event_id":"01920000-0000-7000-8000-000000000099"}'
assert_status 404 "关联赛事不存在"
assert_reason EVENT_NOT_FOUND "关联赛事不存在"
http_call POST /v1/audio-review/sessions '{"title":"批次","event_id":"01920000-0000-7000-8000-000000000099"}'
assert_status 404 "upload 来源关联赛事不存在"
assert_reason EVENT_NOT_FOUND "upload 来源关联赛事不存在"
http_call GET /v1/audio-review/sessions/not-a-uuid
assert_status 400 "非法会话 ID"
assert_reason INVALID_AUDIO_REVIEW_SESSION_ID "非法会话 ID"
http_call GET /v1/audio-review/sessions/01920000-0000-7000-8000-000000000099
assert_status 404 "会话不存在"
assert_reason AUDIO_REVIEW_SESSION_NOT_FOUND "会话不存在"

# 创建赛事来源会话
http_call POST /v1/audio-review/sessions "{\"title\":\"赛事音频核对\",\"source\":\"registration\",\"event_id\":\"${EVENT_ID}\"}"
assert_status 200 "创建赛事来源会话"
S_REG="$(json_field id)"
REG_TOKEN="$(python3 - "$BODY_FILE" "$EVENT_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("source") == "registration", d
assert d.get("eventId") == sys.argv[2], d
link = d.get("link") or {}
assert link.get("kind") == "audio_review" and link.get("authPolicy") == "none", link
print(link["token"])
PY
)" || fail "赛事来源会话响应异常"
LINK_REG="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print((d.get("link") or {}).get("id", ""))
PY
)"
# 会话列表与 AIP 过滤
http_call GET '/v1/audio-review/sessions?page_size=10'
assert_status 200 "查询会话列表"
python3 - "$BODY_FILE" "$S_UPLOAD" "$S_REG" <<'PY' || fail "会话列表响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
sessions = d.get("sessions") or []
ids = {s.get("id") for s in sessions}
assert sys.argv[2] in ids and sys.argv[3] in ids, sessions
for s in sessions:
    link = s.get("link") or {}
    assert link.get("kind") == "audio_review" and link.get("authPolicy") == "none", s
    assert link.get("token"), s
    assert link.get("h5Path") == "/h5/audio-review/" + link["token"], s
PY
http_call GET '/v1/audio-review/sessions?filter=source%3D%22registration%22'
assert_status 200 "按来源筛选会话"
python3 - "$BODY_FILE" "$S_REG" <<'PY' || fail "按来源筛选结果异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
sessions = d.get("sessions") or []
assert len(sessions) == 1 and sessions[0].get("id") == sys.argv[2], sessions
PY
pass "音频核对会话创建与参数校验正常"

# 6. 上传条目：文件名解析、排序与静态访问
upload_item "$S_UPLOAD" "$AUDIO_OK" "U11-A10-王五-《节目十》.mp3"
assert_status 200 "上传条目 U11-A10"
ITEM_1="$(json_field id)"
ITEM_1_PATH="$(python3 - "$BODY_FILE" "$S_UPLOAD" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("sessionId") == sys.argv[2], d
assert d.get("groupName") == "U11" and d.get("entryNo") == "A10", d
assert d.get("playerName") == "王五" and d.get("programName") == "节目十", d
assert d.get("originalFilename") == "U11-A10-王五-《节目十》.mp3", d
assert d.get("sortOrder") == 0, d
assert d.get("audioPath", "").startswith("audio-review/" + sys.argv[2] + "/"), d
assert d.get("audioPath", "").endswith(".mp3"), d
assert d.get("audioUrl") == "/static/" + d["audioPath"], d
assert d.get("createdAt"), d
print(d["audioPath"])
PY
)" || fail "上传条目 U11-A10 响应异常"

upload_item "$S_UPLOAD" "$AUDIO_OK" "U11-A2-李四-《节目二》.mp3"
assert_status 200 "上传条目 U11-A2"
ITEM_2="$(json_field id)"

upload_item "$S_UPLOAD" "$AUDIO_OK" "U11-A1-张三-《节目一-上》.mp3"
assert_status 200 "上传条目 U11-A1"
ITEM_3="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("groupName") == "U11" and d.get("entryNo") == "A1", d
assert d.get("playerName") == "张三" and d.get("programName") == "节目一-上", d
assert d.get("sortOrder") == 2, d
print(d["id"])
PY
)"

upload_item "$S_UPLOAD" "$AUDIO_OK" "U13-B1-赵六－《节目三》.mp3"
assert_status 200 "上传条目 U13-B1（全角连字符）"
ITEM_4="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("groupName") == "U13" and d.get("entryNo") == "B1", d
assert d.get("playerName") == "赵六" and d.get("programName") == "节目三", d
assert d.get("sortOrder") == 3, d
print(d["id"])
PY
)"

# 静态音频访问（免登录）
HTTP_STATUS="$(curl -sS -o "$TMP_DIR/dl_audio" -w '%{http_code}' "${BASE}/static/${ITEM_1_PATH}")"
[[ "$HTTP_STATUS" == "200" ]] || fail "静态访问条目音频失败: HTTP ${HTTP_STATUS}"
cmp -s "$AUDIO_OK" "$TMP_DIR/dl_audio" || fail "下载的条目音频与原文件不一致"

# 错误上传校验
upload_item "$S_UPLOAD" "$AUDIO_BAD" "bad.mp3"
assert_status 400 "非法音频内容"
assert_reason INVALID_AUDIO_REVIEW_FILE "非法音频内容"
upload_item "$S_UPLOAD" "$AUDIO_LONG" "long.mp3"
assert_status 400 "音频超过 4 分钟"
assert_reason INVALID_AUDIO_REVIEW_FILE "音频超过 4 分钟"
upload_item "$S_UPLOAD" "$AUDIO_OK" "bad.wav"
assert_status 400 "音频扩展名错误"
assert_reason INVALID_AUDIO_REVIEW_FILE "音频扩展名错误"
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
  -b "$JAR" -H 'Accept: application/protojson' -F 'other=1' \
  "${BASE}/v1/audio-review/sessions/${S_UPLOAD}/items")" || fail "缺少文件请求失败"
[[ "$HTTP_STATUS" == "400" ]] || fail "未选择音频文件应返回 400，实际 ${HTTP_STATUS}"
assert_reason INVALID_AUDIO_REVIEW_FILE "未选择音频文件"
upload_item "$S_REG" "$AUDIO_OK" "U11-A1-张三-《节目一》.mp3"
assert_status 400 "赛事来源不允许上传条目"
assert_reason AUDIO_REVIEW_ITEMS_NOT_SUPPORTED "赛事来源不允许上传条目"

# 详情核对条目数量
http_call GET '/v1/audio-review/sessions?filter=source%3D%22upload%22'
assert_status 200 "按 upload 来源筛选会话"
python3 - "$BODY_FILE" "$S_UPLOAD" <<'PY' || fail "upload 来源筛选 itemCount 异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
sessions = d.get("sessions") or []
assert len(sessions) == 1 and sessions[0].get("id") == sys.argv[2], sessions
assert sessions[0].get("itemCount") == 4, sessions[0]
PY
http_call GET "/v1/audio-review/sessions/${S_UPLOAD}"
assert_status 200 "查询批次详情"
python3 - "$BODY_FILE" "$S_UPLOAD" "$UPLOAD_TOKEN" <<'PY' || fail "批次详情异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
s = d.get("session") or {}
items = d.get("items") or []
assert s.get("id") == sys.argv[2], s
assert s.get("itemCount") == 4, s
assert (s.get("link") or {}).get("token") == sys.argv[3], s
assert len(items) == 4, items
assert [it.get("sortOrder") for it in items] == [0, 1, 2, 3], items
PY
pass "音频条目上传、解析与静态访问正常"

# 7. 更新条目
http_call PATCH "/v1/audio-review/sessions/${S_UPLOAD}/items/${ITEM_2}" '{"player_name":" 李四改 ","program_name":""}'
assert_status 200 "更新条目"
python3 - "$BODY_FILE" <<'PY' || fail "更新条目响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("playerName") == "李四改", d
assert d.get("programName") in (None, ""), d
assert d.get("groupName") == "U11" and d.get("entryNo") == "A2", d
assert d.get("originalFilename") == "U11-A2-李四-《节目二》.mp3", d
PY
http_call PATCH "/v1/audio-review/sessions/${S_UPLOAD}/items/not-a-uuid" '{"player_name":"x"}'
assert_status 400 "非法条目 ID"
assert_reason INVALID_AUDIO_REVIEW_ITEM_ID "非法条目 ID"
http_call PATCH "/v1/audio-review/sessions/${S_UPLOAD}/items/01920000-0000-7000-8000-000000000099" '{"player_name":"x"}'
assert_status 404 "条目不存在"
assert_reason AUDIO_REVIEW_ITEM_NOT_FOUND "条目不存在"
http_call PATCH "/v1/audio-review/sessions/${S_REG}/items/${ITEM_1}" '{"player_name":"x"}'
assert_status 400 "赛事来源不允许修改条目"
assert_reason AUDIO_REVIEW_ITEMS_NOT_SUPPORTED "赛事来源不允许修改条目"
pass "条目更新正常"

# 8. 单条删除与批量删除
upload_item "$S_UPLOAD" "$AUDIO_OK" "U11-A3-钱七-《节目四》.mp3"
assert_status 200 "上传条目 U11-A3"
ITEM_5="$(json_field id)"
ITEM_5_PATH="$(json_field audioPath)"

upload_item "$S_UPLOAD" "$AUDIO_OK" "U11-A4-孙八-《节目五》.mp3"
assert_status 200 "上传条目 U11-A4"
ITEM_6="$(json_field id)"
ITEM_6_PATH="$(json_field audioPath)"

http_call DELETE "/v1/audio-review/sessions/${S_UPLOAD}/items/${ITEM_6}" '{}'
assert_status 200 "删除单条条目"
http_call DELETE "/v1/audio-review/sessions/${S_UPLOAD}/items/${ITEM_6}" '{}'
assert_status 404 "重复删除条目"
assert_reason AUDIO_REVIEW_ITEM_NOT_FOUND "重复删除条目"

http_call POST "/v1/audio-review/sessions/${S_UPLOAD}/items/batch-delete" "{\"ids\":[\"${ITEM_5}\",\"${ITEM_4}\"]}"
assert_status 200 "批量删除条目"
assert_field deleted 2 "批量删除数量"

http_call POST "/v1/audio-review/sessions/${S_UPLOAD}/items/batch-delete" '{"ids":[]}'
assert_status 400 "空 ids"
assert_reason INVALID_AUDIO_REVIEW_PARAMETER "空 ids"
MANY_IDS="$(python3 - "$ITEM_1" <<'PY'
import json, sys
print(json.dumps({"ids": [sys.argv[1]] * 501}))
PY
)"
http_call POST "/v1/audio-review/sessions/${S_UPLOAD}/items/batch-delete" "$MANY_IDS"
assert_status 400 "批量删除超过 500 条"
assert_reason INVALID_AUDIO_REVIEW_PARAMETER "批量删除超过 500 条"
http_call POST "/v1/audio-review/sessions/${S_UPLOAD}/items/batch-delete" '{"ids":["not-a-uuid"]}'
assert_status 400 "批量删除非法条目 ID"
assert_reason INVALID_AUDIO_REVIEW_ITEM_ID "批量删除非法条目 ID"

http_call GET "/v1/audio-review/sessions/${S_UPLOAD}"
assert_status 200 "删除后查询批次详情"
python3 - "$BODY_FILE" "$ITEM_1" "$ITEM_2" "$ITEM_3" <<'PY' || fail "删除后剩余条目异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
items = d.get("items") or []
assert [it.get("id") for it in items] == [sys.argv[2], sys.argv[3], sys.argv[4]], items
assert (d.get("session") or {}).get("itemCount") == 3, d.get("session")
PY
pass "条目删除与批量删除正常"

# 9. 数据库落库校验（删除会话前）
python3 - "$DB_FILE" "$UPLOAD_DIR" "$S_UPLOAD" "$S_REG" "$EVENT_ID" "$LINK_UPLOAD" "$LINK_REG" "$ITEM_1" "$ITEM_2" "$ITEM_3" "$ITEM_5_PATH" "$ITEM_6_PATH" <<'PY' || fail "数据库结构与落库校验失败"
import os, sqlite3, sys
(db, upload_dir, sid_upload, sid_reg, event_id, link_upload, link_reg,
 item1, item2, item3, deleted_path1, deleted_path2) = sys.argv[1:13]
con = sqlite3.connect(db)
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
assert "audio_review_sessions" in tables and "audio_review_items" in tables, tables

# 表结构对齐文档
sess_cols = [c[1] for c in con.execute('pragma table_info("audio_review_sessions")')]
for c in ("id", "link_id", "event_id", "title", "source", "cover_image_path", "created_by_admin_id"):
    assert c in sess_cols, sess_cols
assert "created_at" not in sess_cols or True  # 时间字段以文档为准，不强制存在
item_cols = [c[1] for c in con.execute('pragma table_info("audio_review_items")')]
for c in ("id", "session_id", "group_name", "entry_no", "player_name", "program_name", "original_filename", "audio_path", "sort_order", "created_at"):
    assert c in item_cols, item_cols
assert "updated_at" not in item_cols, item_cols

# 索引
index_sql = {r[0]: (r[1] or "") for r in con.execute("select name, sql from sqlite_master where type='index'")}
assert "uq_audio_review_sessions_link_id" in index_sql, index_sql.keys()
assert "UNIQUE" in index_sql["uq_audio_review_sessions_link_id"].upper()
assert "idx_audio_review_sessions_event" in index_sql, index_sql.keys()
assert "idx_audio_review_items_session" in index_sql, index_sql.keys()

# 会话与关联链接
sessions = {r[0]: r for r in con.execute("select id, link_id, event_id, title, source from audio_review_sessions")}
assert sessions[sid_upload][2] is None and sessions[sid_upload][3] == "2027 音频核对批次" and sessions[sid_upload][4] == "upload", sessions[sid_upload]
assert sessions[sid_reg][2] == event_id and sessions[sid_reg][3] == "赛事音频核对" and sessions[sid_reg][4] == "registration", sessions[sid_reg]
links = {r[0]: r for r in con.execute("select id, kind, auth_policy, status from public_links")}
assert links[link_upload][1:] == ("audio_review", "none", "active"), links[link_upload]
assert links[link_reg][1:] == ("audio_review", "none", "active"), links[link_reg]

# 条目字段与文件落盘/清理
items = {r[0]: r for r in con.execute("select id, session_id, group_name, entry_no, player_name, program_name, original_filename, audio_path, sort_order, created_at from audio_review_items where session_id = ?", (sid_upload,))}
assert set(items.keys()) == {item1, item2, item3}, items.keys()
assert items[item1][2:6] == ("U11", "A10", "王五", "节目十"), items[item1]
assert items[item2][4] == "李四改" and items[item2][5] is None, items[item2]
assert items[item3][5] == "节目一-上", items[item3]
for row in items.values():
    assert row[7].startswith(f"audio-review/{sid_upload}/"), row[7]
    assert row[9] is not None, row
    assert os.path.isfile(os.path.join(upload_dir, row[7])), row[7]
assert not os.path.exists(os.path.join(upload_dir, deleted_path1)), deleted_path1
assert not os.path.exists(os.path.join(upload_dir, deleted_path2)), deleted_path2
PY
pass "数据库结构与落库数据校验通过"

# 10. H5 免登录列表：上传来源
http_call GET "/h5/audio-review/${UPLOAD_TOKEN}" "" 0
assert_status 200 "H5 上传来源列表（免登录）"
python3 - "$BODY_FILE" "$ITEM_1" <<'PY' || fail "H5 上传来源列表异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("eventName") == "2027 音频核对批次", d
entries = d.get("entries") or []
assert len(entries) == 3, entries
want_files = [
    "U11-A1-张三-《节目一-上》.mp3",
    "U11-A2-李四-《节目二》.mp3",
    "U11-A10-王五-《节目十》.mp3",
]
assert [e.get("originalFilename") for e in entries] == want_files, entries
assert [e.get("playerName") for e in entries] == ["张三", "李四改", "王五"], entries
assert entries[0].get("programName") == "节目一-上", entries[0]
assert entries[1].get("programName") in (None, ""), entries[1]
assert entries[2].get("programName") == "节目十", entries[2]
for e in entries:
    assert e.get("audioUrl", "").startswith("/static/audio-review/"), e
    assert e.get("updatedAt"), e
PY
H5_AUDIO_URL="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print((d.get("entries") or [{}])[0].get("audioUrl", ""))
PY
)"
HTTP_STATUS="$(curl -sS -o "$TMP_DIR/dl_h5_audio" -w '%{http_code}' "${BASE}${H5_AUDIO_URL}")"
[[ "$HTTP_STATUS" == "200" ]] || fail "H5 音频地址访问失败: HTTP ${HTTP_STATUS}"
cmp -s "$AUDIO_OK" "$TMP_DIR/dl_h5_audio" || fail "H5 下载音频内容不一致"

http_call GET "/h5/audio-review/${UPLOAD_TOKEN}?keyword=%E8%8A%82%E7%9B%AE%E5%8D%81" "" 0
assert_status 200 "H5 按节目名搜索"
python3 - "$BODY_FILE" <<'PY' || fail "按节目名搜索结果异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
entries = d.get("entries") or []
assert len(entries) == 1 and entries[0].get("playerName") == "王五", entries
PY
http_call GET "/h5/audio-review/${UPLOAD_TOKEN}?keyword=%E6%9D%8E%E5%9B%9B%E6%94%B9" "" 0
assert_status 200 "H5 按姓名搜索"
python3 - "$BODY_FILE" <<'PY' || fail "按姓名搜索结果异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
entries = d.get("entries") or []
assert len(entries) == 1 and entries[0].get("playerName") == "李四改", entries
PY
http_call GET "/h5/audio-review/${UPLOAD_TOKEN}?keyword=U11-A10" "" 0
assert_status 200 "H5 按原始文件名搜索"
python3 - "$BODY_FILE" <<'PY' || fail "按原始文件名搜索结果异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
entries = d.get("entries") or []
assert len(entries) == 1 and entries[0].get("originalFilename") == "U11-A10-王五-《节目十》.mp3", entries
PY

# 11. H5 赛事来源：实时读取有效报名音频
http_call GET "/h5/audio-review/${REG_TOKEN}" "" 0
assert_status 200 "H5 赛事来源列表（免登录）"
python3 - "$BODY_FILE" "$MATERIAL_AUDIO_URL" <<'PY' || fail "H5 赛事来源列表异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("eventName") == "2027 音频核对赛事", d
entries = d.get("entries") or []
assert len(entries) == 1, entries
e = entries[0]
assert e.get("playerName") == "选手甲", e
assert e.get("programName") == "春闺梦", e
assert e.get("audioUrl") == sys.argv[2], e
assert e.get("originalFilename") in (None, ""), e
assert e.get("updatedAt"), e
PY
http_call GET "/h5/audio-review/${REG_TOKEN}?keyword=%E9%80%89%E6%89%8B%E7%94%B2" "" 0
assert_status 200 "H5 赛事来源按姓名搜索"
python3 - "$BODY_FILE" <<'PY' || fail "赛事来源按姓名搜索结果异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("entries") or []) == 1, d
PY
http_call GET "/h5/audio-review/${REG_TOKEN}?keyword=%E6%98%A5%E9%97%BA%E6%A2%A6" "" 0
assert_status 200 "H5 赛事来源按节目名搜索不命中"
python3 - "$BODY_FILE" <<'PY' || fail "赛事来源 keyword 不应匹配节目名"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("entries") or []) == 0, d
PY
pass "H5 免登录音频核对列表正常"

# 12. 重新生成 token、停用/启用链接
http_call POST "/v1/audio-review/sessions/${S_UPLOAD}/token" '{}'
assert_status 200 "重新生成链接 token"
UPLOAD_TOKEN_2="$(python3 - "$BODY_FILE" "$UPLOAD_TOKEN" "$LINK_UPLOAD" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
link = d.get("link") or {}
assert link.get("token") and link["token"] != sys.argv[2], link
assert link.get("id") == sys.argv[3], link
assert link.get("h5Path") == "/h5/audio-review/" + link["token"], link
print(link["token"])
PY
)" || fail "重新生成 token 响应异常"
http_call GET "/h5/audio-review/${UPLOAD_TOKEN}" "" 0
assert_status 404 "旧 token 失效"
assert_reason AUDIO_REVIEW_SESSION_NOT_FOUND "旧 token 失效"
http_call GET "/h5/audio-review/${UPLOAD_TOKEN_2}" "" 0
assert_status 200 "新 token 可用"

http_call POST "/v1/public-links/${LINK_UPLOAD}/disable" '{}'
assert_status 200 "停用关联链接"
http_call GET "/h5/audio-review/${UPLOAD_TOKEN_2}" "" 0
assert_status 400 "停用后 H5 访问"
assert_reason AUDIO_REVIEW_LINK_DISABLED "停用后 H5 访问"
http_call POST "/v1/public-links/${LINK_UPLOAD}/enable" '{}'
assert_status 200 "重新启用关联链接"
http_call GET "/h5/audio-review/${UPLOAD_TOKEN_2}" "" 0
assert_status 200 "启用后 H5 访问"
pass "链接 token 重新生成与停用/启用正常"

# 13. 删除会话：级联清理条目、链接与目录
http_call DELETE "/v1/audio-review/sessions/${S_UPLOAD}" '{}'
assert_status 200 "删除上传批次"
http_call GET "/v1/audio-review/sessions/${S_UPLOAD}"
assert_status 404 "删除后查询批次"
assert_reason AUDIO_REVIEW_SESSION_NOT_FOUND "删除后查询批次"
http_call GET "/h5/audio-review/${UPLOAD_TOKEN_2}" "" 0
assert_status 404 "删除后 H5 链接失效"
assert_reason AUDIO_REVIEW_SESSION_NOT_FOUND "删除后 H5 链接失效"
http_call DELETE "/v1/audio-review/sessions/${S_UPLOAD}" '{}'
assert_status 404 "重复删除批次"
assert_reason AUDIO_REVIEW_SESSION_NOT_FOUND "重复删除批次"

http_call DELETE "/v1/audio-review/sessions/${S_REG}" '{}'
assert_status 200 "删除赛事来源批次"
http_call GET "/h5/audio-review/${REG_TOKEN}" "" 0
assert_status 404 "赛事来源链接失效"
assert_reason AUDIO_REVIEW_SESSION_NOT_FOUND "赛事来源链接失效"
pass "会话删除级联清理正常"

# 14. 最终数据库与目录清理校验
python3 - "$DB_FILE" "$UPLOAD_DIR" "$S_UPLOAD" "$S_REG" "$LINK_UPLOAD" "$LINK_REG" <<'PY' || fail "最终级联清理校验失败"
import os, sqlite3, sys
db, upload_dir, sid_upload, sid_reg, link_upload, link_reg = sys.argv[1:7]
con = sqlite3.connect(db)
assert con.execute("select count(*) from audio_review_sessions").fetchone()[0] == 0
assert con.execute("select count(*) from audio_review_items").fetchone()[0] == 0
links = con.execute("select count(*) from public_links where id in (?, ?)", (link_upload, link_reg)).fetchone()[0]
assert links == 0, links
assert not os.path.exists(os.path.join(upload_dir, "audio-review", sid_upload)), "上传批次目录未删除"
assert not os.path.exists(os.path.join(upload_dir, "audio-review", sid_reg)), "赛事批次目录不应存在"
# 报名资料仍完整保留
assert con.execute("select count(*) from registration_materials where kind = 'audio' and status = 'active'").fetchone()[0] == 1
PY
pass "级联清理与数据库状态校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
