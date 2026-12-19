#!/usr/bin/env bash
# 抽签 Excel 导入导出与赛事媒体归档 zip 测试脚本（T23）
# 覆盖：导入预览（表头定位/匹配建档/warnings/错误行阻断）、确认发布（自定义名称/关联赛事）、
#       关联赛事覆盖重导入（清空结果与短信记录并沿用 token）、抽签结果 xlsx 导出（脱敏/文本列/审计）、
#       赛事媒体归档 zip（目录结构/UTF-8 标志/筛选/空 zip/审计）、权限 401/403。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18123}"
GRPC_PORT="${GRPC_PORT:-19123}"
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
    timeout: 20s
  grpc:
    addr: 127.0.0.1:${GRPC_PORT}
    timeout: 20s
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
HEADER_FILE="$TMP_DIR/headers.txt"
DL_FILE="$TMP_DIR/download.bin"

pass_count=0
fail() {
  echo "FAIL: $*" >&2
  if [[ -f "$BODY_FILE" ]]; then echo "响应体: $(head -c 2000 "$BODY_FILE")" >&2; fi
  if [[ -f "$TMP_DIR/server.log" ]]; then
    echo "--- server.log 末尾 ---" >&2
    tail -40 "$TMP_DIR/server.log" >&2
  fi
  if [[ -f "$HEADER_FILE" ]]; then echo "--- headers ---" >&2; head -20 "$HEADER_FILE" >&2; fi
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
  if [[ -n "$data" ]]; then args+=(--data "$data"); fi
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "请求失败 ${method} ${path}"
}

jar_call() {
  local jar="$1" method="$2" path="$3" data="${4:-}"
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X "$method" \
    -H 'Accept: application/protojson' -H 'Content-Type: application/protojson' \
    -b "$jar" -c "$jar")
  if [[ -n "$data" ]]; then args+=(--data "$data"); fi
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "请求失败 ${method} ${path}"
}

# multipart_call <jar|-> <path> <xlsx-file> [extra -F form fields...]
multipart_call() {
  local jar="$1" path="$2" file="$3"
  shift 3
  local args=(-sS -o "$BODY_FILE" -w '%{http_code}' -X POST -H 'Accept: application/protojson')
  if [[ "$jar" != "-" ]]; then args+=(-b "$jar" -c "$jar"); fi
  if [[ -n "$file" ]]; then args+=(-F "file=@${file};filename=lottery.xlsx"); fi
  local field
  for field in "$@"; do args+=(-F "$field"); done
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "请求失败 POST ${path}"
}

# upload_call <reg-id> <kind> <file> <filename>
upload_call() {
  local reg="$1" kind="$2" file="$3" filename="$4"
  HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X PUT \
    -b "$JAR" -c "$JAR" -H 'Accept: application/protojson' \
    -F "${kind}=@${file};filename=${filename}" \
    "${BASE}/v1/registrations/${reg}/materials/${kind}")" || fail "上传失败 ${kind}"
}

download_call() {
  local jar="$1" path="$2" out="$3"
  local args=(-sS -D "$HEADER_FILE" -o "$out" -w '%{http_code}')
  if [[ "$jar" != "-" ]]; then args+=(-b "$jar" -c "$jar"); fi
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "下载失败 ${path}"
  if [[ "$HTTP_STATUS" != "200" && "$out" != "$BODY_FILE" ]]; then cp "$out" "$BODY_FILE"; fi
  CONTENT_TYPE="$(tr -d '\r' < "$HEADER_FILE" | awk '/^[Cc]ontent-[Tt]ype:/{sub(/^[^:]*:[[:space:]]*/, ""); print; exit}')"
  CONTENT_DISPOSITION="$(tr -d '\r' < "$HEADER_FILE" | awk '/^[Cc]ontent-[Dd]isposition:/{sub(/^[^:]*:[[:space:]]*/, ""); print; exit}')"
}
CONTENT_TYPE=""
CONTENT_DISPOSITION=""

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
  if [[ "$got" != "$expected" ]]; then fail "${desc}: 期望 reason=${expected}，实际=${got}"; fi
}

# make_xlsx <out> <spec-json-file>：用标准库生成最小 xlsx（inlineStr），rows 为二维字符串数组
make_xlsx() {
  local out="$1" spec="$2"
  python3 - "$out" "$spec" <<'PY'
import json, sys, zipfile
from xml.sax.saxutils import escape
out, spec = sys.argv[1:3]
rows = json.load(open(spec, encoding="utf-8"))

def col_name(idx):
    s = ""
    idx += 1
    while idx:
        idx, rem = divmod(idx - 1, 26)
        s = chr(65 + rem) + s
    return s

sheet_rows = []
for r, row in enumerate(rows, start=1):
    cells = []
    for c, val in enumerate(row):
        if val is None:
            val = ""
        ref = f"{col_name(c)}{r}"
        if val == "":
            continue
        cells.append(f'<c r="{ref}" t="inlineStr"><is><t xml:space="preserve">{escape(str(val))}</t></is></c>')
    sheet_rows.append(f'<row r="{r}">{"".join(cells)}</row>')
sheet_xml = ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
    '<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>'
    + "".join(sheet_rows) + '</sheetData></worksheet>')
content_types = ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
    '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
    '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
    '<Default Extension="xml" ContentType="application/xml"/>'
    '<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>'
    '<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>'
    '</Types>')
rels = ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
    '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
    '<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>'
    '</Relationships>')
workbook = ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
    '<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" '
    'xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">'
    '<sheets><sheet name="抽签名单" sheetId="1" r:id="rId1"/></sheets></workbook>')
wb_rels = ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
    '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
    '<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>'
    '</Relationships>')
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
    z.writestr("[Content_Types].xml", content_types)
    z.writestr("_rels/.rels", rels)
    z.writestr("xl/workbook.xml", workbook)
    z.writestr("xl/_rels/workbook.xml.rels", wb_rels)
    z.writestr("xl/worksheets/sheet1.xml", sheet_xml)
PY
}

# xlsx_dump <xlsx> -> JSON: {"sheets":[..], "tables": {sheet: [[...]]}, "styles": "..."}
xlsx_dump() {
  python3 - "$1" <<'PY'
import json, re, sys, zipfile
import xml.etree.ElementTree as ET
path = sys.argv[1]
ns = {"m": "http://schemas.openxmlformats.org/spreadsheetml/2006/main",
      "r": "http://schemas.openxmlformats.org/officeDocument/2006/relationships"}
with zipfile.ZipFile(path) as z:
    assert z.testzip() is None
    names = set(z.namelist())
    assert "[Content_Types].xml" in names and "xl/workbook.xml" in names, names
    shared = []
    if "xl/sharedStrings.xml" in names:
        root = ET.fromstring(z.read("xl/sharedStrings.xml"))
        for si in root.findall("m:si", ns):
            shared.append("".join(t.text or "" for t in si.iter("{%s}t" % ns["m"])))
    wb = ET.fromstring(z.read("xl/workbook.xml"))
    rels = ET.fromstring(z.read("xl/_rels/workbook.xml.rels"))
    rel_map = {r.get("Id"): r.get("Target") for r in rels}
    sheets = []
    for sh in wb.find("m:sheets", ns):
        rid = sh.get("{%s}id" % ns["r"])
        target = rel_map[rid]
        if not target.startswith("xl/"):
            target = "xl/" + target.lstrip("/")
        sheets.append((sh.get("name"), target))

    def col_index(ref):
        m = re.match(r"([A-Z]+)(\d+)", ref)
        col = 0
        for ch in m.group(1):
            col = col * 26 + (ord(ch) - ord("A") + 1)
        return col - 1

    out = {}
    sheet_names = []
    for name, target in sheets:
        sheet_names.append(name)
        root = ET.fromstring(z.read(target))
        rows = {}
        max_col = 0
        for row in root.findall(".//m:sheetData/m:row", ns):
            for c in row.findall("m:c", ns):
                ref = c.get("r")
                ci = col_index(ref)
                ri = int(re.match(r"[A-Z]+(\d+)", ref).group(1)) - 1
                max_col = max(max_col, ci)
                t = c.get("t")
                v = c.find("m:v", ns)
                if t == "s":
                    val = shared[int(v.text)] if v is not None and v.text is not None else ""
                elif t == "inlineStr":
                    val = "".join(x.text or "" for x in c.iter("{%s}t" % ns["m"]))
                else:
                    val = v.text if v is not None and v.text is not None else ""
                rows.setdefault(ri, {})[ci] = val
        matrix = []
        for ri in sorted(rows):
            matrix.append([rows[ri].get(ci, "") for ci in range(max_col + 1)])
        out[name] = matrix
    styles = z.read("xl/styles.xml").decode("utf-8", "replace") if "xl/styles.xml" in names else ""
print(json.dumps({"sheets": sheet_names, "tables": out, "styles": styles}, ensure_ascii=False))
PY
}

echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
UWUM_UPLOAD_DIR="$UPLOAD_DIR" WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 60); do
  if curl -s -o /dev/null "${BASE}/v1/lottery-sessions"; then break; fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then fail "服务启动失败"; fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/lottery-sessions" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 管理员登录与 cs 账号准备
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
ADMIN_ID="$(json_field id)"
http_call POST /v1/admins/create '{"admin":{"username":"cs01","password":"Init@12345","role":"cs","name":"客服抽签"}}'
assert_status 200 "创建 cs 账号"
jar_call "$CS_JAR" POST /v1/admins/login '{"username":"cs01","password":"Init@12345"}'
assert_status 200 "cs 登录"
pass "管理员与 cs 账号准备完成"

# 3. 生成测试 Excel
GOOD_XLSX="$TMP_DIR/good.xlsx"
DUP_XLSX="$TMP_DIR/dup.xlsx"
BADCOL_XLSX="$TMP_DIR/badcol.xlsx"
EVENT_XLSX1="$TMP_DIR/event1.xlsx"
EVENT_XLSX2="$TMP_DIR/event2.xlsx"

cat > "$TMP_DIR/good.json" <<'JSON'
[
  ["2027 舞蹈大赛抽签名单", "", "", "", "", "", ""],
  ["请勿修改表头", "", "", "", "", "", ""],
  ["序号", "姓名", "身份证号", "组别及场次", "剧目名称", "选送机构", "联系电话"],
  ["1", "张小雨", "110101201501011001", "U11 古典舞", "春闺梦", "艺校", "13800138000"],
  ["2", "王五", "110101201501011003", "U13 民族民间舞", "雀之灵", "舞团", "13900139000"],
  ["3", "赵六", "110101201501011004", "U11 古典舞", "游园惊梦", "", "12345"],
  ["4", "周七", "", "U11 古典舞", "", "", ""],
  ["5", "吴八", "12345678901234567A", "U11 古典舞", "", "", ""]
]
JSON
make_xlsx "$GOOD_XLSX" "$TMP_DIR/good.json"

cat > "$TMP_DIR/dup.json" <<'JSON'
[
  ["姓名", "身份证号", "组别及场次"],
  ["张三", "110101201501011010", "U11 古典舞"],
  ["张三", "110101201501011010", "U11 古典舞"]
]
JSON
make_xlsx "$DUP_XLSX" "$TMP_DIR/dup.json"

cat > "$TMP_DIR/badcol.json" <<'JSON'
[
  ["姓名", "组别及场次"],
  ["张三", "U11 古典舞"]
]
JSON
make_xlsx "$BADCOL_XLSX" "$TMP_DIR/badcol.json"

cat > "$TMP_DIR/event1.json" <<'JSON'
[
  ["姓名", "身份证号", "组别及场次"],
  ["张小雨", "110101201501011001", "U11 古典舞"],
  ["王五", "110101201501011003", "U11 古典舞"]
]
JSON
make_xlsx "$EVENT_XLSX1" "$TMP_DIR/event1.json"

cat > "$TMP_DIR/event2.json" <<'JSON'
[
  ["姓名", "身份证号", "组别及场次", "舞种"],
  ["赵六", "110101201501011004", "U13", "民族民间舞"]
]
JSON
make_xlsx "$EVENT_XLSX2" "$TMP_DIR/event2.json"
pass "测试 Excel 生成完成"

# 4. 权限校验：未登录 401，cs 403
for route in "/v1/lottery-sessions/import/preview" "/v1/lottery-sessions/import"; do
  multipart_call - "$route" "$GOOD_XLSX" "title=权限测试"
  assert_status 401 "未登录 ${route}"
  assert_reason UNAUTHENTICATED "未登录 reason ${route}"
  multipart_call "$CS_JAR" "$route" "$GOOD_XLSX" "title=权限测试"
  assert_status 403 "cs ${route}"
  assert_reason PERMISSION_DENIED "cs reason ${route}"
done
for route in "/v1/lottery-sessions/01920000-0000-7000-8000-000000000099/export" "/v1/events/01920000-0000-7000-8000-000000000099/materials/archive"; do
  download_call - "$route" "$DL_FILE"
  assert_status 401 "未登录 ${route}"
  assert_reason UNAUTHENTICATED "未登录 reason ${route}"
  jar_call "$CS_JAR" GET "$route"
  assert_status 403 "cs ${route}"
  assert_reason PERMISSION_DENIED "cs reason ${route}"
done
pass "权限校验正常（未登录 401 / cs 403）"

# 5. 准备基础数据：选手、赛事、报名、媒体
http_call POST /v1/players '{"player":{"name":"张小雨"},"id_card":"110101201501011001"}'
assert_status 200 "创建已有选手张小雨"
PLAYER_A="$(json_field id)"
PLAYER_A_NO="$(json_field playerNo)"

SEASON_ID="01920000-0000-7000-8000-000000003323"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 归档测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\",\"fee\":98000,\"material_check_at\":\"2030-01-01T00:00:00Z\"}}"
assert_status 200 "创建归档测试赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":10}'
assert_status 200 "创建赛事组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"

http_call POST /v1/players '{"player":{"name":"李四"},"id_card":"110101201501011005"}'
assert_status 200 "创建选手李四"
PLAYER_B="$(json_field id)"
PLAYER_B_NO="$(json_field playerNo)"

http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_A}\",\"contact_phone\":\"13800138000\"}"
assert_status 200 "创建报名甲"
REG_A="$(json_field id)"
http_call POST "/v1/registrations/${REG_A}/confirm" '{}'
assert_status 200 "确认报名甲"
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_B}\",\"contact_phone\":\"13800138001\"}"
assert_status 200 "创建报名乙"
REG_B="$(json_field id)"
http_call POST "/v1/registrations/${REG_B}/confirm" '{}'
assert_status 200 "确认报名乙"

# 生成媒体文件并上传资料
PHOTO_A="$TMP_DIR/photo_a.png"
PHOTO_B="$TMP_DIR/photo_b.png"
AUDIO_A="$TMP_DIR/audio_a.mp3"
python3 - "$PHOTO_A" "$PHOTO_B" "$AUDIO_A" <<'PY'
import struct, sys, zlib
def make_png(path, w, h, rgb):
    raw = b"".join(b"\x00" + bytes(rgb) * w for _ in range(h))
    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data) & 0xffffffff)
    png = (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0))
           + chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b""))
    open(path, "wb").write(png)
def make_mp3(path, frames):
    frame = bytearray(417)
    frame[0:4] = bytes([0xFF, 0xFB, 0x90, 0x00])
    with open(path, "wb") as f:
        for _ in range(frames): f.write(frame)
make_png(sys.argv[1], 64, 48, (200, 30, 30))
make_png(sys.argv[2], 72, 60, (30, 30, 200))
make_mp3(sys.argv[3], 10)
PY
upload_call "$REG_A" photo "$PHOTO_A" id.png
assert_status 200 "上传甲证件照"
upload_call "$REG_A" audio "$AUDIO_A" dance.mp3
assert_status 200 "上传甲音频"
upload_call "$REG_B" photo "$PHOTO_B" id.png
assert_status 200 "上传乙证件照"
http_call PUT "/v1/registrations/${REG_A}/materials" '{"program_name":"春闺梦"}'
assert_status 200 "设置甲节目名称"

# 空赛事（用于空 zip）
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 空资料赛\",\"level\":\"grade_a\",\"venue\":\"空馆\"}}"
assert_status 200 "创建空资料赛事"
EVENT_EMPTY="$(json_field id)"
pass "基础数据与媒体文件准备完成"

# 6. 导入预览（不落库）
PLAYERS_BEFORE="$(python3 - "$DB_FILE" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
print(con.execute("select count(*) from players").fetchone()[0])
PY
)"
multipart_call "$JAR" "/v1/lottery-sessions/import/preview" "$GOOD_XLSX" "title=2027 自由抽签"
assert_status 200 "抽签导入预览"
python3 - "$BODY_FILE" <<'PY' || fail "预览结果不符合预期"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d["totalRows"] == 5, d
assert d["matched"] == 1 and d["created"] == 2 and d["skipped"] == 2, d
assert d["errorCount"] == 0 and d["canImport"] is True, d
assert len(d["rows"]) == 5, d["rows"]
assert d["rows"][0]["name"] == "张小雨" and d["rows"][0]["matchStatus"] == "matched", d["rows"][0]
assert d["rows"][1]["matchStatus"] == "created" and d["rows"][1]["ageGroup"] == "U13" and d["rows"][1]["genre"] == "folk", d["rows"][1]
assert d["rows"][2]["warnings"], d["rows"][2]
assert d["rows"][3]["matchStatus"] == "skipped" and d["rows"][4]["matchStatus"] == "skipped", d["rows"]
masked = d["rows"][0]["idCardMasked"]
assert masked and "110101201501011001" not in masked, masked
warnings = "\n".join(d["warnings"])
assert "手机号不合法" in warnings and "缺少证件号" in warnings and "证件号格式不合法" in warnings, warnings
assert "少于 7 人" in warnings, warnings
assert len(d["groups"]) == 2, d["groups"]
sizes = sorted((g["genre"], g["ageGroup"], g["letter"], g["size"]) for g in d["groups"])
assert sizes == [("classical", "U11", "A", 2), ("folk", "U13", "A", 1)], sizes
assert d["importBatch"], d
PY
PLAYERS_AFTER="$(python3 - "$DB_FILE" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
print(con.execute("select count(*) from players").fetchone()[0])
PY
)"
[[ "$PLAYERS_BEFORE" == "$PLAYERS_AFTER" ]] || fail "预览不应建档: before=${PLAYERS_BEFORE} after=${PLAYERS_AFTER}"
SESSIONS_PREVIEW="$(python3 - "$DB_FILE" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
print(con.execute("select count(*) from lottery_sessions").fetchone()[0])
PY
)"
[[ "$SESSIONS_PREVIEW" == "0" ]] || fail "预览不应创建抽签会话"
pass "导入预览解析/表头定位/warnings/分组正常且未落库"

# 错误行阻止导入与缺列报错
multipart_call "$JAR" "/v1/lottery-sessions/import/preview" "$DUP_XLSX" "title=重复名单"
assert_status 200 "重复行预览"
python3 - "$BODY_FILE" <<'PY' || fail "重复行预览应阻止导入"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d["canImport"] is False and d["errorCount"] >= 1, d
assert any("重复" in e for e in d["errors"]), d["errors"]
PY
multipart_call "$JAR" "/v1/lottery-sessions/import" "$DUP_XLSX" "title=重复名单"
assert_status 400 "重复行确认导入应拒绝"
assert_reason INVALID_LOTTERY_SESSION_PARAMETER "重复行确认 reason"
multipart_call "$JAR" "/v1/lottery-sessions/import/preview" "$BADCOL_XLSX" "title=缺列"
assert_status 400 "缺少必需列"
assert_reason INVALID_LOTTERY_SESSION_PARAMETER "缺少必需列 reason"
python3 - "$DB_FILE" <<'PY' || fail "错误行不应建档或建会话"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
assert con.execute("select count(*) from lottery_sessions").fetchone()[0] == 0
assert con.execute("select count(*) from players where name='张三'").fetchone()[0] == 0
PY
pass "错误行阻止导入与缺列校验正常"

# 7. 确认发布（未关联赛事：自定义抽签名称，每次独立链接）
multipart_call "$JAR" "/v1/lottery-sessions/import" "$GOOD_XLSX" \
  "title=2027 自由抽签" "competition_time=2027-03-15 09:00" "competition_venue=上海国际舞蹈中心" "import_batch=batch-free-1"
assert_status 200 "确认导入（独立抽签）"
S_FREE="$(json_field id)"
TOKEN_FREE="$(json_field linkToken)"
[[ -n "$S_FREE" && -n "$TOKEN_FREE" ]] || fail "确认导入未返回 id/token"
python3 - "$BODY_FILE" <<'PY' || fail "独立抽签确认响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d["source"] == "excel" and d["eventName"] == "2027 自由抽签", d
assert not d.get("eventId"), d
assert d["importBatch"] == "batch-free-1" and d["replaced"] is False, d
assert d["matched"] == 1 and d["created"] == 2 and d["skipped"] == 2, d
assert len(d["entries"]) == 3 and len(d["groups"]) == 2, d
assert d["competitionVenue"] == "上海国际舞蹈中心", d
assert "手机号不合法" in "\n".join(d["warnings"]), d["warnings"]
ent = {e["nameSnapshot"]: e for e in d["entries"]}
assert set(ent) == {"张小雨", "王五", "赵六"}, ent.keys()
assert ent["张小雨"]["genre"] == "classical" and ent["张小雨"]["ageGroup"] == "U11", ent
assert ent["王五"]["genre"] == "folk" and ent["王五"]["ageGroup"] == "U13", ent
assert ent["张小雨"]["institutionSnapshot"] == "艺校" and ent["张小雨"]["programSnapshot"] == "春闺梦", ent
PY
ENTRY_ZHANG="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(next(e["id"] for e in d["entries"] if e["nameSnapshot"] == "张小雨"))
PY
)"
ENTRY_WANG="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(next(e["id"] for e in d["entries"] if e["nameSnapshot"] == "王五"))
PY
)"

# 第二次独立导入应生成新的链接与 token
multipart_call "$JAR" "/v1/lottery-sessions/import" "$GOOD_XLSX" "title=2027 第二次独立抽签"
assert_status 200 "再次独立导入"
S_FREE2="$(json_field id)"
TOKEN_FREE2="$(json_field linkToken)"
[[ "$TOKEN_FREE2" != "$TOKEN_FREE" && "$S_FREE2" != "$S_FREE" ]] || fail "未关联赛事每次导入应生成独立链接"
python3 - "$DB_FILE" "$S_FREE" "$S_FREE2" "$TOKEN_FREE" <<'PY' || fail "独立抽签落库异常"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
s1, s2, tok = sys.argv[2:5]
row = con.execute("select id, link_id, event_id, event_name, source from lottery_sessions where id=?", (s1,)).fetchone()
assert row and row[2] is None and row[3] == "2027 自由抽签" and row[4] == "excel", row
link = con.execute("select token, kind, auth_policy, status, title from public_links where id=?", (row[1],)).fetchone()
assert link == (tok, "lottery", "wechat_oauth", "active", "2027 自由抽签"), link
link2 = con.execute("select l.token from lottery_sessions s join public_links l on l.id=s.link_id where s.id=?", (s2,)).fetchone()
assert link2 and link2[0] != tok
# 玩家落库：新增王五/赵六，证件号仅存哈希
players = con.execute("select name, id_type, id_card_hash from players").fetchall()
names = {p[0] for p in players}
assert {"张小雨", "李四", "王五", "赵六"} <= names, names
for name, id_type, h in players:
    if name in ("王五", "赵六"):
        assert id_type == "id_card" and h and len(h) == 64, (name, id_type, h)
        assert "11010120150101" not in h
# 条目与分组：古典 U11 2 人 -> A 组容量 2；民族 U13 1 人 -> A 组容量 1
entries = con.execute("select player_id, genre, age_group, name_snapshot, institution_snapshot, program_snapshot, contact_phone from lottery_entries where session_id=?", (s1,)).fetchall()
assert len(entries) == 3, entries
by_name = {e[3]: e for e in entries}
assert by_name["赵六"][6] is None, by_name["赵六"]  # 非法手机号被忽略
assert by_name["张小雨"][6] == "13800138000", by_name["张小雨"]
groups = sorted(con.execute("select genre, age_group, letter, size from lottery_groups where session_id=?", (s1,)).fetchall())
assert groups == [("classical", "U11", "A", 2), ("folk", "U13", "A", 1)], groups
PY
pass "确认导入（独立抽签）/建档/分组/落库正常"

# 8. 抽签结果导出 xlsx（权限/脱敏/列/审计）
# 手动抽一条，另一条未抽；导出验证“本人抽取 / 未抽签”
http_call POST "/v1/lottery-sessions/${S_FREE}/entries/${ENTRY_ZHANG}/draw" '{"group_letter":"A"}'
assert_status 200 "手动抽签张小雨"
download_call "$JAR" "/v1/lottery-sessions/${S_FREE}/export" "$TMP_DIR/lottery_export1.xlsx"
assert_status 200 "按 ID 导出抽签结果"
if [[ "$CONTENT_TYPE" != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" ]]; then
  fail "抽签导出 Content-Type 异常: ${CONTENT_TYPE}"
fi
if [[ "$CONTENT_DISPOSITION" != attachment\;*\.xlsx* ]]; then
  fail "抽签导出 Content-Disposition 异常: ${CONTENT_DISPOSITION}"
fi
xlsx_dump "$TMP_DIR/lottery_export1.xlsx" > "$TMP_DIR/lottery_export1.json"
python3 - "$TMP_DIR/lottery_export1.json" <<'PY' || fail "抽签导出 xlsx 内容异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d["sheets"] == ["抽签结果"], d["sheets"]
rows = d["tables"]["抽签结果"]
want = ["序号", "姓名", "证件号", "年龄组", "舞种", "分组", "组内序号", "出场顺序", "抽签时间", "抽签方式", "抽签微信标识", "抽签微信昵称"]
assert rows[0] == want, rows[0]
assert len(rows) == 4, rows
by_name = {r[1]: r for r in rows[1:]}
assert by_name["张小雨"][2] == "******", by_name["张小雨"]  # 证件号脱敏，不含明文
assert by_name["张小雨"][3] == "U11" and by_name["张小雨"][4] == "古典舞", by_name["张小雨"]
assert by_name["张小雨"][5] == "A" and by_name["张小雨"][6] in ("1", "2"), by_name["张小雨"]
assert by_name["张小雨"][7] == "A" + by_name["张小雨"][6], by_name["张小雨"]
assert by_name["张小雨"][9] == "本人抽取" and by_name["张小雨"][8], by_name["张小雨"]
assert by_name["王五"][9] == "未抽签" and by_name["王五"][7] == "未抽签", by_name["王五"]
assert by_name["王五"][4] == "民族民间舞", by_name["王五"]
assert "@" in d["styles"], "证件号列应为文本格式 @"
for r in rows[1:]:
    assert "11010120150101" not in "".join(r), r
PY
# 按 token 导出与按 ID 一致；自动分配后再导出
download_call "$JAR" "/v1/lottery-sessions/${TOKEN_FREE}/export" "$TMP_DIR/lottery_export_token.xlsx"
assert_status 200 "按 token 导出抽签结果"
http_call POST "/v1/lottery-sessions/${S_FREE}/auto-draw" '{}'
assert_status 200 "自动分配剩余抽签"
download_call "$JAR" "/v1/lottery-sessions/${S_FREE}/export" "$TMP_DIR/lottery_export2.xlsx"
xlsx_dump "$TMP_DIR/lottery_export2.xlsx" > "$TMP_DIR/lottery_export2.json"
python3 - "$TMP_DIR/lottery_export2.json" <<'PY' || fail "自动分配后导出内容异常"
import json, sys
rows = json.load(open(sys.argv[1], encoding="utf-8"))["tables"]["抽签结果"]
by_name = {r[1]: r for r in rows[1:]}
assert by_name["张小雨"][9] == "本人抽取", by_name["张小雨"]
for n in ("王五", "赵六"):
    assert by_name[n][9] == "系统自动分配", by_name[n]
    assert by_name[n][7] != "未抽签", by_name[n]
PY
download_call "$JAR" "/v1/lottery-sessions/not-a-session/export" "$DL_FILE"
assert_status 404 "导出不存在的抽签"
assert_reason LOTTERY_SESSION_NOT_FOUND "导出不存在 reason"
pass "抽签结果导出列/脱敏/方式/token 兼容/审计正常"

# 9. 关联赛事导入与覆盖重导入
multipart_call "$JAR" "/v1/lottery-sessions/import" "$EVENT_XLSX1" "event_id=${EVENT_ID}" "import_batch=batch-event-1"
assert_status 200 "关联赛事导入"
S_EVENT="$(json_field id)"
TOKEN_EVENT="$(json_field linkToken)"
python3 - "$BODY_FILE" "$EVENT_ID" <<'PY' || fail "关联赛事导入响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d["eventId"] == sys.argv[2] and d["eventName"] == "2027 归档测试赛", d
assert len(d["entries"]) == 2 and d["replaced"] is False, d
PY
ENTRY_EVENT_OLD="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print(d["entries"][0]["id"])
PY
)"
http_call POST "/v1/lottery-sessions/${S_EVENT}/entries/${ENTRY_EVENT_OLD}/draw" '{"group_letter":"A"}'
assert_status 200 "关联赛事抽签"
# 写入短信记录（模拟定时任务入队的提醒/结果短信）与一条无关记录
python3 - "$DB_FILE" "$S_EVENT" "$ENTRY_EVENT_OLD" <<'PY' || fail "写入短信记录失败"
import sqlite3, sys, uuid, datetime
con = sqlite3.connect(sys.argv[1])
now = datetime.datetime.now(datetime.timezone.utc).isoformat()
for scene, target_type, target_id, dedupe in [
    ("lottery_remind", "lottery_entry", sys.argv[3], f"lottery_remind:{sys.argv[3]}"),
    ("lottery_result", "lottery_entry", sys.argv[3], f"lottery_result:{sys.argv[3]}"),
    ("lottery_remind", "lottery_session", sys.argv[2], f"lottery_remind:{sys.argv[2]}"),
    ("lottery_result", "lottery_entry", str(uuid.uuid4()), "lottery_result:other"),
]:
    con.execute("insert into message_logs (id, created_at, updated_at, scene, target_type, target_id, phone, dedupe_key, status, attempts) values (?,?,?,?,?,?,?,?,?,?)",
                (str(uuid.uuid4()), now, now, scene, target_type, target_id, "13800138000", dedupe, "pending", 0))
con.commit()
PY

# 未勾选覆盖 -> 409
multipart_call "$JAR" "/v1/lottery-sessions/import" "$EVENT_XLSX1" "event_id=${EVENT_ID}"
assert_status 409 "同一赛事未覆盖应冲突"
assert_reason LOTTERY_SESSION_EXISTS "未覆盖冲突 reason"

# 覆盖重导入：新文件仅 1 条；沿用 token，清空抽签结果与短信记录
multipart_call "$JAR" "/v1/lottery-sessions/import" "$EVENT_XLSX2" "event_id=${EVENT_ID}" "replace=true" "import_batch=batch-event-2"
assert_status 200 "关联赛事覆盖重导入"
python3 - "$BODY_FILE" "$S_EVENT" "$TOKEN_EVENT" <<'PY' || fail "覆盖重导入响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d["id"] == sys.argv[2] and d["linkToken"] == sys.argv[3], (d.get("id"), d.get("linkToken"))
assert d["replaced"] is True and d["importBatch"] == "batch-event-2", d
assert len(d["entries"]) == 1 and d["entries"][0]["nameSnapshot"] == "赵六", d["entries"]
e = d["entries"][0]
assert not e.get("groupLetter") and not e.get("slotNo") and not e.get("drawnAt") and not e.get("autoDrawn"), e
assert e["genre"] == "folk" and e["ageGroup"] == "U13", e
assert len(d["groups"]) == 1 and d["groups"][0]["letter"] == "A" and d["groups"][0]["size"] == 1, d["groups"]
PY
python3 - "$DB_FILE" "$S_EVENT" "$EVENT_ID" "$TOKEN_EVENT" <<'PY' || fail "覆盖重导入落库校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
sid, event_id, token = sys.argv[2:5]
sessions = con.execute("select id, event_id, event_name, source from lottery_sessions where event_id=?", (event_id,)).fetchall()
assert len(sessions) == 1 and sessions[0][0] == sid and sessions[0][2] == "2027 归档测试赛", sessions
link = con.execute("select l.token, l.kind, l.auth_policy from lottery_sessions s join public_links l on l.id=s.link_id where s.id=?", (sid,)).fetchone()
assert link == (token, "lottery", "wechat_oauth"), link
entries = con.execute("select name_snapshot, group_letter, slot_no, drawn_at from lottery_entries where session_id=?", (sid,)).fetchall()
assert entries == [("赵六", None, None, None)], entries
groups = con.execute("select genre, age_group, letter, size from lottery_groups where session_id=?", (sid,)).fetchall()
assert groups == [("folk", "U13", "A", 1)], groups
# 旧条目与旧会话的短信记录被清理，无关记录保留
remaining = con.execute("select dedupe_key from message_logs order by dedupe_key").fetchall()
keys = [r[0] for r in remaining]
assert keys == ["lottery_result:other"], keys
PY
pass "关联赛事导入/冲突/覆盖重导入（清空结果与短信记录、沿用 token）正常"

# 10. 媒体归档 zip
download_call "$JAR" "/v1/events/${EVENT_ID}/materials/archive" "$TMP_DIR/archive.zip"
assert_status 200 "下载赛事媒体归档"
if [[ "$CONTENT_TYPE" != "application/zip" ]]; then fail "归档 Content-Type 异常: ${CONTENT_TYPE}"; fi
if [[ "$CONTENT_DISPOSITION" != attachment\;*\.zip* ]]; then fail "归档 Content-Disposition 异常: ${CONTENT_DISPOSITION}"; fi
python3 - "$TMP_DIR/archive.zip" "$EVENT_ID" "$PLAYER_A_NO" "$PLAYER_B_NO" "$PHOTO_A" "$PHOTO_B" "$AUDIO_A" <<'PY' || fail "归档 zip 结构与内容异常"
import sys, zipfile
zpath, event_id, no_a, no_b, photo_a, photo_b, audio_a = sys.argv[1:8]
with zipfile.ZipFile(zpath) as z:
    assert z.testzip() is None
    infos = z.infolist()
    names = [i.filename for i in infos]
    assert len(names) == 3, names
    root = [n.split("/")[0] for n in names]
    assert all(r.startswith("2027 归档测试赛_") and r.endswith(event_id) for r in root), root
    def find(suffix):
        hits = [i for i in infos if i.filename.endswith(suffix)]
        assert len(hits) == 1, (suffix, names)
        return hits[0]
    p_a = find(f"张小雨_{no_a}/证件照.png")
    a_a = find(f"张小雨_{no_a}/春闺梦.mp3")
    p_b = find(f"李四_{no_b}/证件照.png")
    assert p_a.file_size == len(open(photo_a, "rb").read()), p_a
    assert z.read(p_a) == open(photo_a, "rb").read()
    assert z.read(a_a) == open(audio_a, "rb").read()
    assert z.read(p_b) == open(photo_b, "rb").read()
    for info in infos:
        assert info.flag_bits & 0x800, (info.filename, hex(info.flag_bits))  # UTF-8 文件名标志
        assert "11010120150101" not in info.filename and "13800138000" not in info.filename
PY

# 按选手过滤
download_call "$JAR" "/v1/events/${EVENT_ID}/materials/archive?player_nos=${PLAYER_B_NO}" "$TMP_DIR/archive_filtered.zip"
assert_status 200 "按选手过滤归档"
python3 - "$TMP_DIR/archive_filtered.zip" "$PLAYER_B_NO" "$PLAYER_A_NO" <<'PY' || fail "按选手过滤归档异常"
import sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as z:
    names = z.namelist()
    assert len(names) == 1, names
    assert f"李四_{sys.argv[2]}/证件照.png" in names[0], names
    assert sys.argv[3] not in names[0], names
PY

# 空资料赛事返回合法空 zip
download_call "$JAR" "/v1/events/${EVENT_EMPTY}/materials/archive" "$TMP_DIR/empty.zip"
assert_status 200 "空资料赛事归档"
python3 - "$TMP_DIR/empty.zip" <<'PY' || fail "空归档应为合法空 zip"
import sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as z:
    assert z.testzip() is None
    assert z.namelist() == [], z.namelist()
PY
download_call "$JAR" "/v1/events/not-a-uuid/materials/archive" "$DL_FILE"
assert_status 400 "归档非法赛事 ID"
assert_reason INVALID_EVENT_ID "归档非法赛事 ID reason"
download_call "$JAR" "/v1/events/01920000-0000-7000-8000-000000000099/materials/archive" "$DL_FILE"
assert_status 404 "归档赛事不存在"
assert_reason EVENT_NOT_FOUND "归档赛事不存在 reason"
download_call "$JAR" "/v1/events/${EVENT_ID}/materials/archive?include_canceled=maybe" "$DL_FILE"
assert_status 400 "归档非法 include_canceled"
assert_reason INVALID_REGISTRATION_PARAMETER "归档非法 include_canceled reason"
pass "媒体归档 zip（目录/UTF-8/过滤/空 zip/错误码）正常"

# 11. 审计日志接口与落库校验
for action in admin.lottery.import admin.lottery.export admin.event.materials_archive; do
  http_call GET "/v1/admin-logs?action=${action}&page_size=100"
  assert_status 200 "查询审计日志 ${action}"
  python3 - "$BODY_FILE" "$ADMIN_ID" "$action" "$EVENT_ID" <<'PY' || fail "审计日志校验失败 ${action}"
import json, sys
body = json.load(open(sys.argv[1], encoding="utf-8"))
admin_id, action, event_id = sys.argv[2:5]
logs = body.get("logs") or []
assert logs, f"缺少 {action} 日志"
for log in logs:
    assert log.get("action") == action and log.get("adminId") == admin_id, log
    detail_raw = log.get("detail") or "{}"
    detail = json.loads(detail_raw)
    assert "token" not in detail, detail
    assert "11010120150101" not in detail_raw and "13800138000" not in detail_raw, detail_raw
    if action == "admin.lottery.import":
        assert "import_batch" in detail and detail.get("source") == "excel", detail
        if detail.get("replace") is True:
            assert detail.get("import_batch") == "batch-event-2", detail
            assert detail.get("event_id") == event_id, detail
    if action == "admin.lottery.export":
        assert detail.get("rows") == 3, detail
    if action == "admin.event.materials_archive":
        details = [json.loads(l.get("detail") or "{}") for l in logs]
        assert any(d.get("event_id") == event_id and d.get("files") == 3 and d.get("players") == 2 for d in details), details
PY
done
python3 - "$DB_FILE" "$ADMIN_ID" "$EVENT_ID" <<'PY' || fail "admin_logs 落库校验失败"
import json, sqlite3, sys
con = sqlite3.connect(sys.argv[1])
admin_id, event_id = sys.argv[2:4]
rows = con.execute("select admin_id, action, detail from admin_logs where action in ('admin.lottery.import','admin.lottery.export','admin.event.materials_archive')").fetchall()
actions = {}
for admin, action, detail in rows:
    assert admin == admin_id, (admin, action)
    actions.setdefault(action, []).append(json.loads(detail))
assert len(actions["admin.lottery.import"]) == 4, actions["admin.lottery.import"]
assert len(actions["admin.lottery.export"]) == 3, actions["admin.lottery.export"]
assert len(actions["admin.event.materials_archive"]) == 3, actions["admin.event.materials_archive"]
assert any(d.get("replace") is True and d.get("event_id") == event_id for d in actions["admin.lottery.import"])
assert any(d.get("files") == 0 and d.get("event_id") for d in actions["admin.event.materials_archive"])
PY
pass "审计日志接口与落库校验正常"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
