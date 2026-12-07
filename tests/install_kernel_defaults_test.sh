#!/usr/bin/env bash
set -Eeuo pipefail

REPO_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
KERNEL_TEST_PARENT=$(cd "${TMPDIR:-/tmp}" && pwd -P)
KERNEL_TEST_ROOT=$(mktemp -d "$KERNEL_TEST_PARENT/yzboard-kernel-defaults.XXXXXX")
cleanup() {
    case "$KERNEL_TEST_ROOT" in
        "$KERNEL_TEST_PARENT"/yzboard-kernel-defaults.*) rm -rf -- "$KERNEL_TEST_ROOT" ;;
        *) echo "拒绝清理范围外的测试目录" >&2; return 1 ;;
    esac
}
trap cleanup EXIT

check_kernel() (
    local expected="$1" explicit="$2"
    shift 2
    # shellcheck source=../install.sh
    source "$REPO_ROOT/install.sh"
    parse_args --panel https://kernel.example.invalid --machine-id 1 "$@"
    [[ "$KERNEL_TYPE" == "$expected" ]]
    [[ "$KERNEL_EXPLICIT" == "$explicit" ]]
    build_install_command_args "$KERNEL_TEST_ROOT/yz-agent"
    printf '%s\n' "${DELEGATE_ARGS[@]}" >"$KERNEL_TEST_ROOT/args.txt"
    if [[ "$explicit" == 1 ]]; then
        [[ "$(awk '/^--kernel$/{getline; print}' "$KERNEL_TEST_ROOT/args.txt")" == "$expected" ]]
    elif grep -Fx -- '--kernel' "$KERNEL_TEST_ROOT/args.txt" >/dev/null; then
        echo "引导安装器不应把默认内核当成显式覆盖参数传给 yz-agent install" >&2
        exit 1
    fi
)

check_kernel singbox 0
check_kernel xray 1 --kernel xray
check_kernel singbox 1 --kernel singbox
check_kernel singbox 1 --kernel sing-box
echo "安装器默认内核测试通过"
