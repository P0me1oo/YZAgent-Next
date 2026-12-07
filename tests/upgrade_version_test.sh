#!/usr/bin/env bash
set -Eeuo pipefail

REPO_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
TEST_ROOT=$(mktemp -d /tmp/yz-agent-upgrade-version.XXXXXX)
trap 'rm -rf "$TEST_ROOT"' EXIT
# shellcheck source=../install.sh
source "$REPO_ROOT/install.sh"

log_info() { printf '%s\n' "$*"; }
log_error() { printf '%s\n' "$*" >&2; }
cat >"$TEST_ROOT/fake-node" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
if [ "${MOCK_NODE_FAIL:-0}" = 1 ]; then exit 1; fi
printf 'yz-agent %s\n' "$CURRENT_TEST_VERSION"
MOCK
chmod 755 "$TEST_ROOT/fake-node"
curl() {
    [ "$QUERY_FAIL" = 0 ] || return 22
    printf 'https://example.test/releases/tag/%s' "$LATEST_TEST_VERSION"
}
PREVIOUS_BINARY_PATH="$TEST_ROOT/fake-node"
CONFIG_FILE="$TEST_ROOT/no-config.yml"
export CURRENT_TEST_VERSION="" MOCK_NODE_FAIL=0

check_case() {
    CURRENT_TEST_VERSION="$1" LATEST_TEST_VERSION="$2" QUERY_FAIL=0
    RELEASE_VERSION=latest
    check_latest_upgrade
    [ "$UPGRADE_SKIPPED" = "$3" ]
    if [ "$3" = 0 ]; then
        [ "$RELEASE_VERSION" = "$2" ]
        [ "$UPGRADE_FROM_RELEASE" = 1 ]
    else
        [ "$UPGRADE_FROM_RELEASE" = 0 ]
    fi
}
check_case v1.16.0 v1.16.1 0
check_case v1.16.1 v1.16.1 1
check_case 1.16.1 v1.16.1 1
check_case v1.17.0 v1.16.1 1
check_case v1.13-yz.9 v1.13-yz.10 0
check_case v1.13-yz.10 v1.13-yz.9 1
check_case v1.13-yz.24 v1.13.1 0
check_case v0.1.0-yz.1 v1.16.1 0
check_case v1.13 v1.13.0 1

# 安装和升级共用的参数解析应在系统操作前拒绝无效版本。
for version in latest v2.40.1 2.40.1 v1.13 v1.13-yz.24; do
    parse_args upgrade --version "$version"
    [ "$RELEASE_VERSION" = "$version" ]
done
for action in install upgrade; do
    for version in dev v01.2.3 v1.16.1-beta.1; do
        if parse_args "$action" --version "$version"; then exit 1; fi
    done
done

for invalid in dev unknown v01.2.3 v1.16.1-beta.1; do
    CURRENT_TEST_VERSION="$invalid" RELEASE_VERSION=latest
    if check_latest_upgrade; then exit 1; fi
    CURRENT_TEST_VERSION=v1.16.0 LATEST_TEST_VERSION="$invalid"
    if check_latest_upgrade; then exit 1; fi
done
LATEST_TEST_VERSION=v1.16.1 QUERY_FAIL=1
if check_latest_upgrade; then exit 1; fi
# 显式历史回滚不依赖 latest 查询。
RELEASE_VERSION=v1.13-yz.24
check_latest_upgrade
[ "$UPGRADE_SKIPPED" = 0 ]
[ "$RELEASE_VERSION" = v1.13-yz.24 ]
# 同版本重复执行不进入下载和服务操作。
install_dependencies() { echo '无需升级时不应安装依赖' >&2; exit 1; }
stage_binary() { echo '无需升级时不应下载或校验二进制' >&2; exit 1; }
CURRENT_TEST_VERSION=v1.16.1 LATEST_TEST_VERSION=v1.16.1 QUERY_FAIL=0
RELEASE_VERSION=latest
perform_upgrade
perform_upgrade
# 缺失安装及版本命令失败必须停止，不能转为首次安装。
PREVIOUS_BINARY_PATH="$TEST_ROOT/missing-node"
if perform_upgrade; then exit 1; fi
PREVIOUS_BINARY_PATH="$TEST_ROOT/fake-node"
MOCK_NODE_FAIL=1
if check_latest_upgrade; then exit 1; fi
MOCK_NODE_FAIL=0

# 仅接受 yz-agent 正式程序名，拒绝旧名称。
RELEASE_VERSION=v2.29.0
if validate_staged_version 'yz-agent v0.0.1'; then exit 1; fi
if validate_staged_version 'invalid output'; then exit 1; fi
if validate_staged_version 'yz-agent dev'; then exit 1; fi
validate_staged_version 'yz-agent v2.29.0'
RELEASE_VERSION=v1.13.0
validate_staged_version 'yz-agent v1.13'
validate_staged_version 'yz-agent 1.13.0'
if validate_staged_version 'xboard-node v1.13'; then exit 1; fi
if validate_staged_version 'agent 1.13.0'; then exit 1; fi
echo '升级版本检查测试通过'
