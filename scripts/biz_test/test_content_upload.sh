#!/usr/bin/env bash
# 内容图片上传管理（T24）流程测试脚本
# 覆盖：official_account 图片上传（png/jpg、Content-Type 与魔数校验、≤2MB） ->
#       落盘 uploads/content/ 随机文件名 -> settings.value.image_url 更新与字段保留 ->
#       返回完整配置 -> 静态访问/不可枚举/无目录列表 ->
#       权限隔离（admin/super_admin 可用，cs 403，未登录 401） -> 操作日志 ->
#       现有 value 非合法 JSON 与种子行缺失边界。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18124}"
GRPC_PORT="${GRPC_PORT:-19124}"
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
CS_JAR="$TMP_DIR/cs_cookies.txt"
ADMIN2_JAR="$TMP_DIR/admin2_cookies.txt"
touch "$JAR" "$CS_JAR" "$ADMIN2_JAR"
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
# jar_call <jar> <method> <path> [data]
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

# http_call <method> <path> [data] [use_cookie]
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

# upload_image <jar|""> <key> <file> <filename> <content_type>
# jar 为空表示不带登录凭证
upload_image() {
  local jar="$1" key="$2" file="$3" filename="$4" content_type="$5"
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
    -H 'Accept: application/protojson')
  if [[ -n "$jar" ]]; then
    args+=(-b "$jar" -c "$jar")
  fi
  args+=(-F "file=@${file};filename=${filename};type=${content_type}")
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}/v1/contents/${key}/image")" || fail "上传失败 ${key}"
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

# 1. 构建并启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
UWUM_UPLOAD_DIR="$UPLOAD_DIR" WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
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

# 2. 初始化管理员并准备角色
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "种子管理员登录"
http_call POST /v1/admins/create '{"admin":{"username":"cs01","password":"Init@12345","role":"cs","name":"客服小李"}}'
assert_status 200 "创建客服账号"
http_call POST /v1/admins/create '{"admin":{"username":"admin2","password":"Admin@12345","role":"admin","name":"管理员乙"}}'
assert_status 200 "创建普通管理员"
login_jar "$CS_JAR" cs01 "Init@12345"
assert_status 200 "客服登录"
login_jar "$ADMIN2_JAR" admin2 "Admin@12345"
assert_status 200 "普通管理员登录"
pass "角色账号准备完成"

# 3. 生成测试图片
PNG_OK="$TMP_DIR/qr.png"
JPG_OK="$TMP_DIR/qr.jpg"
PNG_FAKE="$TMP_DIR/fake.png"
BIG_PNG="$TMP_DIR/big.png"
python3 - "$PNG_OK" "$JPG_OK" "$PNG_FAKE" "$BIG_PNG" <<'PY'
import base64, struct, sys, zlib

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

png_ok, jpg_ok, png_fake, big_png = sys.argv[1:5]
make_png(png_ok, 32, 32, (30, 120, 200))
# 合法最小 JPEG（1x1）
with open(jpg_ok, "wb") as f:
    f.write(base64.b64decode(
        "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDL/wAALCAABAAEBAREA/8QAFAABAAAAAAAAAAAAAAAAAAAACf/EABQQAQAAAAAAAAAAAAAAAAAAAAD/2gAIAQEAAD8AVN//2Q=="))
with open(png_fake, "wb") as f:
    f.write(b"this is not a png")
# 超过 2MB 的 PNG（魔数合法，大小超限）
with open(big_png, "wb") as f:
    f.write(open(png_ok, "rb").read())
    f.write(b"\x00" * (2 * 1024 * 1024 + 16))
PY
pass "测试图片生成完成"

# 4. 鉴权与 key 校验
upload_image "" official_account "$PNG_OK" qr.png image/png
assert_status 401 "未登录上传"
upload_image "$CS_JAR" official_account "$PNG_OK" qr.png image/png
assert_status 403 "客服上传图片"
assert_reason PERMISSION_DENIED "客服上传图片"
upload_image "$JAR" announcement "$PNG_OK" qr.png image/png
assert_status 400 "非 official_account key"
assert_reason INVALID_CONTENT_PARAMETER "非 official_account key"
upload_image "$JAR" unknown_key "$PNG_OK" qr.png image/png
assert_status 404 "未注册 key"
assert_reason CONTENT_NOT_FOUND "未注册 key"
# 失败的请求不应生成文件
[ ! -d "$UPLOAD_DIR/content" ] || [[ "$(find "$UPLOAD_DIR/content" -type f | wc -l | tr -d ' ')" == "0" ]] || fail "非法请求不应落盘文件"
pass "未登录/客服/非支持 key 校验正常"

# 5. 预置 official_account 其他字段，admin 上传 PNG
http_call PUT /v1/contents/official_account '{"value":"{\"title\":\"优舞盟公众号\",\"enabled\":true}"}'
assert_status 200 "预置公众号内容"
upload_image "$ADMIN2_JAR" official_account "$PNG_OK" qr.png image/png
assert_status 200 "普通管理员上传 PNG"
PNG_URL="$(python3 - "$BODY_FILE" "$PNG_OK" <<'PY'
import json, os, re, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("key") == "official_account", d
assert d.get("updatedAt"), d
v = json.loads(d.get("value", ""))
assert v.get("title") == "优舞盟公众号", v
assert v.get("enabled") is True, v
url = v.get("image_url", "")
assert re.fullmatch(r"/static/content/[0-9a-fA-F-]{36}\.png", url), url
assert os.path.getsize(sys.argv[2]) > 0
print(url)
PY
)" || fail "上传 PNG 响应异常"
PNG_PATH="${PNG_URL#/static/}"
[ -f "$UPLOAD_DIR/${PNG_PATH}" ] || fail "PNG 未落盘到 uploads/content/: ${PNG_PATH}"
cmp -s "$PNG_OK" "$UPLOAD_DIR/${PNG_PATH}" || fail "落盘 PNG 内容不一致"
# 返回内容与公开读取一致
http_call GET /v1/contents/official_account "" 0
assert_status 200 "公开读取公众号配置"
python3 - "$BODY_FILE" "$PNG_URL" <<'PY' || fail "公开读取配置未包含新 image_url"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
v = json.loads(d.get("value", ""))
assert v.get("image_url") == sys.argv[2], v
assert v.get("title") == "优舞盟公众号" and v.get("enabled") is True, v
PY
pass "PNG 上传/落盘/settings 更新/返回配置正常"

# 6. 静态访问：免登录可访问、内容一致、无目录列表、不可枚举
HTTP_STATUS="$(curl -sS -o "$TMP_DIR/dl.png" -w '%{http_code}' "${BASE}${PNG_URL}")"
[[ "$HTTP_STATUS" == "200" ]] || fail "静态访问图片失败: HTTP ${HTTP_STATUS}"
cmp -s "$PNG_OK" "$TMP_DIR/dl.png" || fail "静态下载内容不一致"
for p in "/static/content/" "/static/content" "/static/content/random.png"; do
  HTTP_STATUS="$(curl -sS -o /dev/null -w '%{http_code}' "${BASE}${p}")"
  [[ "$HTTP_STATUS" == "404" ]] || fail "静态路径 ${p} 期望 404，实际 ${HTTP_STATUS}"
done
# 路径穿越不得读到上传目录之外的文件（服务可能先做 path clean 重定向）
HTTP_STATUS="$(curl -sS --path-as-is -o /dev/null -w '%{http_code}' "${BASE}/static/content/../../etc/passwd")"
[[ "$HTTP_STATUS" == "404" || "$HTTP_STATUS" == "301" ]] || fail "路径穿越期望 404/301，实际 ${HTTP_STATUS}"
pass "静态访问与不可枚举/无目录列表正常"

# 7. 上传 JPEG（超级管理员），旧 image_url 变更
upload_image "$JAR" official_account "$JPG_OK" qr.jpg image/jpeg
assert_status 200 "超级管理员上传 JPEG"
JPG_URL="$(python3 - "$BODY_FILE" <<'PY'
import json, re, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
v = json.loads(d.get("value", ""))
url = v.get("image_url", "")
assert re.fullmatch(r"/static/content/[0-9a-fA-F-]{36}\.jpg", url), url
assert v.get("title") == "优舞盟公众号" and v.get("enabled") is True, v
print(url)
PY
)" || fail "上传 JPEG 响应异常"
JPG_PATH="${JPG_URL#/static/}"
[ -f "$UPLOAD_DIR/${JPG_PATH}" ] || fail "JPEG 未落盘到 uploads/content/: ${JPG_PATH}"
HTTP_STATUS="$(curl -sS -o "$TMP_DIR/dl.jpg" -w '%{http_code}' "${BASE}${JPG_URL}")"
[[ "$HTTP_STATUS" == "200" ]] || fail "静态访问 JPEG 失败: HTTP ${HTTP_STATUS}"
cmp -s "$JPG_OK" "$TMP_DIR/dl.jpg" || fail "静态下载 JPEG 内容不一致"
pass "JPEG 上传与静态访问正常"

# 8. 文件校验：类型/魔数/大小/缺文件
upload_image "$JAR" official_account "$PNG_OK" qr.png image/jpeg
assert_status 400 "PNG 声明为 JPEG"
assert_reason INVALID_CONTENT_PARAMETER "PNG 声明为 JPEG"
upload_image "$JAR" official_account "$PNG_FAKE" fake.png image/png
assert_status 400 "伪造 PNG 内容"
assert_reason INVALID_CONTENT_PARAMETER "伪造 PNG 内容"
upload_image "$JAR" official_account "$PNG_OK" qr.png application/octet-stream
assert_status 400 "非图片 Content-Type"
assert_reason INVALID_CONTENT_PARAMETER "非图片 Content-Type"
upload_image "$JAR" official_account "$BIG_PNG" big.png image/png
assert_status 400 "超过 2MB"
assert_reason INVALID_CONTENT_PARAMETER "超过 2MB"
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X POST \
  -b "$JAR" -H 'Accept: application/protojson' -F 'unused=1' \
  "${BASE}/v1/contents/official_account/image")" || fail "缺少文件请求失败"
assert_status 400 "缺少文件字段"
assert_reason INVALID_CONTENT_PARAMETER "缺少文件字段"
# 失败上传不改变当前配置
http_call GET /v1/contents/official_account "" 0
python3 - "$BODY_FILE" "$JPG_URL" <<'PY' || fail "失败上传不应修改配置"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert json.loads(d.get("value", "")).get("image_url") == sys.argv[2], d
PY
pass "图片格式/Content-Type/魔数/大小校验正常"

# 9. 操作日志：admin.content.upload_image，target settings/official_account，detail 含新旧 URL
http_call GET "/v1/admin-logs?action=admin.content.upload_image&target_type=settings&target_id=official_account&page_size=10"
assert_status 200 "查询上传审计日志"
python3 - "$BODY_FILE" "$PNG_URL" "$JPG_URL" <<'PY' || fail "上传审计日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 2, logs
newest, older = logs  # 按创建时间倒序
assert newest.get("action") == "admin.content.upload_image", newest
assert newest.get("targetType") == "settings" and newest.get("targetId") == "official_account", newest
assert newest.get("adminId"), newest
d = json.loads(newest.get("detail", ""))
assert d.get("old_image_url") == sys.argv[2], d
assert d.get("new_image_url") == sys.argv[3], d
assert d.get("file_name") == sys.argv[3].rsplit("/", 1)[-1], d
d2 = json.loads(older.get("detail", ""))
assert d2.get("old_image_url") == "", d2
assert d2.get("new_image_url") == sys.argv[2], d2
PY
pass "上传操作日志记录正常"

# 10. 现有 value 非合法 JSON：拒绝上传，不覆盖数据、不落盘新文件
BEFORE_FILES="$(find "$UPLOAD_DIR/content" -type f | wc -l | tr -d ' ')"
python3 - "$DB_FILE" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
con.execute("update settings set value = ? where key = 'official_account'", ("not-json",))
con.commit()
con.close()
PY
upload_image "$JAR" official_account "$PNG_OK" qr.png image/png
assert_status 400 "现有配置非法 JSON"
assert_reason INVALID_CONTENT_PARAMETER "现有配置非法 JSON"
AFTER_FILES="$(find "$UPLOAD_DIR/content" -type f | wc -l | tr -d ' ')"
[[ "$AFTER_FILES" == "$BEFORE_FILES" ]] || fail "非法 JSON 配置不应落盘新文件"
python3 - "$DB_FILE" <<'PY' || fail "非法 JSON 配置不应被覆盖"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
val = con.execute("select value from settings where key = 'official_account'").fetchone()[0]
assert val == "not-json", val
PY
pass "现有 value 非合法 JSON 行为正常"

# 11. 种子行缺失：上传后创建仅含 image_url 的配置
python3 - "$DB_FILE" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
con.execute("delete from settings where key = 'official_account'")
con.commit()
con.close()
PY
upload_image "$JAR" official_account "$PNG_OK" qr.png image/png
assert_status 200 "配置缺失时上传"
python3 - "$BODY_FILE" <<'PY' || fail "配置缺失上传结果异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("key") == "official_account" and d.get("updatedAt"), d
v = json.loads(d.get("value", ""))
assert list(v.keys()) == ["image_url"] and v["image_url"].startswith("/static/content/"), v
PY
pass "配置缺失时上传正常"

# 12. 数据库落库校验：settings 与 admin_logs
python3 - "$DB_FILE" "$PNG_URL" "$JPG_URL" <<'PY' || fail "数据库落库校验失败"
import json, sqlite3, sys
con = sqlite3.connect(sys.argv[1])
val = con.execute("select value from settings where key = 'official_account'").fetchone()[0]
v = json.loads(val)
assert v["image_url"].startswith("/static/content/"), v
logs = con.execute("select action, target_type, target_id, detail from admin_logs where action = 'admin.content.upload_image' order by created_at").fetchall()
assert len(logs) == 3, logs
for action, tt, tid, detail in logs:
    assert tt == "settings" and tid == "official_account", (action, tt, tid)
    d = json.loads(detail)
    assert "old_image_url" in d and "new_image_url" in d and d.get("file_name"), d
con.close()
PY
pass "settings 与 admin_logs 落库正常"

echo "ALL PASS (${pass_count} groups)"
