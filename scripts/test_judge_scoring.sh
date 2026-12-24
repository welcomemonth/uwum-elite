#!/usr/bin/env bash
# 评委评分（judge_scoring_links / judge_devices / judge_scores）黑盒测试脚本
# 覆盖：按赛事生成唯一评分链接 -> H5 免登录进入/设备席位 -> 抽签未完成不可打分 ->
#       自动抽签后按 A 组顺序打分 -> 评分校验/幂等/进度偏差等待同步 ->
#       后台评分矩阵与 Excel 导出 -> 停用/重新生成 token -> 时间窗口/鉴权/数据库校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18092}"
GRPC_PORT="${GRPC_PORT:-19092}"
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
app:
  env: dev
wechat_pay:
  mock: true
data:
  database:
    driver: sqlite3
    source: "file:${DB_FILE}?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
    debug: false
    auto_migrate: true
scheduler:
  status_tick_seconds: 3600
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

py_body() {
  python3 - "$BODY_FILE" "$@" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    data = json.load(f)
expr = sys.argv[2]
print(eval(expr, {"d": data}))
PY
}

# ---- 计算东八区比赛日 ----
TODAY="$(python3 - <<'PY'
import datetime
now = datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(hours=8)
print(now.strftime("%Y-%m-%d"))
PY
)"
YESTERDAY="$(python3 - "$TODAY" <<'PY'
import datetime, sys
d = datetime.date.fromisoformat(sys.argv[1]) - datetime.timedelta(days=1)
print(d.isoformat())
PY
)"
TOMORROW="$(python3 - "$TODAY" <<'PY'
import datetime, sys
d = datetime.date.fromisoformat(sys.argv[1]) + datetime.timedelta(days=1)
print(d.isoformat())
PY
)"
EVENT_DATE="${TODAY}T12:00:00+08:00"

# 1. 启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
"$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 80); do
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

# 2. 管理员登录
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/judge-scoring-links "" 0
assert_status 401 "未登录访问评分链接应 401"
pass "管理员登录与鉴权正常"

# 3. 基础数据：赛事 + 组别 + 3 名选手 + 报名 + 抽签（暂不抽）
SEASON_ID="01920000-0000-7000-8000-000000002200"
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"2026 评委评分测试赛\",\"level\":\"grade_a\",\"venue\":\"测试馆\",\"event_date\":\"${EVENT_DATE}\"}}"
assert_status 200 "创建赛事"
EVENT_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/groups" '{"level":"U11","dance_type":"classical","quota":10}'
assert_status 200 "创建组别"
GROUP_ID="$(json_field id)"
http_call POST "/v1/events/${EVENT_ID}/publish" '{}'
assert_status 200 "发布赛事"

http_call POST /v1/players '{"player":{"name":"选手甲"},"id_card":"110101201501015001"}'
assert_status 200 "创建选手甲"
P1="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"选手乙"},"id_card":"110101201501015002"}'
assert_status 200 "创建选手乙"
P2="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"选手丙"},"id_card":"110101201501015003"}'
assert_status 200 "创建选手丙"
P3="$(json_field id)"

for idx in 1 2 3; do
  pid_var="P${idx}"
  player="${!pid_var}"
  http_call POST /v1/registrations "{\"event_id\":\"${EVENT_ID}\",\"group_id\":\"${GROUP_ID}\",\"player_id\":\"${player}\",\"contact_phone\":\"1380000000${idx}\"}"
  assert_status 200 "创建报名 ${idx}"
  reg="$(json_field id)"
  http_call POST "/v1/registrations/${reg}/confirm" '{}'
  assert_status 200 "确认报名 ${idx}"
done

http_call POST /v1/lottery-sessions "{\"source\":\"event\",\"event_id\":\"${EVENT_ID}\",\"groups\":[{\"genre\":\"classical\",\"age_group\":\"U11\",\"letter\":\"A\",\"size\":2},{\"genre\":\"classical\",\"age_group\":\"U11\",\"letter\":\"B\",\"size\":1}]}"
assert_status 200 "创建抽签会话"
LOTTERY_ID="$(json_field id)"
pass "基础数据准备完成（赛事 ${EVENT_ID}，抽签 ${LOTTERY_ID}）"

# 4. 后台生成唯一评委评分链接（幂等）
http_call POST /v1/judge-scoring-links "{\"event_id\":\"${EVENT_ID}\"}"
assert_status 200 "生成评委评分链接"
LINK_ID="$(json_field id)"
PUBLIC_LINK_ID="$(json_field linkId)"
TOKEN="$(json_field token)"
assert_field status active "链接状态"
assert_field h5Path "/judge/${TOKEN}" "H5 路径"
[[ "$LINK_ID" != "" && "$PUBLIC_LINK_ID" != "" ]] || fail "链接 ID 不应为空"
http_call POST /v1/judge-scoring-links "{\"event_id\":\"${EVENT_ID}\"}"
assert_status 200 "重复生成评分链接"
assert_field id "$LINK_ID" "重复生成应幂等返回同一链接"
assert_field token "$TOKEN" "重复生成 token 不变"
http_call GET "/v1/judge-scoring-links?event_id=${EVENT_ID}"
assert_status 200 "评分链接列表"
COUNT="$(py_body 'len(d.get("judgeScoringLinks", []))')"
[[ "$COUNT" == "1" ]] || fail "链接列表应返回 1 条，实际 ${COUNT}"
pass "评分链接生成/幂等/列表正常（token=${TOKEN}）"

# 5. H5 元信息与设备席位（免登录）
http_call GET "/h5/judge/${TOKEN}" "" 0
assert_status 200 "H5 元信息"
assert_field status open "比赛日当天状态"
assert_field eventName "2026 评委评分测试赛" "H5 赛事名"
assert_field maxDevices 3 "最大设备数"

for idx in 1 2 3; do
  http_call POST "/h5/judge/${TOKEN}/register" "{\"device_id\":\"dev-${idx}\"}" 0
  assert_status 200 "注册设备 dev-${idx}"
  assert_field judgeNo "$idx" "设备 dev-${idx} 席位"
done
http_call POST "/h5/judge/${TOKEN}/register" '{"device_id":"dev-4"}' 0
assert_status 409 "第 4 台设备"
assert_reason JUDGE_DEVICE_LIMIT_REACHED "第 4 台设备上限"
http_call POST "/h5/judge/${TOKEN}/register" '{"device_id":"dev-2"}' 0
assert_status 200 "同设备复用席位"
assert_field judgeNo 2 "dev-2 复用席位 2"
pass "H5 免登录元信息与 3 设备席位限制正常"

# 6. 进入评分组合：抽签未完成可以进入但不能打分
for idx in 1 2 3; do
  http_call POST "/h5/judge/${TOKEN}/enter" "{\"device_id\":\"dev-${idx}\",\"level\":\"U11\",\"dance_type\":\"classical\",\"round\":\"regular\"}" 0
  assert_status 200 "设备 dev-${idx} 进入评分组合"
  assert_field inScope true "进入组合 inScope"
  assert_field lotteryReady false "抽签未完成 lotteryReady"
  assert_field waitingReason lottery_not_ready "抽签未完成等待原因"
  assert_field canScore false "抽签未完成不可打分"
done
http_call POST "/h5/judge/${TOKEN}/scores" "{\"device_id\":\"dev-1\",\"player_id\":\"${P1}\",\"score\":85.0}" 0
assert_status 400 "抽签未完成提交评分"
assert_reason JUDGE_LOTTERY_NOT_READY "抽签未完成提交评分"
pass "抽签未完成可进入但不可打分"

# 7. 自动抽签后按 A 组顺序开始评分
http_call POST "/v1/lottery-sessions/${LOTTERY_ID}/auto-draw" '{}'
assert_status 200 "自动抽签"
ORDER_IDS="$(python3 - "$BODY_FILE" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
entries = sorted(d.get("entries", []), key=lambda e: (e.get("groupLetter") or "", e.get("slotNo") or 0))
print(",".join(e["playerId"] for e in entries))
PY
)"
IFS=',' read -r O1 O2 O3 <<< "$ORDER_IDS"
[[ -n "${O1:-}" && -n "${O2:-}" && -n "${O3:-}" ]] || fail "出场顺序解析失败: ${ORDER_IDS}"

http_call GET "/h5/judge/${TOKEN}/state?device_id=dev-1" "" 0
assert_status 200 "刷新 H5 状态"
assert_field lotteryReady true "抽签完成 lotteryReady"
assert_field canScore true "抽签完成可打分"
assert_field currentIndex 1 "初始当前序号"
assert_field total 3 "总人数"
FIRST_ID="$(py_body 'd["current"]["playerId"]')"
[[ "$FIRST_ID" == "$O1" ]] || fail "首位应为 A 组第 1 位: 期望 ${O1}，实际 ${FIRST_ID}"
FIRST_NAME="$(py_body 'd["current"]["name"]')"
pass "抽签完成后按 A 组顺序展示选手（第 1 位：${FIRST_NAME}）"

# 8. 评分校验
http_call POST "/h5/judge/${TOKEN}/scores" "{\"device_id\":\"dev-1\",\"player_id\":\"${O1}\",\"score\":0}" 0
assert_status 400 "0 分应拒绝"
assert_reason INVALID_JUDGE_PARAMETER "0 分参数错误"
http_call POST "/h5/judge/${TOKEN}/scores" "{\"device_id\":\"dev-1\",\"player_id\":\"${O1}\",\"score\":100.1}" 0
assert_status 400 "超过 100 分应拒绝"
assert_reason INVALID_JUDGE_PARAMETER "超过 100 分参数错误"
http_call POST "/h5/judge/${TOKEN}/scores" "{\"device_id\":\"dev-1\",\"player_id\":\"${O1}\",\"score\":82.35}" 0
assert_status 400 "两位小数应拒绝"
assert_reason INVALID_JUDGE_PARAMETER "两位小数参数错误"
pass "评分范围 1.0-100.0 与一位小数校验正常"

# 9. 三位评委提交与进度偏差等待同步
# dev-1 提交第 1 位 -> 前进到第 2 位
http_call POST "/h5/judge/${TOKEN}/scores" "{\"device_id\":\"dev-1\",\"player_id\":\"${O1}\",\"score\":82.3}" 0
assert_status 200 "dev-1 提交第 1 位"
assert_field currentIndex 2 "dev-1 进入第 2 位"
assert_field pending false "dev-1 不等待"
# dev-2 提交第 1 位 -> 前进到第 2 位
http_call POST "/h5/judge/${TOKEN}/scores" "{\"device_id\":\"dev-2\",\"player_id\":\"${O1}\",\"score\":88.8}" 0
assert_status 200 "dev-2 提交第 1 位"
assert_field currentIndex 2 "dev-2 进入第 2 位"
# dev-2 提交第 2 位 -> dev-3 还在第 1 位，最多领先 1 位，dev-2 进入等待
http_call POST "/h5/judge/${TOKEN}/scores" "{\"device_id\":\"dev-2\",\"player_id\":\"${O2}\",\"score\":90.0}" 0
assert_status 200 "dev-2 提交第 2 位"
assert_field currentIndex 2 "dev-2 被拦在第 2 位"
assert_field pending true "dev-2 等待同步"
assert_field waitingReason waiting_sync "dev-2 等待原因"
# dev-3 提交第 1 位 -> 追上后 dev-2 自动前进到第 3 位
http_call POST "/h5/judge/${TOKEN}/scores" "{\"device_id\":\"dev-3\",\"player_id\":\"${O1}\",\"score\":79.5}" 0
assert_status 200 "dev-3 提交第 1 位"
assert_field currentIndex 2 "dev-3 进入第 2 位"
http_call GET "/h5/judge/${TOKEN}/state?device_id=dev-2" "" 0
assert_status 200 "dev-2 轮询状态"
assert_field currentIndex 3 "dev-2 追上后自动进入第 3 位"
assert_field pending false "dev-2 解除等待"
pass "最大领先 1 位约束与等待同步解锁正常"

# 10. 幂等/重复提交/错误选手
http_call POST "/h5/judge/${TOKEN}/scores" "{\"device_id\":\"dev-1\",\"player_id\":\"${O1}\",\"score\":82.3}" 0
assert_status 200 "同设备同分数重复提交应幂等"
assert_field currentIndex 2 "幂等提交不改变进度"
http_call POST "/h5/judge/${TOKEN}/scores" "{\"device_id\":\"dev-1\",\"player_id\":\"${O1}\",\"score\":83.0}" 0
assert_status 409 "不同分数重复提交应拒绝"
assert_reason JUDGE_SCORE_ALREADY_SUBMITTED "重复评分错误"
http_call POST "/h5/judge/${TOKEN}/scores" "{\"device_id\":\"dev-1\",\"player_id\":\"${O3}\",\"score\":80.0}" 0
assert_status 409 "提交非当前选手应冲突"
assert_reason JUDGE_STATE_CONFLICT "选手冲突错误"
pass "评分幂等与冲突校验正常"

# 11. 后台评分矩阵与 Excel 导出
http_call GET "/v1/judge-scoring-links/${LINK_ID}/scores?level=U11&dance_type=classical&round=regular"
assert_status 200 "后台评分矩阵"
python3 - "$BODY_FILE" "$O1" "$O2" "$O3" <<'PY' || fail "评分矩阵内容异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
o1, o2, o3 = sys.argv[2:5]
assert d.get("lotteryReady") is True, d
rows = d.get("rows", [])
assert len(rows) == 3, rows
assert [r["playerId"] for r in rows] == [o1, o2, o3], [r["playerId"] for r in rows]
first = rows[0]
assert len(first["scores"]) == 3, first["scores"]
assert abs(first["totalScore"] - (82.3 + 88.8 + 79.5)) < 1e-6, first["totalScore"]
assert len(d.get("devices", [])) == 3, d.get("devices")
PY
EXPORT_FILE="$TMP_DIR/scores.xlsx"
EXPORT_STATUS="$(curl -sS -o "$EXPORT_FILE" -w '%{http_code}' -b "$JAR" "${BASE}/v1/judge-scoring-links/${LINK_ID}/scores/export?level=U11&dance_type=classical&round=regular")" || fail "导出请求失败"
[[ "$EXPORT_STATUS" == "200" ]] || fail "导出 Excel 期望 200，实际 ${EXPORT_STATUS}"
[[ -s "$EXPORT_FILE" ]] || fail "导出的 xlsx 为空"
python3 - "$EXPORT_FILE" <<'PY' || fail "导出文件不是合法 xlsx"
import sys, zipfile
assert zipfile.is_zipfile(sys.argv[1])
PY
pass "后台评分矩阵与 Excel 导出正常"

# 12. 停用 / 启用 / 重新生成 token
http_call POST "/v1/public-links/${PUBLIC_LINK_ID}/disable" '{}'
assert_status 200 "停用评分链接"
http_call GET "/h5/judge/${TOKEN}" "" 0
assert_status 200 "停用后读取元信息"
assert_field status disabled "停用后 H5 状态"
http_call POST "/h5/judge/${TOKEN}/register" '{"device_id":"dev-1"}' 0
assert_status 400 "停用后注册设备"
assert_reason JUDGE_LINK_DISABLED "停用后注册错误"
http_call POST "/v1/public-links/${PUBLIC_LINK_ID}/enable" '{}'
assert_status 200 "启用评分链接"
http_call POST "/v1/public-links/${PUBLIC_LINK_ID}/regenerate-token" '{}'
assert_status 200 "重新生成 token"
NEW_TOKEN="$(json_field token)"
[[ "$NEW_TOKEN" != "$TOKEN" && -n "$NEW_TOKEN" ]] || fail "新 token 异常: ${NEW_TOKEN}"
http_call GET "/h5/judge/${TOKEN}" "" 0
assert_status 404 "旧 token 应失效"
assert_reason JUDGE_SCORING_LINK_NOT_FOUND "旧 token 错误"
http_call GET "/h5/judge/${NEW_TOKEN}" "" 0
assert_status 200 "新 token 可访问"
pass "停用/启用/重新生成 token 正常"

# 13. 时间窗口：未到比赛日 / 已结束
http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"明日赛事\",\"level\":\"grade_a\",\"event_date\":\"${TOMORROW}T12:00:00+08:00\"}}"
assert_status 200 "创建明日赛事"
FUTURE_EVENT="$(json_field id)"
http_call POST /v1/judge-scoring-links "{\"event_id\":\"${FUTURE_EVENT}\"}"
assert_status 200 "为明日赛事生成评分链接"
FUTURE_TOKEN="$(json_field token)"
http_call GET "/h5/judge/${FUTURE_TOKEN}" "" 0
assert_status 200 "明日赛事元信息"
assert_field status not_started "未到比赛日状态"
http_call POST "/h5/judge/${FUTURE_TOKEN}/register" '{"device_id":"dev-x"}' 0
assert_status 400 "未到比赛日注册"
assert_reason JUDGE_NOT_STARTED "未开始错误"

http_call POST /v1/events "{\"event\":{\"season_id\":\"${SEASON_ID}\",\"name\":\"昨日赛事\",\"level\":\"grade_a\",\"event_date\":\"${YESTERDAY}T12:00:00+08:00\"}}"
assert_status 200 "创建昨日赛事"
PAST_EVENT="$(json_field id)"
http_call POST /v1/judge-scoring-links "{\"event_id\":\"${PAST_EVENT}\"}"
assert_status 200 "为昨日赛事生成评分链接"
PAST_TOKEN="$(json_field token)"
http_call GET "/h5/judge/${PAST_TOKEN}" "" 0
assert_status 200 "昨日赛事元信息"
assert_field status ended "已结束状态"
http_call POST "/h5/judge/${PAST_TOKEN}/register" '{"device_id":"dev-x"}' 0
assert_status 400 "已结束注册"
assert_reason JUDGE_ENDED "已结束错误"
pass "比赛日 00:00 ~ 次日 00:00 时间窗口正常"

# 14. 数据库落库校验
python3 - "$DB_FILE" "$EVENT_ID" <<'PY' || fail "数据库落库校验失败"
import sqlite3, sys
con = sqlite3.connect(sys.argv[1])
event_id = sys.argv[2]
links = con.execute("select count(*) from judge_scoring_links where event_id=?", (event_id,)).fetchone()[0]
assert links == 1, links
plinks = con.execute("select kind, auth_policy, status from public_links where id=(select link_id from judge_scoring_links where event_id=?)", (event_id,)).fetchone()
assert plinks == ("judge_score", "none", "active"), plinks
scores = con.execute("select round, level, dance_type, judge_no, score from judge_scores where event_id=? order by judge_no, score", (event_id,)).fetchall()
assert len(scores) == 4, scores
assert all(r[0] == "regular" and r[1] == "U11" and r[2] == "classical" for r in scores)
devices = con.execute("select slot_no from judge_devices where event_id=? order by slot_no", (event_id,)).fetchall()
assert [r[0] for r in devices] == [1, 2, 3], devices
PY
pass "数据库落库表与约束校验正常"

echo "ALL PASS (${pass_count} checks)"
