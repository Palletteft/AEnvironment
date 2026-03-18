#!/bin/bash
set -e

# 修改版本号
CURRENT=$(grep '^version = ' pyproject.toml | sed 's/version = "\(.*\)"/\1/')

if [ -z "$1" ]; then
    IFS='.' read -r MAJOR MINOR PATCH <<< "$CURRENT"
    VERSION="$MAJOR.$MINOR.$((PATCH + 1))"
    echo "No version specified, auto-incrementing: $CURRENT -> $VERSION"
else
    VERSION="$1"
fi
sed -i '' "s/^version = \".*\"/version = \"$VERSION\"/" pyproject.toml
echo "Version updated to $VERSION"

python3 scripts/build_version.py

# build package and push to pypi
python3 -m build

# 如无权限，see https://confluence.shopee.io/pages/viewpage.action?spaceKey=STS&title=Pypi+Package+Uploading
# 目前的packge地址是 https://space.shopee.io/console/artifact/pypi/939
# PKG_NAME 类似shopee_aenvironment-0.1.10-py3-none-any.whl
PKG_NAME="shopee_aenvironment-${VERSION}-py3-none-any.whl"

USER_EMAIL="tian.zhao@shopee.com"
SPACE_USER_TOKEN="eyJhbGciOiJSUzI1NiIsImtpZCI6Ijc1YTIyMzA3NzdjNzY1YzYxOGUxOTFlZjY4NDU0MDhmN2JkYjY4NTIiLCJ0eXAiOiJKV1QifQ.eyJlbWFpbCI6InRpYW4uemhhb0BzaG9wZWUuY29tIiwiZXhwIjoxNzczOTE0OTAzLCJpc19ib3QiOmZhbHNlLCJpc192ZW5kb3IiOmZhbHNlLCJpc3MiOiJodHRwczovL3NwYWNlLnNob3BlZS5pby92MS9jZXJ0cyIsImxvZ2luX2VtYWlsIjoidGlhbi56aGFvQHNob3BlZS5jb20iLCJub3VuY2UiOiIzMjVlYjE0NzFjYTgyY2JiODQzNzQzZDVhMzlmOGMxZSIsInNwaWZmZV9pZCI6InNwaWZmZTovL3Nob3BlZS5pby91c2VyL3VpZC82MzQ2MjciLCJzdWIiOiI2MzQ2MjciLCJ0d29fZmFfcmVxdWlyZWQiOnRydWV9.aOx_AAUkzo_zFqCntbxQvV_9a5_mEbF9KgYGGi4IWLFfpGXPQnNFTM3fHr0-I6L6u6-b4A8Qmsd7uJ4rbROay1D4fXhQEqBXC57aHLexJ4fCAqdcffkQtEEfPeoX34p4nMFPI4Zw3GmlpjV5BKRnkuQn3XESxsevpQ8QPLc56XKRsb5uKBRJGWuSi3Um9mqaau7qs4iG7BFmum840bG4TX9UkoYx95joPItbXwWR8D1W4771PXZ6j4clctz5TXkCzfVkDtnXamHxNnKt3sk6Mq3WZWGENnFhTyrFi14B9CYm3pYm0aIZenLqFQQPKSWVZKtDCq6yEA2wAIH2W94vjQ"

# TODO: 替换下面的USER_EMAIL和SPACE_USER_TOKEN
twine upload --repository-url https://pypi.shopee.io -u $USER_EMAIL -p $SPACE_USER_TOKEN dist/$PKG_NAME --verbose