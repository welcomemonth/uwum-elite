#!/usr/bin/env bash
# Excel 导出基础设施与名单导出测试脚本
# 覆盖：报名名单 / 订单 / 候补 / 资料催收名单 xlsx 导出 ->
#       Content-Type/Disposition、工作表名与表头顺序、关键单元格与金额/时间格式、
#       证件号脱敏/不含明文、筛选参数、admin/super_admin 权限与 cs 403、未登录 401、
#       admin_logs 审计落库与结构校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18121}"
GRPC_PORT="${GRPC_PORT:-19121}"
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
touch "$JAR" "$CS_JAR"
BODY_FILE="$TMP_DIR/body.json"
XLSX_FILE="$TMP_DIR/export.xlsx"
HEADER_FILE="$TMP_DIR/headers.txt"

pass_count=0
fail() {
  echo "FAIL: $*" >&2
  if [[ -f "$BODY_FILE" ]]; then
    echo "响应体: $(head -c 2000 "$BODY_FILE")" >&2
  fi
  if [[ -f "$TMP_DIR/server.log" ]]; then
    echo "--- server.log 末尾 ---" >&2
    tail -40 "$TMP_DIR/server.log" >&2
  fi
  if [[ -f "$HEADER_FILE" ]]; then
    echo "--- response headers ---" >&2
    head -30 "$HEADER_FILE" >&2
  fi
  if [[ -f "$XLSX_FILE" ]]; then
    echo "--- xlsx/body 文件大小 ---" >&2
    ls -l "$XLSX_FILE" >&2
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

# download_call <jar|-> <url-path> <out-file>
# 设置 HTTP_STATUS / CONTENT_TYPE / CONTENT_DISPOSITION
CONTENT_TYPE=""
CONTENT_DISPOSITION=""
download_call() {
  local jar="$1" path="$2" out="$3"
  local args=(-sS -D "$HEADER_FILE" -o "$out" -w '%{http_code}')
  if [[ "$jar" != "-" ]]; then
    args+=(-b "$jar" -c "$jar")
  fi
  HTTP_STATUS="$(curl "${args[@]}" "${BASE}${path}")" || fail "下载失败 ${path}"
  if [[ "$HTTP_STATUS" != "200" && "$out" != "$BODY_FILE" ]]; then
    cp "$out" "$BODY_FILE"
  fi
  CONTENT_TYPE="$(tr -d '\r' < "$HEADER_FILE" | awk '/^[Cc]ontent-[Tt]ype:/{sub(/^[^:]*:[[:space:]]*/, ""); print; exit}')"
  CONTENT_DISPOSITION="$(tr -d '\r' < "$HEADER_FILE" | awk '/^[Cc]ontent-[Dd]isposition:/{sub(/^[^:]*:[[:space:]]*/, ""); print; exit}')"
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

assert_xlsx_headers() {
  local file="$1" desc="$2"
  if [[ "$CONTENT_TYPE" != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" ]]; then
    fail "${desc}: Content-Type 异常: ${CONTENT_TYPE}"
  fi
  if [[ "$CONTENT_DISPOSITION" != attachment\;\ filename=*\.xlsx* && "$CONTENT_DISPOSITION" != attachment\;filename=*\.xlsx* ]]; then
    fail "${desc}: Content-Disposition 异常: ${CONTENT_DISPOSITION}"
  fi
  python3 - "$file" <<'PY' || fail "${desc}: 不是合法的 xlsx"
import sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as z:
    assert z.testzip() is None
    names = set(z.namelist())
    assert "[Content_Types].xml" in names and "xl/workbook.xml" in names, names
PY
}

# 解析 xlsx 为 JSON：{"sheets":[name...],"cells":{sheet:[[cell text...]]}}
xlsx_dump() {
  python3 - "$1" <<'PY'
import json, re, sys, zipfile
import xml.etree.ElementTree as ET

path = sys.argv[1]
ns = {
    "m": "http://schemas.openxmlformats.org/spreadsheetml/2006/main",
    "r": "http://schemas.openxmlformats.org/officeDocument/2006/relationships",
    "pr": "http://schemas.openxmlformats.org/package/2006/relationships",
}
with zipfile.ZipFile(path) as z:
    names = set(z.namelist())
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
        return col - 1, int(m.group(2)) - 1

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
                ci, ri = col_index(ref)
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
            row = [rows[ri].get(ci, "") for ci in range(max_col + 1)]
            matrix.append(row)
        out[name] = matrix

    styles = z.read("xl/styles.xml").decode("utf-8", "replace") if "xl/styles.xml" in names else ""
print(json.dumps({"sheets": sheet_names, "tables": out, "styles": styles}, ensure_ascii=False))
PY
}

# 1. 构建并启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
UWUM_UPLOAD_DIR="$UPLOAD_DIR" WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do
  if curl -s -o /dev/null "${BASE}/v1/orders"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/orders" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 初始化管理员并登录
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "超级管理员登录"
ADMIN_ID="$(json_field id)"
http_call POST /v1/admins/create '{"admin":{"username":"cs01","password":"Init@12345","role":"cs","name":"客服导出"}}'
assert_status 200 "创建 cs 账号"
jar_call "$CS_JAR" POST /v1/admins/login '{"username":"cs01","password":"Init@12345"}'
assert_status 200 "cs 登录"
pass "管理员与 cs 账号准备完成"

# 3. 权限校验：未登录 401，cs 403
for path in "/v1/events/01920000-0000-7000-8000-000000000099/registrations/export" "/v1/orders/export" "/v1/waitlists/export" "/v1/materials/missing/export"; do
  download_call - "$path" "$XLSX_FILE"
  assert_status 401 "未登录访问 ${path}"
  assert_reason UNAUTHENTICATED "未登录 reason ${path}"
  jar_call "$CS_JAR" GET "$path"
  assert_status 403 "cs 访问 ${path}"
  assert_reason PERMISSION_DENIED "cs reason ${path}"
done
pass "未登录 401 与 cs 403 权限校验正常"

# 4. 准备基础数据：赛事 + 组别 + 选手 + 报名 + 订单 + 支付 + 候补 + 资料
echo ">>> 准备测试数据..."
SEASON_ID="01920000-0000-7000-8000-00000000ee21"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2027 导出测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\",\"fee\":98000,\"material_check_at\":\"2030-01-01T00:00:00Z\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"

ID_A="110101201501011234"
ID_B="110101201501015678"
ID_C="110101201501019012"
http_call POST /v1/players "{\"player\":{\"name\":\"张小雨\"},\"id_card\":\"${ID_A}\"}"
assert_status 200 "创建选手甲"
PLAYER_A="$(json_field id)"
PLAYER_A_NO="$(json_field playerNo)"
http_call POST /v1/players "{\"player\":{\"name\":\"李四\"},\"id_card\":\"${ID_B}\"}"
assert_status 200 "创建选手乙"
PLAYER_B="$(json_field id)"
PLAYER_B_NO="$(json_field playerNo)"
http_call POST /v1/players "{\"player\":{\"name\":\"王五\"},\"id_card\":\"${ID_C}\"}"
assert_status 200 "创建选手丙"
PLAYER_C="$(json_field id)"

# 报名甲：支付回调后置 active；报名乙：支付回调后置 active；报名丙：取消留档
http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_A}\",\"contact_phone\":\"13800138000\"}"
assert_status 200 "创建报名甲"
REG_A="$(json_field id)"
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${REG_A}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建订单甲"
ORDER_A="$(json_field id)"
ORDER_A_NO="$(json_field orderNo)"
TXN_A="42000020270101000001"
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER_A}\",\"transaction_id\":\"${TXN_A}\",\"amount\":98000,\"status\":\"success\"}"
assert_status 200 "支付订单甲"

http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_B}\",\"contact_phone\":\"13900139000\"}"
assert_status 200 "创建报名乙"
REG_B="$(json_field id)"
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${REG_B}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建订单乙"
ORDER_B="$(json_field id)"
ORDER_B_NO="$(json_field orderNo)"
TXN_B="42000020270101000002"
http_call POST /v1/payments/notify "{\"order_id\":\"${ORDER_B}\",\"transaction_id\":\"${TXN_B}\",\"amount\":98000,\"status\":\"success\"}"
assert_status 200 "支付订单乙"

http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_C}\",\"contact_phone\":\"13700137000\"}"
assert_status 200 "创建报名丙"
REG_C="$(json_field id)"
http_call POST /v1/orders "{\"items\":[{\"item_type\":\"registration_fee\",\"ref_id\":\"${REG_C}\",\"name_snapshot\":\"报名费\",\"unit_price\":98000,\"quantity\":1}]}"
assert_status 200 "创建订单丙"
ORDER_C="$(json_field id)"
http_call POST "/v1/orders/${ORDER_C}/cancel" '{"cancel_reason":"user_cancel"}'
assert_status 200 "取消订单丙"
http_call POST "/v1/registrations/${REG_C}/cancel" '{}'
assert_status 200 "取消报名丙"

# 资料甲：文本 3 项 + 照片 + 音频 -> 6/8，缺 express_address、special_req
http_call PUT "/v1/registrations/${REG_A}/materials" '{"program_name":"春闺梦","teacher_name":"王老师","work_intro":"作品说明"}'
assert_status 200 "更新报名甲文本资料"
# 报名乙未上传，标记已联系
http_call POST "/v1/registrations/${REG_B}/materials/contacts" '{"note":"已电话提醒"}'
assert_status 200 "标记报名乙已联系"

PHOTO_FILE="$TMP_DIR/photo.png"
AUDIO_FILE="$TMP_DIR/audio.mp3"
python3 - "$PHOTO_FILE" "$AUDIO_FILE" <<'PY'
import struct, sys, zlib

def make_png(path, w, h, rgb):
    raw = b"".join(b"\x00" + bytes(rgb) * w for _ in range(h))
    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data) & 0xffffffff)
    png = (b"\x89PNG\r\n\x1a\n"
           + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0))
           + chunk(b"IDAT", zlib.compress(raw))
           + chunk(b"IEND", b""))
    open(path, "wb").write(png)

def make_mp3(path, frames):
    frame = bytearray(417)
    frame[0:4] = bytes([0xFF, 0xFB, 0x90, 0x00])
    with open(path, "wb") as f:
        for _ in range(frames):
            f.write(frame)

make_png(sys.argv[1], 64, 48, (200, 30, 30))
make_mp3(sys.argv[2], 10)
PY
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X PUT \
  -b "$JAR" -c "$JAR" -H 'Accept: application/protojson' \
  -F "photo=@${PHOTO_FILE};filename=photo.png" \
  "${BASE}/v1/registrations/${REG_A}/materials/photo")" || fail "上传照片失败"
assert_status 200 "上传报名甲照片"
HTTP_STATUS="$(curl -sS -o "$BODY_FILE" -w '%{http_code}' -X PUT \
  -b "$JAR" -c "$JAR" -H 'Accept: application/protojson' \
  -F "audio=@${AUDIO_FILE};filename=audio.mp3" \
  "${BASE}/v1/registrations/${REG_A}/materials/audio")" || fail "上传音频失败"
assert_status 200 "上传报名甲音频"

# 候补：1 已通知、2 移出、3 等待（无证件号）
http_call POST /v1/waitlists "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_A}\",\"name\":\"候补甲\",\"institution\":\"小天鹅舞蹈\",\"phone\":\"13800000001\"}"
assert_status 200 "登记候补甲"
WAIT_A="$(json_field id)"
http_call POST "/v1/waitlists/${WAIT_A}/notify" '{}'
assert_status 200 "通知候补甲"
http_call POST /v1/waitlists "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${PLAYER_B}\",\"name\":\"候补乙\",\"phone\":\"13800000002\"}"
assert_status 200 "登记候补乙"
WAIT_B="$(json_field id)"
http_call POST /v1/waitlists "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"name\":\"候补丙\",\"phone\":\"13800000003\"}"
assert_status 200 "登记候补丙"
http_call POST "/v1/waitlists/${WAIT_B}/remove" '{"reason":""}'
assert_status 200 "移出候补乙"
pass "基础数据准备完成"

# 5. 报名名单导出
download_call "$JAR" "/v1/events/${EVENT_ID}/registrations/export" "$XLSX_FILE"
assert_status 200 "导出报名名单"
assert_xlsx_headers "$XLSX_FILE" "报名名单导出"
# 用独立 python 解析并校验（通过 xlsx_dump 输出）
XLSX_JSON="$TMP_DIR/reg.json"
xlsx_dump "$XLSX_FILE" > "$XLSX_JSON"
python3 - "$XLSX_JSON" "$PLAYER_A_NO" "$PLAYER_B_NO" "$ID_A" "$ID_B" "$ID_C" "$ORDER_A_NO" <<'PY' || fail "报名名单导出内容校验失败"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
no_a, no_b, id_a, id_b, id_c, order_a_no = sys.argv[2:8]
assert d["sheets"] == ["报名名单"], d["sheets"]
rows = d["tables"]["报名名单"]
headers = rows[0]
want = ["订单号", "选手姓名", "选手编号", "组别", "舞种", "机构", "资料完成度", "缺失资料项", "联系电话", "报名状态", "报名时间"]
assert headers == want, headers
assert len(rows) == 3, rows  # 表头 + active 甲/乙（丙已取消默认不含）
idx = {h: i for i, h in enumerate(headers)}
by_no = {r[idx["选手编号"]]: r for r in rows[1:]}
assert set(by_no) == {no_a, no_b}, by_no.keys()
a = by_no[no_a]
assert a[idx["订单号"]] == order_a_no, a
assert a[idx["选手姓名"]] == "张小雨", a
assert a[idx["组别"]] == "U11" and a[idx["舞种"]] == "classical", a
assert a[idx["资料完成度"]] == "6/8", a
assert a[idx["缺失资料项"]] == "express_address,special_req", a
assert a[idx["联系电话"]] == "13800138000", a
assert a[idx["报名状态"]] == "active", a
assert a[idx["报名时间"]], a
b = by_no[no_b]
assert b[idx["资料完成度"]] == "1/8", b
assert b[idx["缺失资料项"]] == "photo,audio,program_name,teacher_name,express_address,work_intro,special_req", b
assert b[idx["报名状态"]] == "active", b
raw = json.dumps(d, ensure_ascii=False)
for secret in (id_a, id_b, id_c):
    assert secret not in raw, "导出文件不应包含证件号明文"
assert "0.00" in d["styles"], "styles.xml 应包含金额两位小数格式"
assert "<b" in d["styles"], "表头应加粗"
PY
pass "报名名单导出内容与样式正常"

# include_canceled=true 含已取消报名
download_call "$JAR" "/v1/events/${EVENT_ID}/registrations/export?include_canceled=true" "$TMP_DIR/reg_canceled.xlsx"
assert_status 200 "导出含取消报名名单"
xlsx_dump "$TMP_DIR/reg_canceled.xlsx" > "$TMP_DIR/reg_canceled.json"
python3 - "$TMP_DIR/reg_canceled.json" <<'PY' || fail "include_canceled 导出异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
rows = d["tables"]["报名名单"]
assert len(rows) == 4, rows
statuses = sorted(r[9] for r in rows[1:])
assert statuses == ["active", "active", "canceled"], statuses
PY
pass "include_canceled 参数生效"

# 6. 订单导出
download_call "$JAR" "/v1/orders/export?filter=event_id%3D%22x%22" "$TMP_DIR/bad.xlsx"
assert_status 400 "订单导出非法 filter"
assert_reason INVALID_ORDER_PARAMETER "订单导出非法 filter"
download_call "$JAR" "/v1/orders/export" "$XLSX_FILE"
assert_status 200 "导出订单"
assert_xlsx_headers "$XLSX_FILE" "订单导出"
xlsx_dump "$XLSX_FILE" > "$TMP_DIR/order.json"
python3 - "$TMP_DIR/order.json" "$ORDER_A_NO" "$ORDER_B_NO" "$TXN_A" "$TXN_B" "$PLAYER_A_NO" "$PLAYER_B_NO" "$ID_A" "$ID_B" <<'PY' || fail "订单导出内容校验失败"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
order_a_no, order_b_no, txn_a, txn_b, no_a, no_b, id_a, id_b = sys.argv[2:10]
assert d["sheets"] == ["订单列表"], d["sheets"]
rows = d["tables"]["订单列表"]
headers = rows[0]
want = ["订单号", "微信支付单号", "赛事", "组别", "舞种", "选手编号", "选手姓名", "证件类型", "金额(元)", "状态", "来源", "支付时间", "创建时间"]
assert headers == want, headers
assert len(rows) == 4, rows  # 表头 + 3 个订单
idx = {h: i for i, h in enumerate(headers)}
by_no = {r[idx["订单号"]]: r for r in rows[1:]}
a = by_no[order_a_no]
assert a[idx["微信支付单号"]] == txn_a, a
assert a[idx["赛事"]] == "2027 导出测试赛", a
assert a[idx["组别"]] == "U11" and a[idx["舞种"]] == "classical", a
assert a[idx["选手编号"]] == no_a and a[idx["选手姓名"]] == "张小雨", a
assert a[idx["证件类型"]] == "id_card", a
assert a[idx["金额(元)"]] == "980.00", a
assert a[idx["状态"]] == "paid" and a[idx["来源"]] == "manual", a
assert a[idx["支付时间"]] and a[idx["创建时间"]], a
b = by_no[order_b_no]
assert b[idx["微信支付单号"]] == txn_b and b[idx["选手编号"]] == no_b, b
raw = json.dumps(d, ensure_ascii=False)
assert id_a not in raw and id_b not in raw
PY
# 筛选：status="paid" 仅返回 2 条；order_by 生效
download_call "$JAR" "/v1/orders/export?filter=status%3D%22paid%22&order_by=paid_at%20desc" "$TMP_DIR/order_paid.xlsx"
assert_status 200 "导出已支付订单"
xlsx_dump "$TMP_DIR/order_paid.xlsx" > "$TMP_DIR/order_paid.json"
python3 - "$TMP_DIR/order_paid.json" <<'PY' || fail "订单导出筛选异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
rows = d["tables"]["订单列表"]
assert len(rows) == 3, rows
assert all(r[9] == "paid" for r in rows[1:]), rows
PY
pass "订单导出筛选/列/金额格式正常"

# 7. 候补导出
download_call "$JAR" "/v1/waitlists/export?filter=event_id%3D%22${EVENT_ID}%22&order_by=position_no" "$XLSX_FILE"
assert_status 200 "导出候补名单"
assert_xlsx_headers "$XLSX_FILE" "候补导出"
xlsx_dump "$XLSX_FILE" > "$TMP_DIR/waitlist.json"
python3 - "$TMP_DIR/waitlist.json" "$ID_A" "$ID_B" "$ID_C" <<'PY' || fail "候补导出内容校验失败"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
id_a, id_b, id_c = sys.argv[2:5]
assert d["sheets"] == ["候补名单"], d["sheets"]
rows = d["tables"]["候补名单"]
headers = rows[0]
want = ["队列序号", "姓名", "证件号(脱敏)", "机构", "联系电话", "状态", "赛事", "组别", "舞种", "提交时间", "通知时间", "处理时间"]
assert headers == want, headers
assert len(rows) == 4, rows
assert [r[0] for r in rows[1:]] == ["1", "2", "3"], rows
w1, w2, w3 = rows[1], rows[2], rows[3]
assert w1[1] == "候补甲" and w1[2] == "******" and w1[3] == "小天鹅舞蹈" and w1[4] == "13800000001", w1
assert w1[5] == "notified" and w1[6] == "2027 导出测试赛" and w1[7] == "U11" and w1[8] == "classical", w1
assert w1[10] and not w1[11], w1  # 通知时间有值、处理时间为空
assert w2[1] == "候补乙" and w2[2] == "******" and w2[5] == "removed", w2
assert w2[11], w2  # 移出写入处理时间
assert w3[1] == "候补丙" and w3[2] == "" and w3[5] == "waiting", w3
raw = json.dumps(d, ensure_ascii=False)
for secret in (id_a, id_b, id_c):
    assert secret not in raw, "候补导出不应包含完整证件号"
PY
# 按状态筛选候补
download_call "$JAR" "/v1/waitlists/export?filter=status%3D%22notified%22&order_by=position_no" "$TMP_DIR/waitlist_notified.xlsx"
assert_status 200 "筛选已通知候补导出"
xlsx_dump "$TMP_DIR/waitlist_notified.xlsx" > "$TMP_DIR/waitlist_notified.json"
python3 - "$TMP_DIR/waitlist_notified.json" <<'PY' || fail "候补筛选导出异常"
import json, sys
rows = json.load(open(sys.argv[1], encoding="utf-8"))["tables"]["候补名单"]
assert len(rows) == 2 and rows[1][1] == "候补甲", rows
PY
pass "候补导出列/脱敏/时间与筛选正常"

# 8. 资料催收名单导出
download_call "$JAR" "/v1/materials/missing/export?event_id=${EVENT_ID}" "$XLSX_FILE"
assert_status 200 "导出资料催收名单"
assert_xlsx_headers "$XLSX_FILE" "资料催收导出"
xlsx_dump "$XLSX_FILE" > "$TMP_DIR/missing.json"
python3 - "$TMP_DIR/missing.json" "$PLAYER_A_NO" "$PLAYER_B_NO" "$ORDER_A_NO" <<'PY' || fail "资料催收导出内容校验失败"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
no_a, no_b, order_a_no = sys.argv[2:5]
assert d["sheets"] == ["资料催收名单"], d["sheets"]
rows = d["tables"]["资料催收名单"]
headers = rows[0]
want = ["赛事", "组别", "舞种", "选手姓名", "选手编号", "联系电话", "资料完成度", "缺失项", "资料截止", "最后上传", "已联系", "联系时间", "订单号"]
assert headers == want, headers
# 催收名单固定包含 photo/audio/program_name 任一缺失的 active 报名：
# 报名甲已传齐 photo/audio/program_name，仅剩 express_address/special_req，不在催收名单中
assert len(rows) == 2, rows
idx = {h: i for i, h in enumerate(headers)}
b = rows[1]
assert b[idx["赛事"]] == "2027 导出测试赛" and b[idx["组别"]] == "U11" and b[idx["舞种"]] == "classical", b
assert b[idx["选手姓名"]] == "李四" and b[idx["选手编号"]] == no_b and b[idx["联系电话"]] == "13900139000", b
assert b[idx["资料完成度"]] == "1/8", b
assert b[idx["缺失项"]] == "photo,audio,program_name,teacher_name,express_address,work_intro,special_req", b
assert b[idx["资料截止"]] and b[idx["最后上传"]], b
assert b[idx["已联系"]] == "是" and b[idx["联系时间"]], b
assert b[idx["订单号"]], b
PY
# missing_item 筛选 + 非法参数
download_call "$JAR" "/v1/materials/missing/export?event_id=${EVENT_ID}&missing_item=audio&deadline_state=open" "$TMP_DIR/missing_audio.xlsx"
assert_status 200 "按缺失项筛选导出"
xlsx_dump "$TMP_DIR/missing_audio.xlsx" > "$TMP_DIR/missing_audio.json"
python3 - "$TMP_DIR/missing_audio.json" "$PLAYER_B_NO" <<'PY' || fail "资料催收筛选异常"
import json, sys
rows = json.load(open(sys.argv[1], encoding="utf-8"))["tables"]["资料催收名单"]
assert len(rows) == 2 and rows[1][4] == sys.argv[2], rows
PY
download_call "$JAR" "/v1/materials/missing/export?missing_item=bad" "$XLSX_FILE"
assert_status 400 "资料催收非法 missing_item"
assert_reason INVALID_MATERIAL_PARAMETER "资料催收非法 missing_item"
# missing_item=contact_phone 无匹配：两个 active 报名均已有联系电话
download_call "$JAR" "/v1/materials/missing/export?event_id=${EVENT_ID}&missing_item=contact_phone&deadline_state=open" "$TMP_DIR/missing_none.xlsx"
assert_status 200 "按缺失项筛选无结果导出"
xlsx_dump "$TMP_DIR/missing_none.xlsx" > "$TMP_DIR/missing_none.json"
python3 - "$TMP_DIR/missing_none.json" <<'PY' || fail "资料催收空结果导出异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
rows = d["tables"]["资料催收名单"]
assert len(rows) == 1, rows  # 仅表头
PY
pass "资料催收导出列/完成度/筛选正常"

# 9. 错误参数校验
download_call "$JAR" "/v1/events/not-a-uuid/registrations/export" "$XLSX_FILE"
assert_status 400 "非法赛事 ID"
assert_reason INVALID_EVENT_ID "非法赛事 ID"
download_call "$JAR" "/v1/events/01920000-0000-7000-8000-000000000099/registrations/export" "$XLSX_FILE"
assert_status 404 "赛事不存在"
assert_reason EVENT_NOT_FOUND "赛事不存在"
download_call "$JAR" "/v1/events/${EVENT_ID}/registrations/export?include_canceled=maybe" "$XLSX_FILE"
assert_status 400 "非法 include_canceled"
assert_reason INVALID_REGISTRATION_PARAMETER "非法 include_canceled"
download_call "$JAR" "/v1/waitlists/export?filter=status%3D%3D1" "$XLSX_FILE"
assert_status 400 "候补非法 filter"
assert_reason INVALID_WAITLIST_PARAMETER "候补非法 filter"
pass "导出错误参数校验正常"

# 10. admin_logs 审计校验（接口 + 数据库）
for action in admin.registration.export admin.order.export admin.waitlist.export admin.material.export; do
  http_call GET "/v1/admin-logs?action=${action}&page_size=50"
  assert_status 200 "查询审计日志 ${action}"
  python3 - "$BODY_FILE" "$ADMIN_ID" "$EVENT_ID" "$action" <<'PY' || fail "审计日志接口校验失败 ${action}"
import json, sys
body = json.load(open(sys.argv[1], encoding="utf-8"))
admin_id, event_id, action = sys.argv[2:5]
logs = body.get("logs") or []
assert logs, f"缺少 {action} 日志"
for log in logs:
    assert log.get("action") == action, log
    assert log.get("adminId") == admin_id, log
    detail = json.loads(log.get("detail") or "{}")
    assert "rows" in detail, detail
if action == "admin.registration.export":
    assert any(json.loads(l.get("detail") or "{}").get("event_id") == event_id for l in logs), logs
    assert any(json.loads(l.get("detail") or "{}").get("include_canceled") is False for l in logs), logs
    assert any(json.loads(l.get("detail") or "{}").get("include_canceled") is True for l in logs), logs
if action in ("admin.order.export", "admin.waitlist.export"):
    assert any("filter" in json.loads(l.get("detail") or "{}") for l in logs), logs
if action == "admin.material.export":
    assert any(json.loads(l.get("detail") or "{}").get("missing_item") == "audio" for l in logs), logs
PY
done
# cs 的失败导出不应写入审计日志（只有成功导出记录）
python3 - "$DB_FILE" "$ADMIN_ID" "$EVENT_ID" <<'PY' || fail "admin_logs 数据库校验失败"
import json, sqlite3, sys
db, admin_id, event_id = sys.argv[1:4]
con = sqlite3.connect(db)
cols = [r[1] for r in con.execute('pragma table_info("admin_logs")')]
assert "updated_at" not in cols, cols  # 只追加表
rows = con.execute("select admin_id, action, target_type, target_id, detail from admin_logs where action like 'admin.%.export'").fetchall()
actions = {}
for admin, action, target_type, target_id, detail in rows:
    assert admin == admin_id, (admin, action)
    assert json.loads(detail)["rows"] >= 0
    actions.setdefault(action, []).append((target_type, target_id, json.loads(detail)))
assert set(actions) == {
    "admin.registration.export", "admin.order.export",
    "admin.waitlist.export", "admin.material.export",
}, actions.keys()
reg_logs = actions["admin.registration.export"]
assert any(t == "event" and tid == event_id for t, tid, _ in reg_logs), reg_logs
assert len(reg_logs) == 2, len(reg_logs)  # 默认 + include_canceled
assert len(actions["admin.order.export"]) == 2, len(actions["admin.order.export"])  # 含 1 次 400 不记
assert len(actions["admin.waitlist.export"]) == 2, len(actions["admin.waitlist.export"])
assert len(actions["admin.material.export"]) == 3, len(actions["admin.material.export"])
assert any(d["rows"] == 2 for _, _, d in actions["admin.order.export"]), actions["admin.order.export"]
PY
pass "admin_logs 落库与内容校验正常"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
