#!/usr/bin/env bash
set -Eeuo pipefail

# 仅供隔离安装验收调用，所有安装路径由测试创建，使用独立网络命名空间。
: "${YZ_TEST_ROOT:?缺少测试目录}"
: "${YZ_TEST_ARTIFACTS:?缺少构建目录}"
: "${YZ_TEST_SERVICE:?缺少测试服务名}"
: "${YZ_TEST_NETNS:?缺少测试网络命名空间}"
: "${YZ_TEST_TOKEN:?缺少临时面板凭据}"

test_root=$(realpath "$YZ_TEST_ROOT")
case "$test_root" in
    /var/tmp/yz-agent-singbox-test-*) ;;
    *) echo "测试目录不在允许范围内" >&2; exit 1 ;;
esac
[[ "$YZ_TEST_SERVICE" =~ ^yz-agent-singbox-test-[a-f0-9]+$ ]]
[[ -f "$test_root/.owned-test-instance" ]]
[[ "$(readlink /proc/self/ns/net)" != "$(readlink /proc/1/ns/net)" ]]
[[ "$(readlink "$YZ_TEST_NETNS")" == "$(readlink /proc/self/ns/net)" ]]

if [[ -z "${YZ_TEST_PRIVATE_MOUNTS:-}" ]]; then
    exec unshare --mount --propagation private env YZ_TEST_PRIVATE_MOUNTS=1 bash "$0"
fi
[[ "$(readlink /proc/self/ns/mnt)" != "$(readlink /proc/1/ns/mnt)" ]]
mkdir -p "$test_root/system-bin"
printf '%s\n' 'separate installation' > "$test_root/system-bin/yz-agent"
mount --bind "$test_root/system-bin" /usr/local/bin

INSTALL_ROOT="$test_root/instance"
BIN_DIR="$test_root/bin"
CLI_SYMLINK_PATH="$BIN_DIR/yz-agent-link"
SERVICE_NAME="$YZ_TEST_SERVICE"
SYSTEMD_SERVICE_PATH="/run/systemd/system/${SERVICE_NAME}.service"

mkdir -p "$BIN_DIR" "$test_root/tmp"
export TMPDIR="$test_root/tmp"

"$YZ_TEST_ARTIFACTS/yz-agent-linux-amd64" install \
    --mode machine \
    --kernel singbox \
    --panel "$YZ_TEST_PANEL" \
    --machine-id "$YZ_TEST_MACHINE_ID" \
    --health-port "$YZ_TEST_HEALTH_PORT" \
    --version "$YZ_TEST_VERSION" \
    --binary "$YZ_TEST_ARTIFACTS/yz-agent-linux-amd64" \
    --install-root "$INSTALL_ROOT" \
    --bin-dir "$BIN_DIR" \
    --cli-symlink "$CLI_SYMLINK_PATH" \
    --service-name "$SERVICE_NAME" \
    --service-file "$SYSTEMD_SERVICE_PATH" \
    --systemd-runtime \
    --systemd-option "NetworkNamespacePath=$YZ_TEST_NETNS" \
    --systemd-option "MemoryMax=768M" \
    --systemd-option "CPUQuota=100%" \
    --systemd-option "StandardOutput=null" \
    --systemd-option "StandardError=null" \
    --http-confirmed \
    --token-stdin <<<"$YZ_TEST_TOKEN"

grep -Fxq 'separate installation' "$test_root/system-bin/yz-agent"
