#!/usr/bin/env bash
# 赛季级规则与系统配置扩展（T35）流程测试脚本
# 覆盖：
#   1) 赛季级 score_rules / prize_rules settings 键读写、JSON 结构校验、审计日志（admin.season.*_rules_update）
#   2) 规则优先级：events > season(settings) > 内置默认，且实际影响积分/奖金计算
#   3) settings.sensitive_words 关键词过滤（命中拦截、大小写、缺失/空数组/非法 JSON 容错）
#   4) 公开 GET /v1/config 聚合当前赛季/选项/晋级名额/四个公开内容摘要/updatedAt 与缓存头（Cache-Control/ETag/Last-Modified），
#      免登录且不泄露非公开 settings
#   5) 权限隔离：仅 admin/super_admin 可读写赛季规则，cs 403，未登录 401
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18135}"
GRPC_PORT="${GRPC_PORT:-19135}"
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
HEADER_FILE="$TMP_DIR/headers.txt"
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

# 直接写 settings 表（敏感词 / 晋级名额等无后台通用写接口的配置项）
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

season_score_body() {
  python3 - "$1" "$2" <<'PY'
import json, sys
champion = float(sys.argv[1])
prize = int(sys.argv[2])
score = {
    "schema_version": 1,
    "base_points": {"champion": champion, "runner_up": 40},
    "level_weights": {"grade_a": 1.0, "super": 1.0},
    "size_bands": [{"min_players": 0, "factor": 1.0}],
}
print(json.dumps({"score_rules": json.dumps(score, ensure_ascii=False)}, ensure_ascii=False))
PY
}

season_prize_body() {
  python3 - "$1" "$2" <<'PY'
import json, sys
champion = int(sys.argv[1])
top3 = int(sys.argv[2])
prize = {
    "schema_version": 1,
    "grade_a": {"threshold": 1, "high": {"champion": champion}, "low": {"champion": champion}},
    "super": {"threshold": 1, "high": {"champion": champion}, "low": {"champion": champion}},
    "institution": {"top3": top3},
}
print(json.dumps({"prize_rules": json.dumps(prize, ensure_ascii=False)}, ensure_ascii=False))
PY
}

event_body() {
  # $1=season_id $2=name $3=level $4=score_rules $5=prize_rules
  python3 - "$1" "$2" "$3" "$4" "$5" <<'PY'
import json, sys
season_id, name, level, score_rules, prize_rules = sys.argv[1:6]
print(json.dumps({"event": {
    "season_id": season_id, "name": name, "level": level, "venue": "测试馆",
    "score_rules": score_rules, "prize_rules": prize_rules,
}}, ensure_ascii=False))
PY
}

publish_scores_body() {
  # $1=board_id $2=player_id $3=institution
  python3 - "$1" "$2" "$3" <<'PY'
import json, sys
board_id, player_id, institution = sys.argv[1:4]
print(json.dumps({"board_id": board_id, "rows": [
    {"player_id": player_id, "award": "champion", "institution_name": institution},
]}, ensure_ascii=False))
PY
}

# 1. 构建并启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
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

# 2. 种子管理员登录 + 创建 cs 账号
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call POST /v1/admins/create '{"admin":{"username":"cs01","password":"Init@12345","role":"cs","name":"客服小李"}}'
assert_status 200 "创建 cs 账号"
login_jar "$CS_JAR" cs01 'Init@12345'
[[ "$HTTP_STATUS" == "200" ]] || fail "cs 登录失败: HTTP ${HTTP_STATUS}"
pass "管理员/cs 登录准备完成"

# 3. 创建赛季与权限隔离
http_call POST /v1/seasons '{"season":{"name":"2027 配置赛季"}}'
assert_status 200 "创建赛季"
SEASON="$(json_field id)"
http_call POST "/v1/seasons/${SEASON}/activate" '{}'
assert_status 200 "激活赛季"

http_call GET "/v1/seasons/${SEASON}/score-rules" "" 0
assert_status 401 "未登录读取赛季积分规则应 401"
jar_call "$CS_JAR" GET "/v1/seasons/${SEASON}/score-rules"
assert_status 403 "cs 读取赛季积分规则应 403"
jar_call "$CS_JAR" PUT "/v1/seasons/${SEASON}/score-rules" "$(season_score_body 200 55500)"
assert_status 403 "cs 写入赛季积分规则应 403"
jar_call "$CS_JAR" GET "/v1/seasons/${SEASON}/prize-rules"
assert_status 403 "cs 读取赛季奖金规则应 403"
jar_call "$CS_JAR" PUT "/v1/seasons/${SEASON}/prize-rules" "$(season_prize_body 55500 777)"
assert_status 403 "cs 写入赛季奖金规则应 403"
pass "赛季规则权限隔离正常"

# 4. 赛季规则默认值、校验、读写与审计
http_call GET "/v1/seasons/${SEASON}/score-rules"
assert_status 200 "读取默认赛季积分规则"
python3 - "$BODY_FILE" "$SEASON" <<'PY' || fail "默认积分规则响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("seasonId") == sys.argv[2], d
assert d.get("source") == "default", d
rules = json.loads(d.get("scoreRules") or "{}")
assert rules.get("base_points", {}).get("champion") == 100, rules
assert rules.get("size_bands"), rules
PY
http_call GET "/v1/seasons/${SEASON}/prize-rules"
assert_status 200 "读取默认赛季奖金规则"
python3 - "$BODY_FILE" <<'PY' || fail "默认奖金规则响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("source") == "default", d
rules = json.loads(d.get("prizeRules") or "{}")
assert rules.get("grade_a", {}).get("high", {}).get("champion") == 200000, rules
PY

http_call PUT "/v1/seasons/${SEASON}/score-rules" '{"score_rules":"not-json"}'
assert_status 400 "非法 JSON 积分规则"
assert_reason INVALID_RANKING_PARAMETER "非法 JSON 积分规则"
http_call PUT "/v1/seasons/${SEASON}/score-rules" '{"score_rules":"{}"}'
assert_status 400 "缺字段积分规则"
assert_reason INVALID_RANKING_PARAMETER "缺字段积分规则"
http_call PUT "/v1/seasons/${SEASON}/score-rules" '{"score_rules":""}'
assert_status 400 "空积分规则"
assert_reason INVALID_RANKING_PARAMETER "空积分规则"
http_call PUT "/v1/seasons/${SEASON}/prize-rules" '{"prize_rules":"{\"grade_a\":{\"threshold\":1,\"high\":{\"champion\":-1}}}"}'
assert_status 400 "负数奖金规则"
assert_reason INVALID_RANKING_PARAMETER "负数奖金规则"
http_call PUT "/v1/seasons/01920000-0000-7000-8000-000000000099/score-rules" "$(season_score_body 200 55500)"
assert_status 404 "赛季不存在"
assert_reason SEASON_NOT_FOUND "赛季不存在"

http_call PUT "/v1/seasons/${SEASON}/score-rules" "$(season_score_body 200 55500)"
assert_status 200 "写入赛季积分规则"
python3 - "$BODY_FILE" "$SEASON" <<'PY' || fail "写入积分规则响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("seasonId") == sys.argv[2] and d.get("source") == "season", d
assert d.get("updatedAt"), d
rules = json.loads(d.get("scoreRules") or "{}")
assert rules.get("base_points", {}).get("champion") == 200, rules
PY
http_call PUT "/v1/seasons/${SEASON}/prize-rules" "$(season_prize_body 55500 777)"
assert_status 200 "写入赛季奖金规则"
http_call GET "/v1/seasons/${SEASON}/score-rules"
assert_status 200 "读取已配置积分规则"
python3 - "$BODY_FILE" <<'PY' || fail "已配置积分规则读取异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("source") == "season" and d.get("updatedAt"), d
assert json.loads(d["scoreRules"])["base_points"]["champion"] == 200, d
PY
http_call GET "/v1/seasons/${SEASON}/prize-rules"
assert_status 200 "读取已配置奖金规则"
python3 - "$BODY_FILE" <<'PY' || fail "已配置奖金规则读取异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("source") == "season", d
assert json.loads(d["prizeRules"])["grade_a"]["high"]["champion"] == 55500, d
PY

# 审计日志：admin.season.score_rules_update / prize_rules_update
http_call GET "/v1/admin-logs?action=admin.season.score_rules_update&target_type=settings&target_id=season:${SEASON}:score_rules"
assert_status 200 "查询积分规则审计日志"
python3 - "$BODY_FILE" <<'PY' || fail "积分规则审计日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1, logs
assert logs[0].get("action") == "admin.season.score_rules_update", logs
detail = json.loads(logs[0].get("detail") or "{}")
assert detail.get("key") and detail.get("after"), detail
PY
http_call GET "/v1/admin-logs?action=admin.season.prize_rules_update&target_type=settings&target_id=season:${SEASON}:prize_rules"
assert_status 200 "查询奖金规则审计日志"
python3 - "$BODY_FILE" <<'PY' || fail "奖金规则审计日志异常"
import json, sys
logs = json.load(open(sys.argv[1], encoding="utf-8")).get("logs") or []
assert len(logs) == 1 and logs[0].get("action") == "admin.season.prize_rules_update", logs
PY
pass "赛季规则默认回退/校验/读写/审计正常"

# 5. 规则优先级：events > season(settings) > 内置默认
http_call POST /v1/players '{"player":{"name":"选手甲"},"id_card":"110101201501011251"}'
assert_status 200 "创建选手甲"
P1="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"选手乙"},"id_card":"110101201501011252"}'
assert_status 200 "创建选手乙"
P2="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"选手丙"},"id_card":"110101201501011253"}'
assert_status 200 "创建选手丙"
P3="$(json_field id)"

# 5.1 赛事未配置规则 -> 赛季 settings（200 分 / 55500 分）
http_call POST /v1/events "$(event_body "$SEASON" "2027 赛季规则赛" grade_a "" "")"
assert_status 200 "创建赛事一"
EVENT1="$(json_field id)"
http_call POST /v1/boards "{\"season_id\":\"${SEASON}\",\"level\":\"U13\",\"dance_type\":\"classical\"}"
assert_status 200 "创建榜单一"
BOARD1="$(json_field id)"
http_call POST "/v1/events/${EVENT1}/scores" "$(publish_scores_body "$BOARD1" "$P1" "小天鹅")"
assert_status 200 "按赛季规则发布成绩"
python3 - "$BODY_FILE" <<'PY' || fail "赛季规则未影响积分/奖金计算"
import json, sys
rs = json.load(open(sys.argv[1], encoding="utf-8")).get("results") or []
assert len(rs) == 1, rs
assert rs[0]["points"] == 200, rs[0]
assert int(rs[0]["prizeAmount"]) == 55500, rs[0]
PY

# 5.2 赛事级规则存在 -> 优先于赛季 settings（30 分 / 12345 分）
EVENT_SCORE="$(python3 - <<'PY'
import json
print(json.dumps({"base_points":{"champion":30},"level_weights":{"grade_a":1.0},"size_bands":[{"min_players":0,"factor":1.0}]}, ensure_ascii=False))
PY
)"
EVENT_PRIZE="$(python3 - <<'PY'
import json
print(json.dumps({"grade_a":{"threshold":1,"high":{"champion":12345},"low":{"champion":12345}}}))
PY
)"
http_call POST /v1/events "$(event_body "$SEASON" "2027 赛事规则赛" grade_a "$EVENT_SCORE" "$EVENT_PRIZE")"
assert_status 200 "创建赛事二（赛事级规则）"
EVENT2="$(json_field id)"
http_call POST /v1/boards "{\"season_id\":\"${SEASON}\",\"level\":\"U15\",\"dance_type\":\"classical\"}"
assert_status 200 "创建榜单二"
BOARD2="$(json_field id)"
http_call POST "/v1/events/${EVENT2}/scores" "$(publish_scores_body "$BOARD2" "$P2" "另一机构")"
assert_status 200 "按赛事规则发布成绩"
python3 - "$BODY_FILE" <<'PY' || fail "赛事级规则未优先于赛季规则"
import json, sys
rs = json.load(open(sys.argv[1], encoding="utf-8")).get("results") or []
assert len(rs) == 1, rs
assert rs[0]["points"] == 30, rs[0]
assert int(rs[0]["prizeAmount"]) == 12345, rs[0]
PY

# 5.3 无赛事规则且无赛季配置 -> 内置默认（100 分 / 100000 分）
http_call POST /v1/seasons '{"season":{"name":"2027 默认赛季"}}'
assert_status 200 "创建第二赛季"
SEASON2="$(json_field id)"
http_call POST /v1/events "$(event_body "$SEASON2" "2027 默认规则赛" grade_a "" "")"
assert_status 200 "创建赛事三"
EVENT3="$(json_field id)"
http_call POST /v1/boards "{\"season_id\":\"${SEASON2}\",\"level\":\"U11\",\"dance_type\":\"classical\"}"
assert_status 200 "创建榜单三"
BOARD3="$(json_field id)"
http_call POST "/v1/events/${EVENT3}/scores" "$(publish_scores_body "$BOARD3" "$P3" "第三机构")"
assert_status 200 "按默认规则发布成绩"
python3 - "$BODY_FILE" <<'PY' || fail "默认规则计算异常"
import json, sys
rs = json.load(open(sys.argv[1], encoding="utf-8")).get("results") or []
assert len(rs) == 1, rs
assert rs[0]["points"] == 100, rs[0]
assert int(rs[0]["prizeAmount"]) == 100000, rs[0]
PY
pass "规则优先级（赛事 > 赛季 settings > 内置默认）与计算生效正常"

# 6. 敏感词过滤：准备一条可修改资料的 active 报名
http_call POST /v1/events '{"event":{"season_id":"01920000-0000-7000-8000-00000000dd01","name":"2027 资料敏感词赛","level":"grade_a","venue":"测试馆","fee":0,"material_check_at":"2030-01-01T00:00:00Z"}}'
assert_status 200 "创建资料测试赛事"
MATERIAL_EVENT="$(json_field id)"
http_call POST "/v1/events/${MATERIAL_EVENT}/groups" '{"level":"U11","dance_type":"classical","quota":5}'
assert_status 200 "创建资料测试组别"
MATERIAL_GROUP="$(json_field id)"
http_call POST "/v1/events/${MATERIAL_EVENT}/publish" '{}'
assert_status 200 "发布资料测试赛事"
http_call POST /v1/players '{"player":{"name":"资料选手"},"id_card":"110101201501011254"}'
assert_status 200 "创建资料测试选手"
MATERIAL_PLAYER="$(json_field id)"
http_call POST /v1/registrations "{\"event_id\":\"${MATERIAL_EVENT}\",\"group_id\":\"${MATERIAL_GROUP}\",\"player_id\":\"${MATERIAL_PLAYER}\",\"contact_phone\":\"13800138000\"}"
assert_status 200 "创建资料测试报名"
MATERIAL_REG="$(json_field id)"
http_call POST "/v1/registrations/${MATERIAL_REG}/confirm" '{}'
assert_status 200 "确认资料测试报名"

db_set_setting sensitive_words '["禁词","banned"]'
http_call PUT "/v1/registrations/${MATERIAL_REG}/materials" '{"program_name":"这是禁词节目"}'
assert_status 400 "命中敏感词应拦截"
assert_reason MATERIAL_CONTAINS_SENSITIVE_WORD "命中敏感词应拦截"
python3 - "$BODY_FILE" <<'PY' || fail "敏感词命中提示异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert "敏感词" in (d.get("message") or ""), d
PY
http_call PUT "/v1/registrations/${MATERIAL_REG}/materials" '{"teacher_name":"BANNED 老师"}'
assert_status 400 "英文大小写不敏感命中"
assert_reason MATERIAL_CONTAINS_SENSITIVE_WORD "英文大小写不敏感命中"
http_call PUT "/v1/registrations/${MATERIAL_REG}/materials" '{"work_intro":"包含违禁禁词内容"}'
assert_status 400 "作品说明命中敏感词"
assert_reason MATERIAL_CONTAINS_SENSITIVE_WORD "作品说明命中敏感词"
http_call GET "/v1/registrations/${MATERIAL_REG}/materials"
assert_status 200 "命中后查询资料快照"
python3 - "$BODY_FILE" <<'PY' || fail "命中敏感词不应写入资料"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert not d.get("programName") and not d.get("teacherName") and not d.get("workIntro"), d
PY
http_call PUT "/v1/registrations/${MATERIAL_REG}/materials" '{"program_name":"春闺梦","teacher_name":"王老师"}'
assert_status 200 "未命中敏感词正常保存"

# 容错：空数组 / 非法 JSON / 配置缺失均放行
db_set_setting sensitive_words '[]'
http_call PUT "/v1/registrations/${MATERIAL_REG}/materials" '{"program_name":"禁词节目"}'
assert_status 200 "空数组配置放行"
db_set_setting sensitive_words 'not-json'
http_call PUT "/v1/registrations/${MATERIAL_REG}/materials" '{"program_name":"banned 节目"}'
assert_status 200 "非法 JSON 配置容错放行"
db_del_setting sensitive_words
http_call PUT "/v1/registrations/${MATERIAL_REG}/materials" '{"program_name":"禁词节目二"}'
assert_status 200 "配置缺失放行"
pass "资料文本敏感词过滤与容错正常"

# 7. 公开配置聚合 /v1/config 与缓存头
http_call PUT /v1/contents/announcement '{"value":"{\"text\":\"1 月 20 日抽签公告\"}"}'
assert_status 200 "更新公告内容"
http_call PUT /v1/contents/points_rules_desc '{"value":"{\"text\":\"积分规则说明文案\"}"}'
assert_status 200 "更新积分规则说明"
http_call PUT /v1/contents/event_faq '{"value":"{\"title\":\"赛事 FAQ\"}"}'
assert_status 200 "更新赛事 FAQ"
http_call PUT /v1/contents/official_account '{"value":"{\"title\":\"优舞盟公众号\",\"image_url\":\"/static/content/qr.png\"}"}'
assert_status 200 "更新公众号配置"
db_set_setting sensitive_words '["绝密敏感词"]'
db_set_setting advance_quota '25'

# 免登录请求并抓取响应头
HTTP_STATUS="$(curl -sS -D "$HEADER_FILE" -o "$BODY_FILE" -w '%{http_code}' \
  -H 'Accept: application/protojson' "${BASE}/v1/config")" || fail "公开配置请求失败"
assert_status 200 "公开配置免登录"
python3 - "$BODY_FILE" "$SEASON" <<'PY' || fail "公开配置聚合内容异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("season") == "2027 配置赛季" and d.get("seasonId") == sys.argv[2], d
assert [x["value"] for x in (d.get("levels") or [])] == ["U11", "U13", "U15"], d
assert [x["value"] for x in (d.get("danceStyles") or [])] == ["classical", "folk"], d
assert [x["value"] for x in (d.get("eventLevels") or [])] == ["grade_a", "super", "final"], d
assert d.get("advanceQuota") == 25, d
assert d.get("updatedAt"), d
contents = d.get("contents") or []
assert [c.get("key") for c in contents] == ["points_rules_desc", "event_faq", "official_account", "announcement"], contents
by_key = {c["key"]: c for c in contents}
assert by_key["points_rules_desc"]["summary"] == "积分规则说明文案", by_key
assert by_key["event_faq"]["summary"] == "赛事 FAQ", by_key
assert by_key["official_account"]["summary"] == "优舞盟公众号", by_key
assert by_key["announcement"]["summary"] == "1 月 20 日抽签公告", by_key
assert all(c.get("updatedAt") for c in contents), contents
raw = open(sys.argv[1], encoding="utf-8").read()
assert "绝密敏感词" not in raw and "sensitive_words" not in raw and "banned" not in raw, raw
PY

grep -qi '^cache-control:.*max-age=60' "$HEADER_FILE" || fail "缺少 Cache-Control max-age=60 响应头"
grep -qi '^etag: *"[0-9a-f]\{16,\}"' "$HEADER_FILE" || fail "缺少 ETag 响应头"
grep -qi '^last-modified:' "$HEADER_FILE" || fail "缺少 Last-Modified 响应头"
ETAG1="$(grep -i '^etag:' "$HEADER_FILE" | tr -d '\r' | head -1)"

# 内容更新后 ETag 应变化
http_call PUT /v1/contents/announcement '{"value":"{\"text\":\"更新后的公告\"}"}'
assert_status 200 "再次更新公告"
HTTP_STATUS="$(curl -sS -D "$HEADER_FILE" -o "$BODY_FILE" -w '%{http_code}' \
  -H 'Accept: application/protojson' "${BASE}/v1/config")" || fail "公开配置请求失败"
assert_status 200 "更新后公开配置"
ETAG2="$(grep -i '^etag:' "$HEADER_FILE" | tr -d '\r' | head -1)"
[[ -n "$ETAG2" && "$ETAG1" != "$ETAG2" ]] || fail "内容更新后 ETag 应变化: ${ETAG1} vs ${ETAG2}"
python3 - "$BODY_FILE" <<'PY' || fail "更新后公告摘要异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
by_key = {c["key"]: c for c in (d.get("contents") or [])}
assert by_key["announcement"]["summary"] == "更新后的公告", d
PY
pass "公开配置聚合/摘要/缓存头/不泄露非公开配置正常"

echo "ALL PASS (${pass_count} checks)"
