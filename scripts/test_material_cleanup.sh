#!/usr/bin/env bash
# 赛后媒体清理与归档联动（T20）流程测试脚本
# 覆盖：归档 zip 导出（清理前含照片/音频）-> finished 且超过延迟后调度任务删除
#       uploads/materials/{event_id}/ 与兼容 uploads/{event_id}/ -> registration_materials 置
#       cleaned/cleaned_at -> events.materials_cleaned_at 幂等 -> 保留文本资料与头像 ->
#       admin.event.materials_cleaned 系统审计 -> 清理后归档为空、未到期赛事不被清理。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18120}"
GRPC_PORT="${GRPC_PORT:-19120}"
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
scheduler:
  status_tick_seconds: 1
  task_timeout_seconds: 5
  material_cleanup_delay_hours: 1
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
    tail -50 "$TMP_DIR/server.log" >&2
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

upload_call() {
  local method="$1" reg="$2" kind="$3" file="$4" filename="$5"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -b "$JAR" -c "$JAR" -H 'Accept: application/protojson' \
    -F "${kind}=@${file};filename=${filename}" \
    "${BASE}/v1/registrations/${reg}/materials/${kind}")" || fail "上传失败 ${method} ${kind}"
}

download_get() {
  local path="$1" out="$2"
  HTTP_STATUS="$(curl -sS -o "$out" -w '%{http_code}' -b "$JAR" "${BASE}${path}")" || fail "下载失败 ${path}"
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

assert_field() {
  local field="$1" expected="$2" desc="$3"
  local got
  got="$(json_field "$field" || true)"
  if [[ "$got" != "$expected" ]]; then
    fail "${desc}: 字段 ${field} 期望 ${expected}，实际 ${got}"
  fi
}

sql_run() {
  python3 - "$DB_FILE" "$@" <<'PY'
import sqlite3, sys
db, sql = sys.argv[1], sys.argv[2]
args = sys.argv[3:]
con = sqlite3.connect(db)
con.execute(sql, args)
con.commit()
con.close()
PY
}

wait_event_cleaned() {
  local event_id="$1"
  local i got
  for i in $(seq 1 40); do
    http_call GET "/v1/events/${event_id}"
    got="$(json_field materialsCleanedAt || true)"
    if [[ -n "$got" ]]; then
      return 0
    fi
    sleep 0.25
  done
  fail "等待赛事 ${event_id} 媒体清理超时"
}

# 1. 启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
UWUM_UPLOAD_DIR="$UPLOAD_DIR" WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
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
pass "服务启动成功（短 tick + 媒体清理延迟配置） (${BASE})"

go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"

# 2. 生成测试照片与音频
PHOTO="$TMP_DIR/photo.png"
AUDIO="$TMP_DIR/audio.mp3"
python3 - "$PHOTO" "$AUDIO" <<'PY'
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

make_png(sys.argv[1], 64, 48, (200, 30, 30))
make_mp3(sys.argv[2], 10)
PY

# 3. 基础数据：赛事、组别、选手、已支付报名订单
SEASON_ID="01920000-0000-7000-8000-000000001120"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 媒体清理测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\",\"material_check_at\":\"2030-01-01T00:00:00Z\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"
http_call POST /v1/players '{"player":{"name":"清理选手甲"},"id_card":"110101201801011201"}'
assert_status 200 "创建选手"
PLAYER_ID="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_ID}\"}"
assert_status 200 "创建报名单"
REG_ID="$(json_field id)"
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${REG_ID}\",\"name_snapshot\":\"报名费\",\"unit_price\":100,\"quantity\":1}]}"
assert_status 200 "创建订单"
ORDER_ID="$(json_field id)"
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER_ID}\",\"transaction_id\":\"4200012001\",\"amount\":100,\"status\":\"success\"}"
assert_status 200 "支付订单"

# 另建一个已结束但未超延迟的赛事（不应被清理）
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 未到期清理测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\"}}"
assert_status 200 "创建未到期赛事"
EVENT_RECENT="$(json_field id)"

# 4. 上传照片/音频并保存文本资料（清理前归档应含 2 个文件）
http_call PUT "/v1/registrations/${REG_ID}/materials" '{"program_name":"春闺梦","teacher_name":"王老师","work_intro":"保留的文本资料"}'
assert_status 200 "保存文本资料"
upload_call PUT "$REG_ID" photo "$PHOTO" id.png
assert_status 200 "上传证件照"
PHOTO_PATH="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print((d.get("photo") or {}).get("path", ""))
PY
)"
upload_call POST "$REG_ID" audio "$AUDIO" dance.mp3
assert_status 200 "上传音频"
AUDIO_PATH="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print((d.get("audio") or {}).get("path", ""))
PY
)"
[[ "$PHOTO_PATH" == materials/${EVENT_ID}/* ]] || fail "照片路径异常: ${PHOTO_PATH}"
[[ "$AUDIO_PATH" == materials/${EVENT_ID}/* ]] || fail "音频路径异常: ${AUDIO_PATH}"
AVATAR_PATH="$(python3 - "$DB_FILE" "$PLAYER_ID" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
print(con.execute("select avatar_path from players where id=?", (sys.argv[2],)).fetchone()[0])
PY
)"
[[ -f "$UPLOAD_DIR/$PHOTO_PATH" && -f "$UPLOAD_DIR/$AUDIO_PATH" && -f "$UPLOAD_DIR/$AVATAR_PATH" ]] || fail "上传后媒体/头像文件应存在"

# 兼容旧文档路径的遗留目录
mkdir -p "$UPLOAD_DIR/$EVENT_ID"
echo legacy > "$UPLOAD_DIR/$EVENT_ID/legacy.jpg"

download_get "/v1/events/${EVENT_ID}/materials/archive" "$TMP_DIR/archive_before.zip"
assert_status 200 "清理前归档导出"
python3 - "$TMP_DIR/archive_before.zip" "$PHOTO_PATH" "$AUDIO_PATH" <<'PY' || fail "清理前归档内容异常"
import sys, zipfile
z = zipfile.ZipFile(sys.argv[1])
names = z.namelist()
assert len([n for n in names if n.endswith(".jpg") or n.endswith(".png") or ".mp3" in n]) >= 2, names
PY
pass "清理前文本资料、照片/音频与归档导出准备完成"

# 5. 将主赛事置为已结束且超过延迟，等待调度器清理
sql_run "update events set status='finished', updated_at=? where id=?" "2020-01-01 00:00:00 +0000 UTC" "$EVENT_ID"
sql_run "update events set status='finished', updated_at=? where id=?" "$(date -u '+%Y-%m-%d %H:%M:%S') +0000 UTC" "$EVENT_RECENT"
wait_event_cleaned "$EVENT_ID"
CLEANED_AT="$(json_field materialsCleanedAt)"
[[ -n "$CLEANED_AT" ]] || fail "应写入 materials_cleaned_at"
# 幂等：多等两个 tick，清理时间与审计记录不重复
sleep 2.2
http_call GET "/v1/events/${EVENT_ID}"
assert_field materialsCleanedAt "$CLEANED_AT" "重复 tick 不刷新 materials_cleaned_at"
pass "赛事结束后超过延迟自动清理媒体并写 materials_cleaned_at"

# 6. 未到期赛事不被清理
http_call GET "/v1/events/${EVENT_RECENT}"
assert_status 200 "查询未到期赛事"
python3 - "$BODY_FILE" <<'PY' || fail "未到期赛事不应清理"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert not d.get("materialsCleanedAt"), d
PY
pass "未超过延迟的 finished 赛事不被清理"

# 7. 文件、资料状态、文本/头像保留、归档为空、审计与数据库校验
[[ ! -e "$UPLOAD_DIR/materials/${EVENT_ID}" ]] || fail "materials/{event_id} 目录应已删除"
[[ ! -e "$UPLOAD_DIR/${EVENT_ID}" ]] || fail "兼容 {event_id} 目录应已删除"
[[ -f "$UPLOAD_DIR/$AVATAR_PATH" ]] || fail "头像文件应保留"
download_get "/static/$AVATAR_PATH" "$TMP_DIR/avatar_dl.jpg"
assert_status 200 "清理后头像静态访问"
download_get "/static/$PHOTO_PATH" "$TMP_DIR/photo_dl.png"
assert_status 404 "清理后照片静态访问应 404"
download_get "/v1/events/${EVENT_ID}/materials/archive" "$TMP_DIR/archive_after.zip"
assert_status 200 "清理后归档导出"
python3 - "$TMP_DIR/archive_after.zip" <<'PY' || fail "清理后归档应为空"
import sys, zipfile
z = zipfile.ZipFile(sys.argv[1])
assert len(z.namelist()) == 0, z.namelist()
PY

python3 - "$DB_FILE" "$EVENT_ID" "$REG_ID" "$PLAYER_ID" "$AVATAR_PATH" <<'PY' || fail "数据库/审计校验失败"
import json, sqlite3, sys
(db, event_id, reg_id, player_id, avatar_path) = sys.argv[1:6]
con = sqlite3.connect(db)
ev = con.execute("select status, materials_cleaned_at from events where id=?", (event_id,)).fetchone()
assert ev[0] == "finished" and ev[1], ev

rows = con.execute(
    "select kind, status, cleaned_at from registration_materials where registration_id=? order by kind", (reg_id,)
).fetchall()
assert len(rows) == 2, rows
for kind, status, cleaned_at in rows:
    assert status == "cleaned" and cleaned_at is not None, (kind, status, cleaned_at)

# 文本资料与头像保留
form = con.execute("select program_name, teacher_name, work_intro from registration_forms where registration_id=?", (reg_id,)).fetchone()
assert form == ("春闺梦", "王老师", "保留的文本资料"), form
player = con.execute("select avatar_path from players where id=?", (player_id,)).fetchone()
assert player and player[0] == avatar_path, player

logs = con.execute(
    "select admin_id, target_type, target_id, detail from admin_logs where action='admin.event.materials_cleaned' order by rowid"
).fetchall()
assert len(logs) == 1, logs
admin_id, target_type, target_id, detail = logs[0]
assert admin_id is None and target_type == "event" and target_id == event_id, logs[0]
after = json.loads(detail)["after"]
assert after.get("event_name") == "2027 媒体清理测试赛", after
assert int(after.get("cleaned_materials")) == 2, after
assert after.get("materials_cleaned_at"), after
PY

if grep -q "event=job.failed" "$TMP_DIR/server.log"; then
  fail "调度任务不应出现 job.failed"
fi
pass "媒体目录删除、资料 cleaned、文本与头像保留、归档为空、审计与幂等校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
