#!/usr/bin/env bash
set -Eeuo pipefail

REPO_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
TEST_PARENT=$(cd "${TMPDIR:-/tmp}" && pwd -P)
TEST_ROOT=$(mktemp -d "$TEST_PARENT/yzboard-install-paths.XXXXXX")
cleanup() {
    case "$TEST_ROOT" in
        "$TEST_PARENT"/yzboard-install-paths.*) rm -rf -- "$TEST_ROOT" ;;
        *) echo "拒绝清理范围外的测试目录" >&2; return 1 ;;
    esac
}
trap cleanup EXIT

# 验证程序目录规范化与无效路径拒绝。
(
    source "$REPO_ROOT/install.sh"
    [ "$(normalize_bin_dir '/opt/yz-agent///')" = '/opt/yz-agent' ]
    for invalid in 'relative/path' '/' '/opt//yz' '/opt/./yz' '/opt/../yz' '/opt/yz space'; do
        if normalize_bin_dir "$invalid" >/dev/null 2>&1; then
            echo "不应接受无效程序目录：$invalid" >&2
            exit 1
        fi
    done
)

# 验证 bin-dir 记录读取、多行损坏拒绝与非安装/升级时禁止修改 --bin-dir。
(
    source "$REPO_ROOT/install.sh"
    INSTALL_ROOT="$TEST_ROOT/etc"
    BIN_DIR_FILE="$INSTALL_ROOT/bin-dir"
    mkdir -p "$INSTALL_ROOT"
    printf '/opt/custom-bin\n' >"$BIN_DIR_FILE"
    ACTION=upgrade BIN_DIR=""
    load_install_paths
    [ "$PREVIOUS_BIN_DIR" = '/opt/custom-bin' ]
    [ "$BIN_DIR" = '/opt/custom-bin' ]
    [ "$PREVIOUS_BINARY_PATH" = '/opt/custom-bin/yz-agent' ]

    ACTION=uninstall BIN_DIR='/opt/another-bin'
    if load_install_paths >/dev/null 2>&1; then
        echo 'uninstall 不应接受修改 --bin-dir' >&2
        exit 1
    fi

    printf '/opt/custom-bin\n/extra\n' >"$BIN_DIR_FILE"
    ACTION=upgrade BIN_DIR=""
    if load_install_paths >/dev/null 2>&1; then
        echo '多行损坏的 bin-dir 记录应报错拒绝' >&2
        exit 1
    fi
)

# 验证引导脚本向 yz-agent install / upgrade / uninstall / status 透传正确的单二进制路径与参数。
mkdir -p "$TEST_ROOT/pkg" "$TEST_ROOT/installed"
cat >"$TEST_ROOT/pkg/yz-agent" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
if [ "${1:-}" = "-v" ]; then
    printf 'yz-agent v3.1.0\n'
    exit 0
fi
printf '%s\n' "$@" >"$MOCK_RECORD"
MOCK
chmod 755 "$TEST_ROOT/pkg/yz-agent"
cp "$TEST_ROOT/pkg/yz-agent" "$TEST_ROOT/installed/yz-agent"

(
    source "$REPO_ROOT/install.sh"
    export MOCK_RECORD="$TEST_ROOT/upgrade-args"
    PREVIOUS_BIN_DIR="$TEST_ROOT/installed"
    PREVIOUS_BINARY_PATH="$TEST_ROOT/installed/yz-agent"
    CONFIG_FILE="$TEST_ROOT/no-config.yml"
    BINARY_SOURCE="$TEST_ROOT/pkg/yz-agent"
    RELEASE_VERSION=v3.1.0
    BIN_DIR="/opt/migrated-yz-agent"
    perform_upgrade
    grep -Fx -- 'upgrade' "$MOCK_RECORD" >/dev/null
    grep -Fx -- '--bin-dir' "$MOCK_RECORD" >/dev/null
    grep -Fx -- '/opt/migrated-yz-agent' "$MOCK_RECORD" >/dev/null
)

(
    source "$REPO_ROOT/install.sh"
    export MOCK_RECORD="$TEST_ROOT/uninstall-args"
    PREVIOUS_BINARY_PATH="$TEST_ROOT/installed/yz-agent"
    PURGE=1 YES=1
    perform_uninstall
    grep -Fx -- 'uninstall' "$MOCK_RECORD" >/dev/null
    grep -Fx -- '--purge' "$MOCK_RECORD" >/dev/null
    grep -Fx -- '--yes' "$MOCK_RECORD" >/dev/null
)

(
    source "$REPO_ROOT/install.sh"
    export MOCK_RECORD="$TEST_ROOT/status-args"
    PREVIOUS_BINARY_PATH="$TEST_ROOT/installed/yz-agent"
    perform_status
    [ "$(cat "$MOCK_RECORD")" = 'status' ]
)

echo 'installer custom-directory delegation tests passed'
