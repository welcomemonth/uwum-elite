#!/usr/bin/env bash
# 榜单、成绩、积分与奖金（boards / results / result_scores / player_points /
# institution_points / final_qualifications / prizes）业务流程测试脚本
# 覆盖：赛季与赛事规则配置 -> 榜单创建/唯一约束/发布 -> 成绩发布（积分、奖金、
#       评委分总分、导入批次）-> 重复发布冲突与参数校验 -> 榜单积分排名 ->
#       展示名/隐藏（隐藏不占排名且公开榜不展示）-> 成绩纠错与重算 ->
#       直通卡/积分资格自动生成、手动增补与取消 -> 机构年度积分与奖金 ->
#       奖金调整/登记发放 -> 公开榜单/机构榜/选手详情（免登录）-> 鉴权与数据库约束校验。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

HTTP_PORT="${HTTP_PORT:-18093}"
GRPC_PORT="${GRPC_PORT:-19093}"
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

# 1. 启动服务
echo ">>> 构建服务..."
go build -o "$TMP_DIR/server" ./cmd/server
WECHAT_PAY_MOCK=1 "$TMP_DIR/server" -conf "$CONF_DIR" > "$TMP_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 50); do
  if curl -s -o /dev/null "${BASE}/v1/boards"; then
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    fail "服务启动失败"
  fi
  sleep 0.2
done
curl -s -o /dev/null "${BASE}/v1/boards" || fail "服务未就绪"
pass "服务启动成功 (${BASE})"

# 2. 管理员登录
go run ./migrations/seed_sqlite.go "$DB_FILE" >/dev/null
http_call POST /v1/admins/login '{"username":"admin","password":"admin"}' 1
assert_status 200 "管理员登录"
http_call GET /v1/boards "" 0
assert_status 401 "未登录访问榜单"
pass "管理员登录与未登录拦截正常"

# 3. 准备赛季与两个赛事（赛事级积分/奖金规则）
http_call POST /v1/seasons '{"season":{"name":"2027 榜单赛季"}}'
assert_status 200 "创建赛季"
SEASON="$(json_field id)"
http_call POST "/v1/seasons/${SEASON}/activate" '{}'
assert_status 200 "激活赛季"

EVENT1_BODY="$(SEASON_ID="$SEASON" python3 - <<'PY'
import json, os
score = {
    "base_points": {"champion": 100, "runner_up": 80, "third": 60},
    "level_weights": {"grade_a": 1.0, "super": 1.5},
    "size_bands": [{"min_players": 3, "factor": 1.5}, {"min_players": 0, "factor": 1.0}],
}
prize = {
    "grade_a": {"threshold": 3, "high": {"champion": 200000}, "low": {"champion": 100000}},
    "super": {"threshold": 2, "high": {"champion": 300000, "runner_up": 150000}, "low": {"champion": 200000, "runner_up": 100000}},
    "institution": {"top3": 1000000},
}
print(json.dumps({"event": {
    "season_id": os.environ["SEASON_ID"], "name": "2027 甲级赛", "level": "grade_a", "venue": "测试馆",
    "score_rules": json.dumps(score, ensure_ascii=False), "prize_rules": json.dumps(prize, ensure_ascii=False),
}}, ensure_ascii=False))
PY
)"
http_call POST /v1/events "$EVENT1_BODY"
assert_status 200 "创建甲级赛"
EVENT1="$(json_field id)"

EVENT2_BODY="$(SEASON_ID="$SEASON" python3 - <<'PY'
import json, os
score = {
    "base_points": {"champion": 100, "runner_up": 80, "third": 60},
    "level_weights": {"grade_a": 1.0, "super": 1.5},
    "size_bands": [{"min_players": 2, "factor": 1.0}, {"min_players": 0, "factor": 1.0}],
}
prize = {
    "grade_a": {"threshold": 3, "high": {"champion": 200000}, "low": {"champion": 100000}},
    "super": {"threshold": 2, "high": {"champion": 300000, "runner_up": 150000}, "low": {"champion": 200000, "runner_up": 100000}},
    "institution": {"top3": 1000000},
}
print(json.dumps({"event": {
    "season_id": os.environ["SEASON_ID"], "name": "2027 超级赛", "level": "super", "venue": "测试馆",
    "score_rules": json.dumps(score, ensure_ascii=False), "prize_rules": json.dumps(prize, ensure_ascii=False),
}}, ensure_ascii=False))
PY
)"
http_call POST /v1/events "$EVENT2_BODY"
assert_status 200 "创建超级赛"
EVENT2="$(json_field id)"
pass "赛季与赛事准备完成（season=${SEASON}）"

# 4. 创建榜单与校验
http_call POST /v1/boards "{\"season_id\":\"${SEASON}\",\"level\":\"U13\",\"dance_type\":\"classical\"}"
assert_status 200 "创建榜单"
BOARD="$(json_field id)"
python3 - "$BODY_FILE" "$SEASON" <<'PY' || fail "榜单创建响应异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert b.get("seasonId") == sys.argv[2], b
assert b.get("level") == "U13" and b.get("danceType") == "classical", b
assert b.get("status") == "active", b
assert b.get("publishedAt") in (None, ""), b
PY
http_call POST /v1/boards "{\"season_id\":\"${SEASON}\",\"level\":\"U13\",\"dance_type\":\"classical\"}"
assert_status 409 "重复榜单"
assert_reason RANKING_BOARD_ALREADY_EXISTS "重复榜单"
http_call POST /v1/boards "{\"season_id\":\"${SEASON}\",\"level\":\"U99\",\"dance_type\":\"classical\"}"
assert_status 400 "非法组别"
assert_reason INVALID_RANKING_PARAMETER "非法组别"
http_call POST /v1/boards '{"season_id":"01920000-0000-7000-8000-000000000099","level":"U11","dance_type":"classical"}'
assert_status 404 "赛季不存在"
assert_reason SEASON_NOT_FOUND "赛季不存在"
http_call POST /v1/boards "{\"season_id\":\"${SEASON}\",\"level\":\"U11\",\"dance_type\":\"classical\"}"
assert_status 200 "创建未发布榜单二"
BOARD2="$(json_field id)"
http_call GET "/v1/boards?season_id=${SEASON}"
assert_status 200 "榜单列表"
python3 - "$BODY_FILE" <<'PY' || fail "榜单列表异常"
import json, sys
boards = json.load(open(sys.argv[1], encoding="utf-8")).get("boards") or []
assert len(boards) == 2, boards
PY
http_call POST "/v1/boards/${BOARD}/publish" '{}'
assert_status 200 "发布榜单"
python3 - "$BODY_FILE" <<'PY' || fail "发布榜单响应异常"
import json, sys
b = json.load(open(sys.argv[1], encoding="utf-8"))
assert b.get("publishedAt"), b
PY
pass "榜单创建/唯一约束/列表/发布正常"

# 5. 创建选手
http_call POST /v1/players '{"player":{"name":"张三"},"id_card":"110101201501011234"}'
assert_status 200 "创建选手张三"
P1="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"李四"},"id_card":"110101201501011235"}'
assert_status 200 "创建选手李四"
P2="$(json_field id)"
http_call POST /v1/players '{"player":{"name":"王五"},"id_card":"110101201501011236"}'
assert_status 200 "创建选手王五"
P3="$(json_field id)"

# 6. 发布赛事一（甲级赛）成绩
publish_body() {
  local board="$1" p1_award="$2" p2_award="$3" p3_award="$4"
  python3 - "$board" "$P1" "$p1_award" "$P2" "$p2_award" "$P3" "$p3_award" <<'PY'
import json, sys
board, p1, a1, p2, a2, p3, a3 = sys.argv[1:8]
rows = [
    {"player_id": p1, "award": a1, "advanced_to_final": True, "institution_name": "小天鹅",
     "scores": [{"round": "regular", "judge_no": 1, "score": 90},
                {"round": "regular", "judge_no": 2, "score": 95},
                {"round": "final", "judge_no": 1, "score": 96}]},
    {"player_id": p2, "award": a2, "institution_name": "小天鹅"},
    {"player_id": p3, "award": a3, "institution_name": "另一机构"},
]
print(json.dumps({"board_id": board, "import_batch": "batch-1", "rows": rows}, ensure_ascii=False))
PY
}
http_call POST "/v1/events/${EVENT1}/scores" "$(publish_body "$BOARD" champion runner_up third)"
assert_status 200 "发布甲级赛成绩"
python3 - "$BODY_FILE" "$P1" "$P2" "$P3" "$EVENT1" <<'PY' || fail "发布成绩响应异常"
import json, sys
results = json.load(open(sys.argv[1], encoding="utf-8")).get("results") or []
assert len(results) == 3, results
by_p = {r["playerId"]: r for r in results}
p1 = by_p[sys.argv[2]]
assert p1["points"] == 150 and int(p1["prizeAmount"]) == 200000, p1
assert abs(float(p1["regularTotal"]) - 185) < 0.001 and abs(float(p1["finalTotal"]) - 96) < 0.001, p1
assert len(p1.get("scores") or []) == 3, p1
assert p1["status"] == "published" and p1["importBatch"] == "batch-1" and p1["advancedToFinal"] is True, p1
p2 = by_p[sys.argv[3]]
assert p2["points"] == 120 and int(p2["prizeAmount"]) == 0, p2
p3 = by_p[sys.argv[4]]
assert p3["points"] == 90 and p3["eventId"] == sys.argv[5], p3
PY
RESULT_P3_EVENT1="$(python3 - "$BODY_FILE" "$P3" <<'PY'
import json, sys
results = json.load(open(sys.argv[1], encoding="utf-8")).get("results") or []
print(next(r["id"] for r in results if r["playerId"] == sys.argv[2]))
PY
)"
# 重复发布与参数校验
http_call POST "/v1/events/${EVENT1}/scores" "$(publish_body "$BOARD" champion runner_up third)"
assert_status 409 "重复发布成绩"
assert_reason RESULT_ALREADY_PUBLISHED "重复发布成绩"
http_call POST "/v1/events/${EVENT1}/scores" "{\"board_id\":\"${BOARD}\",\"rows\":[]}"
assert_status 400 "空成绩行"
assert_reason INVALID_RANKING_PARAMETER "空成绩行"
http_call POST "/v1/events/${EVENT1}/scores" "{\"board_id\":\"${BOARD}\",\"rows\":[{\"player_id\":\"${P1}\",\"award\":\"winner\"}]}"
assert_status 400 "非法奖项"
assert_reason INVALID_RANKING_PARAMETER "非法奖项"
http_call POST "/v1/events/01920000-0000-7000-8000-000000000099/scores" "{\"board_id\":\"${BOARD}\",\"rows\":[{\"player_id\":\"${P1}\",\"award\":\"champion\"}]}"
assert_status 404 "赛事不存在"
assert_reason EVENT_NOT_FOUND "赛事不存在"
http_call POST "/v1/events/${EVENT1}/scores" "{\"board_id\":\"01920000-0000-7000-8000-000000009999\",\"rows\":[{\"player_id\":\"${P1}\",\"award\":\"champion\"}]}"
assert_status 404 "榜单不存在"
assert_reason RANKING_BOARD_NOT_FOUND "榜单不存在"

http_call GET "/v1/events/${EVENT1}/scores?board_id=${BOARD}"
assert_status 200 "查询赛事成绩"
python3 - "$BODY_FILE" <<'PY' || fail "赛事成绩列表异常"
import json, sys
results = json.load(open(sys.argv[1], encoding="utf-8")).get("results") or []
assert len(results) == 3, results
assert all(r["status"] == "published" for r in results), results
PY
pass "成绩发布与积分/奖金计算正常"

# 7. 榜单积分、展示名与隐藏
http_call GET "/v1/boards/${BOARD}/points"
assert_status 200 "查询榜单积分"
python3 - "$BODY_FILE" "$P1" "$P2" "$P3" "$EVENT1" <<'PY' || fail "榜单积分快照异常"
import json, sys
points = json.load(open(sys.argv[1], encoding="utf-8")).get("points") or []
assert len(points) == 3, points
by_p = {p["playerId"]: p for p in points}
p1 = by_p[sys.argv[2]]
assert p1["rank"] == 1 and p1["totalPoints"] == 150 and p1["playerName"] == "张三", p1
assert p1["playerNo"] and sys.argv[5] in (p1.get("usedEventIds") or ""), p1
assert by_p[sys.argv[4]]["rank"] == 3 and by_p[sys.argv[4]]["totalPoints"] == 90, by_p[sys.argv[4]]
PY
POINT_P1="$(python3 - "$BODY_FILE" "$P1" <<'PY'
import json, sys
points = json.load(open(sys.argv[1], encoding="utf-8")).get("points") or []
print(next(p["id"] for p in points if p["playerId"] == sys.argv[2]))
PY
)"
POINT_P2="$(python3 - "$BODY_FILE" "$P2" <<'PY'
import json, sys
points = json.load(open(sys.argv[1], encoding="utf-8")).get("points") or []
print(next(p["id"] for p in points if p["playerId"] == sys.argv[2]))
PY
)"

http_call PUT "/v1/player-points/${POINT_P2}/visibility" '{"display_name":" 化名李四 ","hidden":true}'
assert_status 200 "设置展示名并隐藏"
python3 - "$BODY_FILE" <<'PY' || fail "隐藏响应异常"
import json, sys
p = json.load(open(sys.argv[1], encoding="utf-8"))
assert p.get("displayName") == "化名李四" and p.get("hidden") is True, p
assert p.get("rank") in (None, 0), p
PY

# 公开榜单（免登录）：隐藏选手不出现；直通榜含 P1
http_call GET "/v1/ranking?level=U13&dance_type=classical&season_id=${SEASON}" "" 0
assert_status 200 "公开榜单（隐藏态）"
python3 - "$BODY_FILE" "$P1" "$P3" <<'PY' || fail "公开榜单响应异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
direct = d.get("direct") or []
ranking = d.get("ranking") or []
assert len(direct) == 1 and direct[0]["playerId"] == sys.argv[2], direct
assert len(ranking) == 2, ranking
assert ranking[0]["playerId"] == sys.argv[2] and ranking[0]["isDirect"] is True and ranking[0]["rank"] == 1, ranking[0]
assert ranking[1]["playerId"] == sys.argv[3] and ranking[1]["rank"] == 2, ranking[1]
PY
http_call GET "/v1/dancers/${POINT_P2}" "" 0
assert_status 404 "隐藏选手详情"
assert_reason PLAYER_POINT_NOT_FOUND "隐藏选手详情"

http_call PUT "/v1/player-points/${POINT_P2}/visibility" '{"hidden":false}'
assert_status 200 "取消隐藏"
python3 - "$BODY_FILE" <<'PY' || fail "取消隐藏响应异常"
import json, sys
p = json.load(open(sys.argv[1], encoding="utf-8"))
assert p.get("hidden") is False and p.get("displayName") == "化名李四" and p.get("rank") == 2, p
PY
pass "榜单积分、展示名/隐藏与公开榜单正常"

# 8. 发布赛事二（超级赛）成绩并重算
http_call POST "/v1/events/${EVENT2}/scores" "{\"board_id\":\"${BOARD}\",\"rows\":[{\"player_id\":\"${P1}\",\"award\":\"champion\",\"institution_name\":\"小天鹅\"},{\"player_id\":\"${P2}\",\"award\":\"runner_up\",\"institution_name\":\"小天鹅\"}]}"
assert_status 200 "发布超级赛成绩"
python3 - "$BODY_FILE" <<'PY' || fail "超级赛成绩响应异常"
import json, sys
results = json.load(open(sys.argv[1], encoding="utf-8")).get("results") or []
assert len(results) == 2, results
by_points = {r["points"]: r for r in results}
assert int(by_points[150]["prizeAmount"]) == 300000, by_points[150]
assert int(by_points[120]["prizeAmount"]) == 150000, by_points[120]
PY
http_call GET "/v1/boards/${BOARD}/points"
assert_status 200 "重算后榜单积分"
python3 - "$BODY_FILE" "$P1" "$P2" "$P3" <<'PY' || fail "重算后榜单积分异常"
import json, sys
points = json.load(open(sys.argv[1], encoding="utf-8")).get("points") or []
by_p = {p["playerId"]: p for p in points}
assert by_p[sys.argv[2]]["totalPoints"] == 300 and by_p[sys.argv[2]]["rank"] == 1, by_p[sys.argv[2]]
assert by_p[sys.argv[3]]["totalPoints"] == 240 and by_p[sys.argv[3]]["rank"] == 2, by_p[sys.argv[3]]
assert by_p[sys.argv[3]]["displayName"] == "化名李四", by_p[sys.argv[3]]
assert by_p[sys.argv[4]]["totalPoints"] == 90 and by_p[sys.argv[4]]["rank"] == 3, by_p[sys.argv[4]]
PY

# 9. 资格管理：自动直通/积分资格、取消、手动增补
http_call GET "/v1/seasons/${SEASON}/qualifications?board_id=${BOARD}"
assert_status 200 "查询资格名单"
P3_QUAL_POINTS="$(python3 - "$BODY_FILE" "$P1" "$P2" "$P3" <<'PY' || fail "自动资格异常"
import json, sys
quals = json.load(open(sys.argv[1], encoding="utf-8")).get("qualifications") or []
valid = [q for q in quals if q["status"] == "valid"]
assert len(valid) == 3, valid
by_p = {q["playerId"]: q for q in valid}
assert by_p[sys.argv[2]]["source"] == "auto_direct", by_p[sys.argv[2]]
assert "直通" in (by_p[sys.argv[2]].get("reason") or ""), by_p[sys.argv[2]]
assert by_p[sys.argv[3]]["source"] == "auto_direct", by_p[sys.argv[3]]
assert "超级赛" in (by_p[sys.argv[3]].get("reason") or ""), by_p[sys.argv[3]]
assert by_p[sys.argv[4]]["source"] == "points", by_p[sys.argv[4]]
print(by_p[sys.argv[4]]["id"])
PY
)"
http_call DELETE "/v1/qualifications/${P3_QUAL_POINTS}" '{}'
assert_status 200 "取消积分资格"
assert_field status canceled "取消后状态"
http_call POST "/v1/seasons/${SEASON}/qualifications" "{\"board_id\":\"${BOARD}\",\"player_id\":\"${P3}\",\"reason\":\" 组委会增补 \"}"
assert_status 200 "手动增补资格"
python3 - "$BODY_FILE" <<'PY' || fail "手动增补响应异常"
import json, sys
q = json.load(open(sys.argv[1], encoding="utf-8"))
assert q.get("source") == "manual" and q.get("status") == "valid" and q.get("reason") == "组委会增补", q
PY
http_call POST "/v1/seasons/${SEASON}/qualifications" "{\"board_id\":\"${BOARD}\",\"player_id\":\"${P3}\",\"reason\":\"重复\"}"
assert_status 409 "重复手动资格"
assert_reason QUALIFICATION_ALREADY_EXISTS "重复手动资格"
http_call POST "/v1/seasons/${SEASON}/qualifications" "{\"board_id\":\"${BOARD}\",\"player_id\":\"${P2}\",\"reason\":\"  \"}"
assert_status 400 "手动资格缺少原因"
assert_reason INVALID_RANKING_PARAMETER "手动资格缺少原因"
pass "直通卡、积分资格与手动增补正常"

# 10. 成绩纠错
http_call PUT "/v1/results/${RESULT_P3_EVENT1}/correct" '{"award":"runner_up","advanced_to_final":true,"remark":" 成绩更正 "}'
assert_status 200 "成绩纠错"
python3 - "$BODY_FILE" <<'PY' || fail "纠错响应异常"
import json, sys
r = json.load(open(sys.argv[1], encoding="utf-8"))
assert r.get("award") == "runner_up" and r.get("points") == 120, r
assert r.get("advancedToFinal") is True and r.get("remark") == "成绩更正", r
assert int(r.get("prizeAmount") or 0) == 0, r
assert r.get("status") == "published", r
PY
http_call PUT "/v1/results/${RESULT_P3_EVENT1}/correct" '{"award":"champion"}'
assert_status 400 "重复纠错已更正记录"
assert_reason INVALID_RESULT_STATUS "重复纠错已更正记录"
http_call PUT "/v1/results/01920000-0000-7000-8000-000000009999/correct" '{"award":"champion"}'
assert_status 404 "纠错成绩不存在"
assert_reason RESULT_NOT_FOUND "纠错成绩不存在"
http_call GET "/v1/boards/${BOARD}/points"
assert_status 200 "纠错后榜单积分"
python3 - "$BODY_FILE" "$P3" <<'PY' || fail "纠错后榜单积分异常"
import json, sys
points = json.load(open(sys.argv[1], encoding="utf-8")).get("points") or []
p3 = next(p for p in points if p["playerId"] == sys.argv[2])
assert p3["totalPoints"] == 120 and p3["rank"] == 3, p3
PY
pass "成绩纠错与重算正常"

# 11. 奖金明细、调整与发放
http_call GET "/v1/prizes?season_id=${SEASON}"
assert_status 200 "查询奖金明细"
python3 - "$BODY_FILE" <<'PY' || fail "奖金明细异常"
import json, sys
prizes = json.load(open(sys.argv[1], encoding="utf-8")).get("prizes") or []
assert len(prizes) == 5, prizes
event_prizes = [p for p in prizes if p.get("eventId")]
inst_prizes = [p for p in prizes if p.get("institutionName")]
assert len(event_prizes) == 3 and len(inst_prizes) == 2, prizes
assert sum(1 for p in event_prizes if p["status"] == "pending") == 3
assert all(int(p["amount"]) == 1000000 and p["status"] == "pending" for p in inst_prizes), inst_prizes
PY
PRIZE_E1_P1="$(python3 - "$BODY_FILE" "$EVENT1" "$P1" <<'PY'
import json, sys
prizes = json.load(open(sys.argv[1], encoding="utf-8")).get("prizes") or []
print(next(p["id"] for p in prizes if p.get("eventId") == sys.argv[2] and p.get("playerId") == sys.argv[3]))
PY
)"
PRIZE_E2_P2="$(python3 - "$BODY_FILE" "$EVENT2" "$P2" <<'PY'
import json, sys
prizes = json.load(open(sys.argv[1], encoding="utf-8")).get("prizes") or []
print(next(p["id"] for p in prizes if p.get("eventId") == sys.argv[2] and p.get("playerId") == sys.argv[3]))
PY
)"
http_call PUT "/v1/prizes/${PRIZE_E2_P2}" '{"amount":160000,"note":"人工调整"}'
assert_status 200 "调整奖金金额"
python3 - "$BODY_FILE" <<'PY' || fail "调整奖金响应异常"
import json, sys
p = json.load(open(sys.argv[1], encoding="utf-8"))
assert int(p["amount"]) == 160000 and p.get("granteeNote") == "人工调整" and p["status"] == "pending", p
PY
http_call PUT "/v1/prizes/${PRIZE_E2_P2}" '{"amount":-1}'
assert_status 400 "非法奖金金额"
assert_reason INVALID_RANKING_PARAMETER "非法奖金金额"
http_call POST "/v1/prizes/${PRIZE_E1_P1}/grant" '{"note":"现场发放"}'
assert_status 200 "登记发放"
python3 - "$BODY_FILE" <<'PY' || fail "登记发放响应异常"
import json, sys
p = json.load(open(sys.argv[1], encoding="utf-8"))
assert p["status"] == "granted" and p.get("grantedAt") and p.get("granteeNote") == "现场发放", p
PY
http_call POST "/v1/prizes/${PRIZE_E1_P1}/grant" '{"note":"重复"}'
assert_status 400 "重复发放"
assert_reason INVALID_PRIZE_STATUS "重复发放"
http_call PUT "/v1/prizes/${PRIZE_E1_P1}" '{"amount":100}'
assert_status 400 "调整已发放奖金"
assert_reason INVALID_PRIZE_STATUS "调整已发放奖金"
http_call GET "/v1/prizes?season_id=${SEASON}&status=granted"
assert_status 200 "按状态筛选奖金"
python3 - "$BODY_FILE" <<'PY' || fail "按状态筛选异常"
import json, sys
prizes = json.load(open(sys.argv[1], encoding="utf-8")).get("prizes") or []
assert len(prizes) == 1 and prizes[0]["status"] == "granted", prizes
PY
pass "奖金明细、调整与登记发放正常"

# 12. 机构年度榜（后台 + 公开）
http_call GET "/v1/seasons/${SEASON}/institution-ranking"
assert_status 200 "后台机构年度榜"
python3 - "$BODY_FILE" <<'PY' || fail "后台机构榜异常"
import json, sys
rows = json.load(open(sys.argv[1], encoding="utf-8")).get("institutions") or []
assert len(rows) == 2, rows
assert rows[0]["institutionName"] == "小天鹅" and rows[0]["totalPoints"] == 540 and rows[0]["playerCount"] == 2 and rows[0]["rank"] == 1, rows[0]
assert rows[1]["institutionName"] == "另一机构" and rows[1]["totalPoints"] == 120 and rows[1]["playerCount"] == 1 and rows[1]["rank"] == 2, rows[1]
PY
http_call GET "/v1/institution/ranking?season_id=${SEASON}" "" 0
assert_status 200 "公开机构年度榜（免登录）"
python3 - "$BODY_FILE" <<'PY' || fail "公开机构榜异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
rows = d.get("institutions") or []
assert len(rows) == 2 and rows[0]["name"] == "小天鹅" and rows[0]["totalPoints"] == 540, rows
assert rows[0]["honor"] == "elite_3" and rows[1]["honor"] == "elite_3", rows
assert d.get("updatedAt"), d
PY
pass "机构年度积分与公开机构榜正常"

# 13. 公开榜单与选手积分详情
http_call GET "/v1/ranking?level=U13&dance_type=classical&season_id=${SEASON}" "" 0
assert_status 200 "公开榜单（完整）"
python3 - "$BODY_FILE" "$P1" "$P2" "$P3" <<'PY' || fail "公开榜单异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("boardId"), d
ranking = d.get("ranking") or []
assert len(ranking) == 3, ranking
by_p = {r["playerId"]: r for r in ranking}
assert by_p[sys.argv[2]]["rank"] == 1 and by_p[sys.argv[2]]["totalPoints"] == 300 and by_p[sys.argv[2]]["isDirect"] is True, by_p[sys.argv[2]]
assert by_p[sys.argv[3]]["rank"] == 2 and by_p[sys.argv[3]]["totalPoints"] == 240 and by_p[sys.argv[3]]["name"] == "化名李四", by_p[sys.argv[3]]
assert by_p[sys.argv[4]]["rank"] == 3 and by_p[sys.argv[4]]["totalPoints"] == 120 and by_p[sys.argv[4]]["isDirect"] is False, by_p[sys.argv[4]]
PY
http_call GET "/v1/dancers/${POINT_P1}" "" 0
assert_status 200 "选手积分详情（免登录）"
python3 - "$BODY_FILE" "$P1" <<'PY' || fail "选手积分详情异常"
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("playerId") == sys.argv[2] and d.get("name") == "张三", d
assert (d.get("board") or {}).get("level") == "U13", d
assert d.get("rank") == 1 and d.get("totalPoints") == 300, d
assert len(d.get("countedEvents") or []) == 2 and len(d.get("history") or []) == 2, d
assert "冠军" in (d.get("honors") or []), d
qual = d.get("qualification") or {}
assert qual.get("type") == "direct" and "直通" in (qual.get("source") or ""), qual
PY
http_call GET "/v1/ranking?level=U11&dance_type=classical&season_id=${SEASON}" "" 0
assert_status 400 "未发布榜单公开访问"
assert_reason RANKING_BOARD_NOT_PUBLISHED "未发布榜单公开访问"
http_call GET "/v1/ranking?level=U15&dance_type=classical&season_id=${SEASON}" "" 0
assert_status 404 "公开榜单不存在"
assert_reason RANKING_BOARD_NOT_FOUND "公开榜单不存在"
http_call GET "/v1/ranking?level=U99&dance_type=classical&season_id=${SEASON}" "" 0
assert_status 400 "公开榜单非法参数"
assert_reason INVALID_RANKING_PARAMETER "公开榜单非法参数"
pass "公开榜单与选手积分详情正常"

# 14. 数据库结构、索引与落库校验
python3 - "$DB_FILE" "$SEASON" "$BOARD" "$BOARD2" "$EVENT1" "$EVENT2" "$P1" "$P2" "$P3" "$RESULT_P3_EVENT1" <<'PY' || fail "数据库结构与数据校验失败"
import json, sqlite3, sys
(db, season, board, board2, event1, event2, p1, p2, p3, old_result_id) = sys.argv[1:11]
con = sqlite3.connect(db)
tables = {r[0] for r in con.execute("select name from sqlite_master where type='table'")}
for t in ("boards", "results", "result_scores", "player_points", "institution_points", "final_qualifications", "prizes"):
    assert t in tables, (t, tables)

# 索引与唯一约束
idx = {r[0]: (r[1] or "") for r in con.execute("select name, sql from sqlite_master where type='index'")}
for name in ("uq_boards_season_level_dance", "uq_results_published", "uq_result_scores_result_round_judge",
             "uq_player_points_season_board_player", "uq_institution_points_season_name",
             "uq_final_qualifications_valid", "idx_results_board_player", "idx_results_event",
             "idx_results_player", "idx_player_points_board_total", "idx_institution_points_season_total",
             "idx_prizes_season_status", "idx_prizes_event"):
    assert name in idx, (name, idx.keys())
for name in ("uq_boards_season_level_dance", "uq_results_published", "uq_result_scores_result_round_judge",
             "uq_player_points_season_board_player", "uq_institution_points_season_name", "uq_final_qualifications_valid"):
    assert "UNIQUE" in idx[name].upper(), (name, idx[name])
assert "published" in idx["uq_results_published"].lower(), idx["uq_results_published"]
assert "valid" in idx["uq_final_qualifications_valid"].lower(), idx["uq_final_qualifications_valid"]

# result_scores 只追加：无 updated_at
score_cols = [c[1] for c in con.execute('pragma table_info("result_scores")')]
assert "created_at" in score_cols and "updated_at" not in score_cols, score_cols

# 榜单
boards = {r[0]: r for r in con.execute("select id, season_id, level, dance_type, status, published_at from boards")}
assert boards[board][1] == season and boards[board][2] == "U13" and boards[board][3] == "classical" and boards[board][4] == "active", boards[board]
assert boards[board][5] is not None and boards[board2][5] is None, boards

# 成绩与评委分
results = con.execute("select id, event_id, board_id, player_id, award, regular_total, final_total, points, prize_amount, status from results order by event_id").fetchall()
assert len(results) == 6, results
old = next(r for r in results if r[0] == old_result_id)
assert old[9] == "corrected" and old[4] == "third", old
e1_p1 = next(r for r in results if r[1] == event1 and r[3] == p1 and r[9] == "published")
assert e1_p1[4] == "champion" and e1_p1[7] == 150 and e1_p1[8] == 200000, e1_p1
assert abs(e1_p1[5] - 185) < 0.001 and abs(e1_p1[6] - 96) < 0.001, e1_p1
e1_p3_new = [r for r in results if r[1] == event1 and r[3] == p3 and r[9] == "published"]
assert len(e1_p3_new) == 1 and e1_p3_new[0][4] == "runner_up" and e1_p3_new[0][7] == 120, e1_p3_new
assert con.execute("select count(*) from result_scores").fetchone()[0] == 3

# 选手积分快照
points = {r[0]: r for r in con.execute("select player_id, total_points, used_event_ids, rank, display_name, hidden from player_points")}
assert len(points) == 3, points
assert points[p1][1] == 300 and points[p1][3] == 1 and len(json.loads(points[p1][2])) == 2 and points[p1][5] == 0, points[p1]
assert points[p2][1] == 240 and points[p2][3] == 2 and points[p2][4] == "化名李四" and points[p2][5] == 0, points[p2]
assert points[p3][1] == 120 and points[p3][3] == 3 and len(json.loads(points[p3][2])) == 1, points[p3]

# 机构积分
inst = con.execute("select institution_name, total_points, player_count, rank from institution_points order by rank").fetchall()
assert inst == [("小天鹅", 540, 2, 1), ("另一机构", 120, 1, 2)], inst

# 资格名单
quals = con.execute("select player_id, source, status, reason from final_qualifications where board_id = ?", (board,)).fetchall()
valid = {r[0]: r for r in quals if r[2] == "valid"}
assert len(valid) == 3, quals
assert valid[p1][1] == "auto_direct" and valid[p2][1] == "auto_direct" and valid[p3][1] == "manual", valid
assert "超级赛" in (valid[p2][3] or ""), valid[p2]
assert valid[p3][3] == "组委会增补", valid[p3]
assert sum(1 for r in quals if r[2] == "canceled") == 1, quals

# 奖金
prizes = con.execute("select event_id, board_id, player_id, institution_name, award, amount, status, granted_at, grantee_note from prizes").fetchall()
assert len(prizes) == 5, prizes
granted = [p for p in prizes if p[6] == "granted"]
assert len(granted) == 1 and granted[0][0] == event1 and granted[0][2] == p1 and granted[0][5] == 200000 and granted[0][7] is not None, granted
pending_event2 = [p for p in prizes if p[0] == event2 and p[6] == "pending"]
assert len(pending_event2) == 2, pending_event2
amounts = sorted(int(p[5]) for p in pending_event2)
assert amounts == [160000, 300000], pending_event2
assert any(p[2] == p2 and p[5] == 160000 and p[8] == "人工调整" for p in pending_event2), pending_event2
inst_prizes = [p for p in prizes if p[0] is None and p[3] is not None]
assert len(inst_prizes) == 2 and all(p[5] == 1000000 and p[6] == "pending" for p in inst_prizes), inst_prizes
# prizes 二选一 CHECK 约束存在
prize_sql = con.execute("select sql from sqlite_master where type='table' and name='prizes'").fetchone()[0]
assert "CHECK" in prize_sql.upper(), prize_sql
PY
pass "数据库表结构、索引、约束与落库数据校验通过"

echo ""
echo "全部测试通过（共 ${pass_count} 项）"
