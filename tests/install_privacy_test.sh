#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

REPO_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
TEST_PARENT=$(cd "${TMPDIR:-/tmp}" && pwd -P)
TEST_ROOT=$(mktemp -d "$TEST_PARENT/yz-agent-install-privacy.XXXXXX")
cleanup() {
    case "$TEST_ROOT" in
        "$TEST_PARENT"/yz-agent-install-privacy.*) rm -rf -- "$TEST_ROOT" ;;
        *) echo "拒绝清理范围外的测试目录" >&2; return 1 ;;
    esac
}
trap cleanup EXIT
mkdir -p "$TEST_ROOT/bin"
cat >"$TEST_ROOT/bin/yz-agent" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "-v" ]]; then
    printf 'yz-agent v3.0.0\n'
    exit 0
fi
printf '%s\n' "$@" >"$MOCK_ARGS"
from_stdin=0
received=''
while [[ $# -gt 0 ]]; do
    case "$1" in
        --token-stdin) from_stdin=1 ;;
        --token|-t) received="$2"; shift ;;
    esac
    shift
done
if [[ "$from_stdin" == 1 ]]; then received=$(cat); fi
[[ "$received" == "$MOCK_EXPECTED_TOKEN" ]]
MOCK
chmod 700 "$TEST_ROOT/bin/yz-agent"

check_stdin_privacy() (
    source "$REPO_ROOT/install.sh"
    MODE=machine
    PANEL_URL=https://privacy.example.invalid
    MACHINE_ID=1
    RELEASE_VERSION=v3.0.0
    BINARY_SOURCE="$TEST_ROOT/bin/yz-agent"
    TOKEN="privacy-test-${RANDOM}-${RANDOM}"
    export MOCK_EXPECTED_TOKEN="$TOKEN" MOCK_ARGS="$TEST_ROOT/args-https"
    perform_install
    grep -Fx -- 'install' "$MOCK_ARGS" >/dev/null
    grep -Fx -- '--token-stdin' "$MOCK_ARGS" >/dev/null
    if grep -Fx -- '--token' "$MOCK_ARGS" >/dev/null || grep -F -- "$TOKEN" "$MOCK_ARGS" >/dev/null; then
        echo "引导安装器不得将认证凭据放入子进程命令行参数" >&2
        exit 1
    fi
)
check_stdin_privacy

check_http_confirmation() (
    source "$REPO_ROOT/install.sh"
    MODE=machine MACHINE_ID=5
    PANEL_URL=http://privacy.example.invalid
    RELEASE_VERSION=v3.0.0
    BINARY_SOURCE="$TEST_ROOT/bin/yz-agent"
    TOKEN="privacy-test-${RANDOM}-${RANDOM}"
    HTTP_PANEL_CONFIRMED="$1"
    export MOCK_EXPECTED_TOKEN="$TOKEN" MOCK_ARGS="$TEST_ROOT/http-args-$1"
    perform_install
    if [ "$1" = 1 ]; then
        grep -Fx -- '--http-confirmed' "$MOCK_ARGS" >/dev/null
    elif grep -Fx -- '--http-confirmed' "$MOCK_ARGS" >/dev/null; then
        echo "未确认时不应传递 --http-confirmed" >&2
        exit 1
    fi
)
check_http_confirmation 1
check_http_confirmation 0

echo "安装凭据标准输入传递与 HTTP 确认透传测试通过"
