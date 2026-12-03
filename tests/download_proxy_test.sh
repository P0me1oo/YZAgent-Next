#!/usr/bin/env bash
set -Eeuo pipefail
REPO_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
source <(sed '/^main "$@"$/d' "$REPO_ROOT/install.sh")
trap - EXIT ERR INT TERM
TEST_ROOT=$(mktemp -d /tmp/yz-agent-download-proxy.XXXXXX)
trap 'rm -rf "$TEST_ROOT"' EXIT
TEST_CHECKSUM="$(printf complete | sha256sum | awk '{print $1}')  yz-agent-linux-amd64"
DOWNLOAD_STATUS=0 INVALID_CHECKSUM=0
curl() {
    local url="" output="" format=""
    while [ "$#" -gt 0 ]; do
        case "$1" in
            -o) output="$2"; shift 2 ;;
            -w) format="$2"; shift 2 ;;
            --connect-timeout|--max-time|--max-filesize) shift 2 ;;
            -q|-fsSL|-fSL|-s) shift ;;
            http://*|https://*) url="$1"; shift ;;
            *) printf '未预期的 curl 参数：%s\n' "$1" >&2; return 1 ;;
        esac
    done
    printf '%s\n' "$url" >> "$TEST_ROOT/requests"
    if [ -n "$output" ] && [ "$output" != /dev/null ] && [ ! -d "${output%/*}" ]; then return 23; fi
    if [ "$DOWNLOAD_STATUS" -ne 0 ]; then
        [ "$output" = /dev/null ] || printf partial > "$output"
        return "$DOWNLOAD_STATUS"
    fi
    if [ -n "$format" ]; then printf '%s/tag/v3.0.0' "${url%/latest}"; return 0; fi
    if [[ "$url" = */SHA256SUMS ]]; then
        if [ "$INVALID_CHECKSUM" -eq 1 ]; then printf '<html>error</html>' > "$output"; else printf '%s\n' "$TEST_CHECKSUM" > "$output"; fi
    else
        printf complete > "$output"
    fi
}

for GITHUB_PROXY in '' 'https://proxy.example/gh'; do
    : > "$TEST_ROOT/requests"
    query_latest_release
    [[ "$LATEST_RELEASE_URL" = */tag/v3.0.0 ]]
    TMP_DIR="$TEST_ROOT" RELEASE_VERSION=v3.0.0
    download_release_file "$DEFAULT_DOWNLOAD_BASE/download/v3.0.0/SHA256SUMS" "$TEST_ROOT/SHA256SUMS"
    download_release_file "$DEFAULT_DOWNLOAD_BASE/download/v3.0.0/yz-agent-linux-amd64" "$TEST_ROOT/agent"
    verify_release_checksum "$TEST_ROOT/agent" yz-agent-linux-amd64
    [ "$(wc -l < "$TEST_ROOT/requests")" -eq 3 ]
    expected="$DEFAULT_DOWNLOAD_BASE/latest"
    if [ -n "$GITHUB_PROXY" ]; then expected="$GITHUB_PROXY/$expected"; fi
    [ "$(head -1 "$TEST_ROOT/requests")" = "$expected" ]
    for DOWNLOAD_STATUS in 6 7 22 23 28 60; do
        : > "$TEST_ROOT/requests"
        printf original > "$TEST_ROOT/agent"
        status=0
        download_release_file "$DEFAULT_DOWNLOAD_BASE/download/v3.0.0/yz-agent-linux-amd64" "$TEST_ROOT/agent" >"$TEST_ROOT/log" 2>&1 || status=$?
        [ "$status" -eq "$DOWNLOAD_STATUS" ]
        [ "$(wc -l < "$TEST_ROOT/requests")" -eq 1 ]
        [ "$(cat "$TEST_ROOT/agent")" = original ]
        [ ! -e "$TEST_ROOT/agent.part" ]
        grep -Fq "curl 退出码 $DOWNLOAD_STATUS" "$TEST_ROOT/log"
        grep -Fq "$(github_source)" "$TEST_ROOT/log"
        status=0
        query_latest_release >"$TEST_ROOT/log" 2>&1 || status=$?
        [ "$status" -eq "$DOWNLOAD_STATUS" ]
        grep -Fq '查询最新正式版失败' "$TEST_ROOT/log"
    done
    DOWNLOAD_STATUS=0 INVALID_CHECKSUM=1
    status=0
    download_release_file "$DEFAULT_DOWNLOAD_BASE/download/v3.0.0/SHA256SUMS" "$TEST_ROOT/sums" || status=$?
    [ "$status" -eq 69 ]
    [ ! -e "$TEST_ROOT/sums.part" ]
    INVALID_CHECKSUM=0
    status=0
    download_release_file "$DEFAULT_DOWNLOAD_BASE/download/v3.0.0/SHA256SUMS" "$TEST_ROOT/missing/sums" >"$TEST_ROOT/log" 2>&1 || status=$?
    [ "$status" -eq 23 ]
    grep -Fq "本地文件写入失败" "$TEST_ROOT/log"
    rm -f "$TEST_ROOT/SHA256SUMS"
done

for proxy in 'https://proxy.example' 'http://proxy.example:8080/gh/' 'https://[::1]:8443'; do
    parse_args --github-proxy "$proxy"
    [ "$GITHUB_PROXY" = "${proxy%/}" ]
done
for proxy in '///' 'https://proxy.example/path:extra' 'https://user:secret@proxy.example' 'https://proxy.example?token=secret' 'socks5://proxy.example' 'proxy.example' 'https://proxy.example:65536' 'https://proxy.example:0' 'https://proxy.example:' 'https://proxy.example/$(touch-sentinel)' $'https://proxy.example\n/path'; do
    if normalize_github_proxy "$proxy" >"$TEST_ROOT/log" 2>&1; then exit 1; fi
    if grep -Fq secret "$TEST_ROOT/log"; then exit 1; fi
done
printf '%s\n' '下载代理验证通过：固定来源、无自动切换、失败日志、残留清理及参数校验'
