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

python scripts/build_version.py

# build package and push to pypi
python -m build

# 如无权限，see https://confluence.shopee.io/pages/viewpage.action?spaceKey=STS&title=Pypi+Package+Uploading
# 目前的packge地址是 https://space.shopee.io/console/artifact/pypi/939
# PKG_NAME 类似shopee_aenvironment-0.1.10-py3-none-any.whl
PKG_NAME="shopee_aenvironment-${VERSION}-py3-none-any.whl"

USER_EMAIL=""
SPACE_USER_TOKEN=""

# TODO: 替换下面的USER_EMAIL和SPACE_USER_TOKEN
twine upload --repository-url https://pypi.shopee.io -u $USER_EMAIL -p $SPACE_USER_TOKEN dist/$PKG_NAME --verbose