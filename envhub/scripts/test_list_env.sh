#!/bin/bash
# 测试 GET /env 接口（最新版本 + versions 列表）
# 使用前请启动 envhub: ./envhub 或 go run main.go

set -e
BASE_URL="${ENVHUB_BASE_URL:-http://127.0.0.1:8080}"
NAME="list-test-$(date +%s)"

echo "=== 测试 GET /env 接口 ==="
echo "Base URL: $BASE_URL"
echo ""

# 检查 envhub 是否可用
if ! curl -sf "$BASE_URL/health" >/dev/null 2>&1; then
  echo "错误: 无法连接 $BASE_URL，请先启动 envhub: ./envhub 或 go run main.go"
  exit 1
fi

echo "1. 创建环境 ${NAME} 两个版本 (1.0.0, 2.0.0)..."
curl -s -X POST "$BASE_URL/env" -H "Content-Type: application/json" \
  -d "{\"name\":\"$NAME\",\"version\":\"1.0.0\",\"codeUrl\":\"https://git.example.com\"}"
echo ""
curl -s -X POST "$BASE_URL/env" -H "Content-Type: application/json" \
  -d "{\"name\":\"$NAME\",\"version\":\"2.0.0\",\"codeUrl\":\"https://git.example.com\"}"
echo ""

echo "2. GET /env 响应:"
curl -s "$BASE_URL/env" | python3 -m json.tool 2>/dev/null || curl -s "$BASE_URL/env"
echo ""
echo "预期: 每个环境返回最新版本(version) + versions 数组(所有版本号)"
