#!/usr/bin/env bash
# 成绩导入/模板与奖金发放导出测试脚本（T22）
# 覆盖：成绩模板下载（列/说明/权限）-> 上传解析预览（表头定位/匹配已有选手/
#       大陆身份证待建档/护照需人工建档/奖项别名/错误行阻断/预览不落库）-> 确认发布
#       （错误行阻止建档、JSON 预览行发布、multipart 文件发布、写 results/result_scores
#       含 import_batch 并触发榜单重算与奖金生成）-> 奖金发放表导出（金额分→元、
#       列/筛选/权限/审计）-> 数据库与 admin_logs 校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18122}"
GRPC_PORT="${GRPC_PORT:-19122}"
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
  if [[ -f "$BODY_FILE" ]]; then echo "响应体: $(head -c 3000 "$BODY_FILE")" >&2; fi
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
  if [[ -n "$file" ]]; then args+=(-F "file=@${file};filename=score.xlsx"); fi
  local field
  for field in "$@"; do args+=(-F "$field"); done
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "请求失败 POST ${path}"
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
    '<sheets><sheet name="成绩导入" sheetId="1" r:id="rId1"/></sheets></workbook>')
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
WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 60); do
  if curl -s -o /dev/null "${BASE}/v1/boards"; then break; fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then fail "服务启动失败"; fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/boards" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 管理员登录与 cs 账号准备
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
ADMIN_ID="$(json_field id)"
http_call POST /v1/admins/create '{"admin":{"username":"cs01","password":"Init@12345","role":"cs","name":"客服成绩"}}'
assert_status 200 "创建 cs 账号"
jar_call "$CS_JAR" POST /v1/admins/login '{"username":"cs01","password":"Init@12345"}'
assert_status 200 "cs 登录"
pass "管理员与 cs 账号准备完成"

# 3. 准备赛季、赛事、榜单与已有选手
http_call POST /v1/seasons '{"season":{"name":"2027 成绩导入赛季"}}'
assert_status 200 "创建赛季"
SEASON_ID="$(json_field id)"
http_call POST "/v1/seasons/${SEASON_ID}/activate" '{}'
assert_status 200 "激活赛季"

EVENT_BODY="$(python3 - "$SEASON_ID" <<'PY'
import json, sys
score = {
    "base_points": {"champion": 100, "runner_up": 80, "third": 60, "elite_dancer": 40, "special_gold": 35, "gold": 30, "silver": 20},
    "level_weights": {"grade_a": 1.0, "super": 1.5},
    "size_bands": [{"min_players": 3, "factor": 1.5}, {"min_players": 0, "factor": 1.0}],
}
prize = {
    "grade_a": {"threshold": 3, "high": {"champion": 200000}, "low": {"champion": 100000}},
    "super": {"threshold": 2, "high": {"champion": 300000, "runner_up": 150000}, "low": {"champion": 200000, "runner_up": 100000}},
    "institution": {"top3": 1000000},
}
print(json.dumps({"event": {
    "season_id": sys.argv[1], "name": "2027 甲级赛", "level": "grade_a", "venue": "测试馆",
    "score_rules": json.dumps(score, ensure_ascii=False), "prize_rules": json.dumps(prize, ensure_ascii=False),
}}, ensure_ascii=False))
PY
)"
http_call POST /v1/events "$EVENT_BODY"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"

http_call POST /v1/boards "{\"season_id\":\"${SEASON_ID}\",\"level\":\"U13\",\"dance_type\":\"classical\"}"
assert_status 200 "创建 U13 古典舞榜单"
BOARD_U13="$(json_field id)"
http_call POST /v1/boards "{\"season_id\":\"${SEASON_ID}\",\"level\":\"U11\",\"dance_type\":\"classical\"}"
assert_status 200 "创建 U11 古典舞榜单"
BOARD_U11="$(json_field id)"

http_call POST /v1/players '{"player":{"name":"张小雨"},"id_card":"110101201501011001"}'
assert_status 200 "创建已有选手张小雨"
PLAYER_A="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"外籍选手","id_type":"passport"},"id_card":"P1234567"}'
assert_status 200 "创建已有护照选手"
PLAYER_PASSPORT="$(json_field id)"
pass "基础数据准备完成（season=${SEASON_ID} event=${EVENT_ID}）"

# 4. 权限校验：未登录 401，cs 403
for route in "/v1/events/${EVENT_ID}/scores/template" "/v1/events/${EVENT_ID}/prizes/export" "/v1/prizes/export"; do
  download_call - "$route" "$DL_FILE"
  assert_status 401 "未登录 ${route}"
  assert_reason UNAUTHENTICATED "未登录 reason ${route}"
  download_call "$CS_JAR" "$route" "$DL_FILE"
  assert_status 403 "cs ${route}"
  assert_reason PERMISSION_DENIED "cs reason ${route}"
done
for route in "/v1/events/${EVENT_ID}/scores/import" "/v1/events/${EVENT_ID}/scores/import/confirm"; do
  multipart_call - "$route" "$DL_FILE"
  assert_status 401 "未登录 ${route}"
  assert_reason UNAUTHENTICATED "未登录 reason ${route}"
  multipart_call "$CS_JAR" "$route" "$DL_FILE"
  assert_status 403 "cs ${route}"
  assert_reason PERMISSION_DENIED "cs reason ${route}"
done
pass "权限校验正常（未登录 401 / cs 403）"

# 5. 成绩模板下载：固定五列 + 说明表 + 赛事校验
download_call "$JAR" "/v1/events/${EVENT_ID}/scores/template" "$TMP_DIR/template.xlsx"
assert_status 200 "下载成绩导入模板"
if [[ "$CONTENT_TYPE" != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" ]]; then
  fail "模板 Content-Type 异常: ${CONTENT_TYPE}"
fi
if [[ "$CONTENT_DISPOSITION" != attachment\;*\.xlsx* ]]; then
  fail "模板 Content-Disposition 异常: ${CONTENT_DISPOSITION}"
fi
xlsx_dump "$TMP_DIR/template.xlsx" > "$TMP_DIR/template.json"
python3 - "$TMP_DIR/template.json" <<'PY' || fail "成绩模板内容异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert "成绩导入模板" in d["sheets"] and "填写说明" in d["sheets"], d["sheets"]
table = d["tables"]["成绩导入模板"]
assert table[0] == ["姓名", "证件号", "奖项", "晋级决赛", "备注"], table
assert len(table) == 1, table
guide = d["tables"]["填写说明"]
assert any("third_place" in cell for row in guide for cell in row), guide
PY
download_call "$JAR" "/v1/events/01920000-0000-7000-8000-000000000099/scores/template" "$DL_FILE"
assert_status 404 "模板赛事不存在"
assert_reason EVENT_NOT_FOUND "模板赛事不存在 reason"
pass "成绩模板下载（列/说明/权限/赛事校验）正常"

# 6. 生成测试 Excel
BAD_XLSX="$TMP_DIR/bad.xlsx"
GOOD_XLSX="$TMP_DIR/good.xlsx"
AFTER_XLSX="$TMP_DIR/after.xlsx"
MULTI_XLSX="$TMP_DIR/multi.xlsx"

cat > "$TMP_DIR/bad.json" <<'JSON'
[
  ["2027 成绩导入表", "", "", "", ""],
  ["姓名", "证件号", "奖项", "晋级决赛", "备注"],
  ["张小雨", "110101201501011001", "冠军", "是", "初赛第一"],
  ["外籍选手", "P1234567", "二等奖", "否", ""],
  ["未知外籍", "E99999999", "冠军", "否", ""],
  ["钱七", "110101201501011005", "最佳人气", "否", ""],
  ["重复", "110101201501011001", "冠军", "否", ""]
]
JSON
make_xlsx "$BAD_XLSX" "$TMP_DIR/bad.json"

cat > "$TMP_DIR/good.json" <<'JSON'
[
  ["备注", "奖项", "姓名", "晋级决赛", "证件号"],
  ["初赛第一", "冠军", "张小羽", "是", "110101201501011001"],
  ["", "third_place", "李四", "否", "110101201501011002"],
  ["备注AA", "二等奖", "王五", "是", "110101201501011003"],
  ["", "金奖", "外籍选手", "否", "P1234567"],
  ["", "一等奖", "赵六", "1", "110101201501011004"]
]
JSON
make_xlsx "$GOOD_XLSX" "$TMP_DIR/good.json"

cat > "$TMP_DIR/after.json" <<'JSON'
[
  ["姓名", "证件号", "奖项", "晋级决赛", "备注"],
  ["钱七", "110101201501011005", "冠军", "否", ""]
]
JSON
make_xlsx "$AFTER_XLSX" "$TMP_DIR/after.json"

cat > "$TMP_DIR/multi.json" <<'JSON'
[
  ["姓名", "证件号", "奖项", "晋级决赛", "备注"],
  ["孙七", "110101201501011006", "特金奖", "是", "第二场"]
]
JSON
make_xlsx "$MULTI_XLSX" "$TMP_DIR/multi.json"
pass "测试 Excel 生成完成"

# 7. 上传解析预览：错误行阻止导入、预览不落库
PLAYERS_BEFORE="$(python3 - "$DB_FILE" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
print(con.execute("select count(*) from players").fetchone()[0])
PY
)"
multipart_call "$JAR" "/v1/events/${EVENT_ID}/scores/import?level=U13&dance_type=classical" "$BAD_XLSX"
assert_status 200 "错误文件预览"
python3 - "$BODY_FILE" "$PLAYER_A" "$PLAYER_PASSPORT" <<'PY' || fail "错误文件预览结果异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
player_a, player_passport = sys.argv[2:4]
assert d["totalRows"] == 5, d
assert d["matched"] == 2 and d["created"] == 0 and d["errorCount"] == 3 and d["canImport"] is False, d
assert len(d["errors"]) == 3, d["errors"]
joined = "|".join(d["errors"])
for want in ("第 5 行", "非大陆身份证", "第 6 行", "奖项不合法", "第 7 行", "重复"):
    assert want in joined, (want, joined)
assert d["importBatch"], d
rows = {r["rowNo"]: r for r in d["rows"]}
assert rows[3]["matchStatus"] == "matched" and rows[3]["playerId"] == player_a and rows[3]["award"] == "champion", rows[3]
assert rows[3]["advancedToFinal"] is True and rows[3]["remark"] == "初赛第一", rows[3]
assert rows[4]["matchStatus"] == "matched" and rows[4]["playerId"] == player_passport and rows[4]["award"] == "runner_up", rows[4]
assert rows[5]["matchStatus"] == "unmatched" and rows[5]["error"], rows[5]
assert rows[6]["error"] and rows[7]["error"], rows
PY
PLAYERS_AFTER_PREVIEW="$(python3 - "$DB_FILE" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
print(con.execute("select count(*) from players").fetchone()[0])
PY
)"
[[ "$PLAYERS_BEFORE" == "$PLAYERS_AFTER_PREVIEW" ]] || fail "预览不应建档"
python3 - "$DB_FILE" <<'PY' || fail "预览不应写成绩"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
assert con.execute("select count(*) from results").fetchone()[0] == 0
PY
# 错误行确认发布应被拒绝且不建档
multipart_call "$JAR" "/v1/events/${EVENT_ID}/scores/import/confirm?level=U13&dance_type=classical&import_batch=batch-bad" "$BAD_XLSX"
assert_status 400 "错误行确认发布被拒绝"
assert_reason INVALID_RANKING_PARAMETER "错误行确认发布 reason"
PLAYERS_AFTER_BAD="$(python3 - "$DB_FILE" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
print(con.execute("select count(*) from players").fetchone()[0])
PY
)"
[[ "$PLAYERS_BEFORE" == "$PLAYERS_AFTER_BAD" ]] || fail "错误行确认发布不应建档"
# 榜单不存在 / 缺少参数
multipart_call "$JAR" "/v1/events/${EVENT_ID}/scores/import?level=U15&dance_type=classical" "$GOOD_XLSX"
assert_status 404 "榜单不存在"
assert_reason RANKING_BOARD_NOT_FOUND "榜单不存在 reason"
multipart_call "$JAR" "/v1/events/${EVENT_ID}/scores/import?level=U13" "$GOOD_XLSX"
assert_status 400 "缺少 dance_type"
assert_reason INVALID_RANKING_PARAMETER "缺少 dance_type reason"
pass "错误行预览/确认阻断与预览不落库校验通过"

# 8. 合法文件预览 + 确认发布（JSON 预览行）
multipart_call "$JAR" "/v1/events/${EVENT_ID}/scores/import?level=U13&dance_type=classical" "$GOOD_XLSX"
assert_status 200 "合法文件预览"
python3 - "$BODY_FILE" "$PLAYER_A" "$PLAYER_PASSPORT" "$TMP_DIR/confirm_body.json" <<'PY' || fail "合法文件预览结果异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
player_a, player_passport, out = sys.argv[2:5]
assert d["totalRows"] == 5, d
assert d["matched"] == 2 and d["created"] == 3 and d["errorCount"] == 0 and d["canImport"] is True, d
assert d["errors"] == [], d["errors"]
assert any("姓名" in w for w in d["warnings"]), d["warnings"]
assert d["importBatch"], d
rows = {r["rowNo"]: r for r in d["rows"]}
assert rows[2]["matchStatus"] == "matched" and rows[2]["playerId"] == player_a and rows[2]["award"] == "champion", rows[2]
assert rows[3]["matchStatus"] == "created" and rows[3]["playerId"] == "" and rows[3]["award"] == "third", rows[3]
assert rows[3]["idCardNo"] == "110101201501011002" and rows[3]["idCardMasked"], rows[3]
assert rows[4]["matchStatus"] == "created" and rows[4]["award"] == "runner_up" and rows[4]["advancedToFinal"] is True, rows[4]
assert rows[5]["matchStatus"] == "matched" and rows[5]["playerId"] == player_passport and rows[5]["award"] == "gold", rows[5]
assert rows[6]["matchStatus"] == "created" and rows[6]["award"] == "champion" and rows[6]["advancedToFinal"] is True, rows[6]
confirm = {"rows": [{
    "rowNo": r["rowNo"], "name": r["name"], "idCardNo": r["idCardNo"],
    "award": r["award"], "advancedToFinal": r["advancedToFinal"], "remark": r["remark"],
} for r in d["rows"]]}
json.dump(confirm, open(out, "w", encoding="utf-8"), ensure_ascii=False)
PY
PLAYERS_AFTER_GOOD_PREVIEW="$(python3 - "$DB_FILE" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
print(con.execute("select count(*) from players").fetchone()[0])
PY
)"
[[ "$PLAYERS_BEFORE" == "$PLAYERS_AFTER_GOOD_PREVIEW" ]] || fail "合法预览也不应建档"

http_call POST "/v1/events/${EVENT_ID}/scores/import/confirm?level=U13&dance_type=classical&import_batch=batch-score-1" "$(cat "$TMP_DIR/confirm_body.json")"
assert_status 200 "JSON 预览行确认发布"
python3 - "$BODY_FILE" "$EVENT_ID" "$BOARD_U13" <<'PY' || fail "确认发布响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
event_id, board_id = sys.argv[2:4]
assert d["importBatch"] == "batch-score-1" and d["eventId"] == event_id and d["boardId"] == board_id, d
assert d["totalRows"] == 5 and d["matched"] == 2 and d["created"] == 3 and d["createdPlayers"] == 3, d
assert len(d["results"]) == 5, d["results"]
awards = sorted(r["award"] for r in d["results"])
assert awards == ["champion", "champion", "gold", "runner_up", "third"], awards
for r in d["results"]:
    assert r["importBatch"] == "batch-score-1" and r["status"] == "published", r
    if r["award"] == "champion":
        assert r["points"] == 150 and r["prizeAmount"] == 200000, r
    elif r["award"] == "runner_up":
        assert r["points"] == 120 and r["prizeAmount"] == 0, r
    elif r["award"] == "third":
        assert r["points"] == 90 and r["prizeAmount"] == 0, r
    elif r["award"] == "gold":
        assert r["points"] == 45 and r["prizeAmount"] == 0, r
PY
pass "合法文件预览与 JSON 确认发布正常"

# 9. 重复发布拒绝且不再建档
multipart_call "$JAR" "/v1/events/${EVENT_ID}/scores/import/confirm?level=U13&dance_type=classical&import_batch=batch-after" "$AFTER_XLSX"
assert_status 409 "重复发布拒绝"
assert_reason RESULT_ALREADY_PUBLISHED "重复发布 reason"
PLAYERS_AFTER_DUP_PUBLISH="$(python3 - "$DB_FILE" <<'PY'
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
print(con.execute("select count(*) from players").fetchone()[0])
PY
)"
[[ "$PLAYERS_AFTER_DUP_PUBLISH" == "5" ]] || fail "重复发布拒绝时不应建档，实际=${PLAYERS_AFTER_DUP_PUBLISH}"
pass "重复发布拒绝且不产生新选手"

# 10. multipart 文件确认发布（第二榜单 U11）
multipart_call "$JAR" "/v1/events/${EVENT_ID}/scores/import/confirm?level=U11&dance_type=classical&import_batch=batch-score-2" "$MULTI_XLSX"
assert_status 200 "multipart 文件确认发布"
python3 - "$BODY_FILE" "$BOARD_U11" <<'PY' || fail "multipart 确认响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d["boardId"] == sys.argv[2] and d["importBatch"] == "batch-score-2", d
assert d["createdPlayers"] == 1 and len(d["results"]) == 1, d
r = d["results"][0]
assert r["award"] == "special_gold" and r["importBatch"] == "batch-score-2" and r["advancedToFinal"] is True, r
PY
pass "multipart 文件确认发布正常"

# 11. 数据库落库校验（players/results/result_scores/重算/prizes/import_batch）
python3 - "$DB_FILE" "$EVENT_ID" "$BOARD_U13" "$BOARD_U11" "$PLAYER_A" <<'PY' || fail "数据库落库校验失败"
import json, sqlite3, sys
db, event_id, board_u13, board_u11, player_a = sys.argv[1:6]
con = sqlite3.connect(db)

cols = [c[1] for c in con.execute('pragma table_info("results")')]
assert "import_batch" in cols, cols

players = con.execute("select id, name, id_card_hash, id_type from players").fetchall()
assert len(players) == 6, players
hashes = [p[2] for p in players if p[2]]
assert all(h and "11010120150101" not in h for h in hashes), hashes

results = con.execute("select event_id, board_id, player_id, award, points, prize_amount, advanced_to_final, status, import_batch, remark from results order by board_id").fetchall()
assert len(results) == 6, results
by_batch = {}
for r in results:
    assert r[0] == event_id and r[7] == "published", r
    by_batch.setdefault(r[8], []).append(r)
assert len(by_batch["batch-score-1"]) == 5, by_batch
assert len(by_batch["batch-score-2"]) == 1, by_batch
r_u11 = by_batch["batch-score-2"][0]
assert r_u11[1] == board_u11 and r_u11[3] == "special_gold" and r_u11[6] == 1, r_u11
champions = [r for r in by_batch["batch-score-1"] if r[3] == "champion"]
assert len(champions) == 2 and all(r[4] == 150 and r[5] == 200000 and r[6] == 1 for r in champions), champions
assert any(r[3] == "third" and r[4] == 90 for r in by_batch["batch-score-1"])
assert any(r[3] == "runner_up" and r[4] == 120 for r in by_batch["batch-score-1"])
assert any(r[3] == "gold" and r[4] == 45 for r in by_batch["batch-score-1"])
assert any(r[2] == player_a and r[3] == "champion" and r[9] == "初赛第一" for r in by_batch["batch-score-1"])
# Excel 导入不写评委分
assert con.execute("select count(*) from result_scores").fetchone()[0] == 0

# 榜单重算：积分快照、资格与奖金
assert con.execute("select count(*) from player_points where board_id = ?", (board_u13,)).fetchone()[0] == 5
assert con.execute("select count(*) from player_points where board_id = ?", (board_u11,)).fetchone()[0] == 1
assert con.execute("select count(*) from final_qualifications where board_id = ? and status = 'valid'", (board_u13,)).fetchone()[0] >= 2
prizes = con.execute("select event_id, board_id, player_id, award, amount, status from prizes").fetchall()
assert len(prizes) == 2, prizes
for p in prizes:
    assert p[0] == event_id and p[1] == board_u13 and p[3] == "champion" and p[4] == 200000 and p[5] == "pending", p
PY
pass "数据库落库（import_batch/重算/资格/奖金）校验通过"

# 12. 奖金发放表导出（权限已测；金额分→元、筛选、审计）
download_call "$JAR" "/v1/events/${EVENT_ID}/prizes/export" "$TMP_DIR/prizes_event.xlsx"
assert_status 200 "按赛事导出奖金发放表"
if [[ "$CONTENT_TYPE" != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" ]]; then
  fail "奖金导出 Content-Type 异常: ${CONTENT_TYPE}"
fi
if [[ "$CONTENT_DISPOSITION" != attachment\;*\.xlsx* ]]; then
  fail "奖金导出 Content-Disposition 异常: ${CONTENT_DISPOSITION}"
fi
xlsx_dump "$TMP_DIR/prizes_event.xlsx" > "$TMP_DIR/prizes_event.json"
python3 - "$TMP_DIR/prizes_event.json" <<'PY' || fail "奖金发放表内容异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d["sheets"] == ["奖金发放表"], d["sheets"]
table = d["tables"]["奖金发放表"]
assert table[0] == ["序号", "赛季", "赛事", "组别", "舞种", "选手姓名", "机构名称", "奖项", "金额(元)", "发放状态", "发放时间", "备注"], table[0]
assert len(table) == 3, table
for i, row in enumerate(table[1:], start=1):
    assert row[0] == str(i), row
    assert row[1] == "2027 成绩导入赛季" and row[2] == "2027 甲级赛" and row[3] == "U13" and row[4] == "classical", row
    assert row[5] in ("张小雨", "赵六") and row[6] == "", row
    assert row[7] == "champion" and abs(float(row[8]) - 2000.0) < 1e-6, row
    assert row[9] == "pending" and row[10] == "" and row[11] == "", row
assert "0.00" in d["styles"], d["styles"]
PY

# 登记发放后按状态筛选导出
http_call GET "/v1/prizes?event_id=${EVENT_ID}"
assert_status 200 "查询奖金列表"
PRIZE_ID="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
p = next(p for p in d["prizes"] if p["award"] == "champion")
print(p["id"])
PY
)"
http_call POST "/v1/prizes/${PRIZE_ID}/grant" '{"note":"已发放"}'
assert_status 200 "登记奖金发放"
download_call "$JAR" "/v1/prizes/export?event_id=${EVENT_ID}&status=granted" "$TMP_DIR/prizes_granted.xlsx"
assert_status 200 "按状态导出奖金发放表"
xlsx_dump "$TMP_DIR/prizes_granted.xlsx" > "$TMP_DIR/prizes_granted.json"
python3 - "$TMP_DIR/prizes_granted.json" <<'PY' || fail "已发放奖金导出行异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
t = d["tables"]["奖金发放表"]
assert len(t) == 2, t
row = t[1]
assert row[5] in ("张小雨", "赵六") and row[7] == "champion" and abs(float(row[8]) - 2000.0) < 1e-6, row
assert row[9] == "granted" and row[10] != "" and row[11] == "已发放", row
PY
download_call "$JAR" "/v1/prizes/export?season_id=${SEASON_ID}" "$TMP_DIR/prizes_season.xlsx"
assert_status 200 "按赛季导出奖金发放表"
download_call "$JAR" "/v1/prizes/export?event_id=01920000-0000-7000-8000-000000000099" "$DL_FILE"
assert_status 404 "奖金导出赛事不存在"
assert_reason EVENT_NOT_FOUND "奖金导出赛事不存在 reason"
download_call "$JAR" "/v1/events/${EVENT_ID}/prizes/export?status=bad" "$DL_FILE"
assert_status 400 "奖金导出非法状态"
assert_reason INVALID_RANKING_PARAMETER "奖金导出非法状态 reason"
pass "奖金发放表导出（列/金额元/筛选/权限）正常"

# 13. 审计日志校验（import_scores / scores_publish / prize.export）
python3 - "$DB_FILE" "$ADMIN_ID" "$EVENT_ID" "$BOARD_U13" "$BOARD_U11" <<'PY' || fail "admin_logs 审计校验失败"
import json, sqlite3, sys
db, admin_id, event_id, board_u13, board_u11 = sys.argv[1:6]
con = sqlite3.connect(db)
rows = con.execute("select admin_id, action, target_type, target_id, detail from admin_logs where action in ('admin.ranking.import_scores','admin.ranking.scores_publish','admin.prize.export')").fetchall()
by_action = {}
for admin, action, ttype, tid, detail in rows:
    assert admin == admin_id, (admin, action)
    raw = detail or "{}"
    assert "11010120150101" not in raw, raw
    by_action.setdefault(action, []).append((ttype, tid, json.loads(raw)))
imports = by_action.get("admin.ranking.import_scores", [])
assert len(imports) == 2, imports
batches = {d.get("import_batch") for _, _, d in imports}
assert batches == {"batch-score-1", "batch-score-2"}, batches
for ttype, tid, d in imports:
    assert ttype == "event" and tid == event_id, (ttype, tid)
    assert d.get("created_players") in (3, 1), d
    assert d.get("board_id") in (board_u13, board_u11), d
publishes = by_action.get("admin.ranking.scores_publish", [])
assert len(publishes) == 2, publishes
publish_batches = set()
for _, _, d in publishes:
    after = d.get("after") or d
    publish_batches.add(after.get("import_batch"))
assert publish_batches == {"batch-score-1", "batch-score-2"}, publishes
exports = by_action.get("admin.prize.export", [])
assert len(exports) == 3, exports
event_exports = [x for x in exports if x[0] == "event"]
assert len(event_exports) == 1 and event_exports[0][1] == event_id, exports
assert event_exports[0][2].get("rows") == 2, event_exports
assert any(x[2].get("status") == "granted" and x[2].get("rows") == 1 for x in exports), exports
PY
# 审计查询接口抽样
http_call GET "/v1/admin-logs?action=admin.ranking.import_scores&page_size=100"
assert_status 200 "查询成绩导入审计"
python3 - "$BODY_FILE" "$ADMIN_ID" <<'PY' || fail "审计查询接口异常"
import json, sys
body = json.load(open(sys.argv[1], encoding="utf-8"))
logs = body.get("logs") or []
assert len(logs) >= 2, logs
for log in logs:
    assert log.get("action") == "admin.ranking.import_scores" and log.get("adminId") == sys.argv[2], log
    detail = json.loads(log.get("detail") or "{}")
    assert detail.get("import_batch") in ("batch-score-1", "batch-score-2"), detail
PY
pass "审计日志（导入/发布/奖金导出）校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
