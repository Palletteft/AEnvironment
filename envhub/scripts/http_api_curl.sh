#!/bin/bash
# envhub HTTP 接口 curl 测试用例
# 使用前请确保 envhub 已启动，默认 http://127.0.0.1:8080
# 可通过 ENVHUB_BASE_URL 覆盖，例如: ENVHUB_BASE_URL=http://localhost:8080 ./http_api_curl.sh

BASE_URL="${ENVHUB_BASE_URL:-http://127.0.0.1:8080}"
NAME="curl-test-$(date +%s)"
VERSION="1.0.0"

echo "=== envhub HTTP API 测试 ==="
echo "Base URL: $BASE_URL"
echo ""

echo "1. GET /health - 健康检查"
curl -s -w "\n  status: %{http_code}\n" "$BASE_URL/health"
echo ""

echo "2. GET /env - 获取环境列表"
curl -s -w "\n  status: %{http_code}\n" "$BASE_URL/env"
echo ""

echo "3. POST /env - 创建环境"
curl -s -X POST "$BASE_URL/env" \
  -H "Content-Type: application/json" \
  -d "{\"name\":\"$NAME\",\"version\":\"$VERSION\",\"tags\":[\"curl-test\"],\"codeUrl\":\"https://git.example.com\"}" \
  -w "\n  status: %{http_code}\n"
echo ""

echo "4. GET /env/$NAME/$VERSION - 获取环境详情"
curl -s -w "\n  status: %{http_code}\n" "$BASE_URL/env/$NAME/$VERSION"
echo ""

echo "5. GET /env/$NAME/$VERSION/exists - 检查环境是否存在"
curl -s -w "\n  status: %{http_code}\n" "$BASE_URL/env/$NAME/$VERSION/exists"
echo ""

echo "6. GET /env/$NAME/$VERSION/status - 获取环境状态"
curl -s -w "\n  status: %{http_code}\n" "$BASE_URL/env/$NAME/$VERSION/status"
echo ""

echo "7. PUT /env/$NAME/$VERSION - 更新环境"
curl -s -X PUT "$BASE_URL/env/$NAME/$VERSION" \
  -H "Content-Type: application/json" \
  -d "{\"name\":\"$NAME\",\"version\":\"$VERSION\",\"tags\":[\"curl-test\",\"updated\"],\"deployConfig\":{\"memory\":\"4G\"}}" \
  -w "\n  status: %{http_code}\n"
echo ""

echo "8. POST /env/$NAME/$VERSION/aci_trigger - ACI 回调"
curl -s -X POST "$BASE_URL/env/$NAME/$VERSION/aci_trigger" \
  -H "Content-Type: application/json" \
  -d '{"image":"test/img:v1"}' \
  -w "\n  status: %{http_code}\n"
echo ""

echo "9. POST /env/$NAME/$VERSION/release - 发布环境"
curl -s -X POST "$BASE_URL/env/$NAME/$VERSION/release" \
  -H "Content-Type: application/json" \
  -w "\n  status: %{http_code}\n"
echo ""

echo "10. GET /env/nonexist/9.9.9 - 获取不存在的环境 (期望 404)"
curl -s -w "\n  status: %{http_code}\n" "$BASE_URL/env/nonexist/9.9.9"
echo ""

echo "11. GET /data?scenario=swe-verify-images&instance=default - 数据源"
curl -s -w "\n  status: %{http_code}\n" "$BASE_URL/data?scenario=swe-verify-images&instance=default"
echo ""

echo "=== 测试完成 ==="
