#!/bin/bash
set -e

CURRENT=$(grep '^version = ' pyproject.toml | sed 's/version = "\(.*\)"/\1/')

if [ -z "$1" ]; then
    IFS='.' read -r MAJOR MINOR PATCH <<< "$CURRENT"
    VERSION="$MAJOR.$MINOR.$((PATCH + 1))"
    echo "No version specified, auto-incrementing: $CURRENT -> $VERSION"
else
    VERSION="$1"
fi

if [[ "$(uname)" == "Darwin" ]]; then
    sed -i '' "s/^version = \".*\"/version = \"$VERSION\"/" pyproject.toml
    sed -i '' "s/^__version__ = \".*\"/__version__ = \"$VERSION\"/" src/aenv/__init__.py
else
    sed -i "s/^version = \".*\"/version = \"$VERSION\"/" pyproject.toml
    sed -i "s/^__version__ = \".*\"/__version__ = \"$VERSION\"/" src/aenv/__init__.py
fi

echo "Version updated to $VERSION (pyproject.toml + src/aenv/__init__.py)"

python3 scripts/build_version.py
python3 -m build

# 如无权限，see https://confluence.shopee.io/pages/viewpage.action?spaceKey=STS&title=Pypi+Package+Uploading
PKG_NAME="shopee_aenvironment-${VERSION}-py3-none-any.whl"

if [ -z "${USER_EMAIL:-}" ] || [ -z "${SPACE_USER_TOKEN:-}" ]; then
    echo "ERROR: 请设置 USER_EMAIL 与 SPACE_USER_TOKEN 后再上传。" >&2
    echo "已构建: dist/$PKG_NAME" >&2
    exit 1
fi

twine upload --repository-url https://pypi.shopee.io -u "$USER_EMAIL" -p "$SPACE_USER_TOKEN" "dist/$PKG_NAME" --verbose
