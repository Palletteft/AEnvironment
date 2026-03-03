# build package and push to pypi
python -m build

# 如无权限，see https://confluence.shopee.io/pages/viewpage.action?spaceKey=STS&title=Pypi+Package+Uploading
# 目前的packge地址是 https://space.shopee.io/console/artifact/pypi/939
# PKG_NAME 类似shopee_aenvironment-0.1.10-py3-none-any.whl
twine upload --repository-url https://pypi.shopee.io -u USER_EMAIL -p SPACE_USER_TOKEN dist/PKG_NAME --verbose