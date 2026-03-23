#!/usr/bin/env bash
# 对指定环境触发 api-service tools 发现，并轮询 envhub 观察 tools/status。
# 用法:
#   API_SERVICE_BASE=https://compass.llm.test.shopee.io/aenv-api-service \
#   ENVHUB_BASE=https://compass.llm.test.shopee.io/aenv-envhub \
#   ./tools_discovery_probe.sh desc-test-env 1.0.0
set -euo pipefail

API="${API_SERVICE_BASE:-https://compass.llm.test.shopee.io/aenv-api-service}"
HUB="${ENVHUB_BASE:-https://compass.llm.test.shopee.io/aenv-envhub}"
NAME="${1:-desc-test-env}"
VER="${2:-1.0.0}"
POLLS="${POLLS:-8}"
SLEEP_SEC="${SLEEP_SEC:-15}"

py_summary() {
  python3 -c '
import sys, json
d = json.load(sys.stdin)
data = d.get("data") or {}
tools = data.get("tools")
st = data.get("status")
tc = "none" if tools is None else str(len(tools)) + " items"
if tools and isinstance(tools, list) and len(tools) > 0:
    names = [t.get("name") for t in tools[:12]]
    print("status=", st, " tools=", tc, " sample=", names)
else:
    print("status=", st, " tools=", tc)
'
}

echo "=== api-service health ==="
curl -sS -m 15 "$API/health" && echo ""

echo "=== envhub GET env (before) ==="
curl -sS -m 25 "$HUB/env/$NAME/$VER" | py_summary

echo "=== POST $API/env/$NAME/$VER/tools ==="
curl -sS -m 40 -X POST "$API/env/$NAME/$VER/tools" -H "Content-Type: application/json" -d '{}' && echo ""

echo "=== poll envhub (${POLLS}x every ${SLEEP_SEC}s) ==="
for i in $(seq 1 "$POLLS"); do
  echo "--- poll $i ---"
  curl -sS -m 25 "$HUB/env/$NAME/$VER" | py_summary
  curl -sS -m 15 "$HUB/env/$NAME/$VER/status" && echo ""
  if [ "$i" -lt "$POLLS" ]; then sleep "$SLEEP_SEC"; fi
done

echo "=== done ==="
echo "说明: status 数值 2=Creating, 6=Ready（与 envhub 枚举一致）。若出现 Creating→Ready 但 tools 仍为空，"
echo "      除查日志外，请确认 api-service 已包含「无 sandbox_template 时默认 base 内置工具」修复。"
echo "若 tools 仍为空: 查 api-service 日志 tools discovery | failed to update envhub | list tools"
echo "若 failed to update envhub status=403: envhub 在 Released 下拒绝 PUT（需 Released 仅 tools/status 白名单）"
echo "若 resource version mismatch: 并发 PUT，搜 envhub 日志 resource version"
