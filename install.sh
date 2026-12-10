#!/usr/bin/env bash
set -Eeuo pipefail

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
CYAN='\033[0;36m'
BOLD='\033[1m'
NC='\033[0m'

# 管道、日志文件和明确禁用颜色的终端使用纯文本。
if [ ! -t 1 ] || [ "${TERM:-dumb}" = dumb ] || [ -n "${NO_COLOR+x}" ]; then
    RED='' GREEN='' YELLOW='' CYAN='' BOLD='' NC=''
fi

APP_NAME="yz-agent"
INSTALL_ROOT="/etc/yz-agent"
CONFIG_FILE="${INSTALL_ROOT}/config.yml"
INSTALL_META="${INSTALL_ROOT}/install-meta.json"
BIN_DIR_FILE="${INSTALL_ROOT}/bin-dir"
DEFAULT_BIN_DIR="/usr/local/bin"
BIN_DIR=""
PREVIOUS_BIN_DIR=""
PREVIOUS_BINARY_PATH=""
BINARY_PATH="/usr/local/bin/yz-agent"
SERVICE_NAME="yz-agent"
SERVICE_MANAGER=""

DEFAULT_HEALTH_PORT=65530
DEFAULT_KERNEL="singbox"
DEFAULT_ACTION="install"
DEFAULT_RELEASE_VERSION="latest"
DEFAULT_DOWNLOAD_BASE="https://github.com/P0me1oo/YZAgent-Next/releases"
GITHUB_PROXY=""
# 官方发布签名公钥（Ed25519 PKIX PEM 格式），发布前通过 .github/ci/release.py --set-public-key 写入。
RELEASE_PUBLIC_KEY_PEM=""
LATEST_RELEASE_URL=""

ACTION="${DEFAULT_ACTION}"
MODE="machine"
PANEL_URL=""
TOKEN=""
MACHINE_ID=""
KERNEL_TYPE="${DEFAULT_KERNEL}"
KERNEL_EXPLICIT=0
RELEASE_VERSION="${DEFAULT_RELEASE_VERSION}"
HEALTH_PORT="${DEFAULT_HEALTH_PORT}"
HEALTH_PORT_EXPLICIT=0
RUNTIME_GOMEMLIMIT=""
RUNTIME_GOGC=""
BINARY_SOURCE=""
REPLACE_INSTANCE=""
PURGE=0
YES=0
HTTP_PANEL_CONFIRMED=0
ARCH=""
OS=""
DOWNLOAD_URL=""
TMP_DIR=""
INSTALLED_VERSION=""
UPGRADE_SKIPPED=0
UPGRADE_FROM_RELEASE=0

log_info()   { printf '%b[信息]%b %s\n' "$GREEN" "$NC" "$1"; }
log_warn()   { printf '%b[警告]%b %s\n' "$YELLOW" "$NC" "$1"; }
log_error()  { printf '%b[错误]%b %s\n' "$RED" "$NC" "$1"; }
log_step()   { printf '%b[步骤]%b %b%s%b\n' "$CYAN" "$NC" "$BOLD" "$1" "$NC"; }
log_config() { printf '%b[配置]%b %s\n' "$CYAN" "$NC" "$1"; }

show_banner() {
    printf '\n===========================================\n'
    printf '%b    %s%b\n' "$BOLD" "$1" "$NC"
    printf '===========================================\n'
}

cleanup_tmp() {
    if [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ]; then
        rm -rf -- "$TMP_DIR"
    fi
}

usage() {
    cat <<'HELP'

  YZ-Agent 引导安装程序

  操作：
    install      安装或合并已有部署配置（默认）
    upgrade      升级程序并重启服务
    uninstall    卸载服务和程序；默认保留配置，--purge 同时删除数据
    status       查看当前安装状态
    help         显示帮助

  部署模式为机器模式，可显式指定 --mode machine。

  机器模式必填：
    --panel, -a       面板地址
    --token, -t       机器认证令牌
    --machine-id      机器编号

  可选参数：
    --kernel, -k        xray 或 singbox；新建默认 singbox，已有实例保留原内核
    --version           正式发布版本或 latest（默认：latest）
    --github-proxy      本次下载使用的 GitHub 代理地址；不填则直连
    --binary            显式指定本地 yz-agent 程序路径
    --bin-dir           程序目录，默认 /usr/local/bin；升级时可迁移已有安装
    --health-port       本机健康检查端口（默认：65530，0 表示禁用）
    --gomemlimit        Go 运行时内存限制，例如 256MiB
    --gogc              Go 垃圾回收目标百分比，例如 50
    --replace-instance  已有多个绑定时指定要替换的实例 ID
    --purge             卸载时同时删除安装数据目录
    --yes, -y           跳过卸载确认

  HTTP 面板：
    使用 http:// 安装时，必须在终端手动确认后才继续。
    直接回车、拒绝或没有交互终端时停止；--yes 不跳过此确认。
    HTTPS 继续校验证书，不会自动降级为 HTTP。

  示例：
    sudo bash install.sh --panel https://panel.example.com --token TOKEN --machine-id 1
    sudo bash install.sh upgrade
    sudo bash install.sh upgrade --bin-dir /boot/yz-agent
    sudo bash install.sh uninstall --purge --yes

HELP
}

require_option_value() {
    if [ $# -lt 2 ] || [ -z "$2" ] || [[ "$2" == --* || "$2" == -[atnTkhy] ]]; then
        log_error "参数 $1 缺少值；请使用 --help 查看用法" >&2
        return 1
    fi
}

# 与 Go 升级入口保持一致：历史两段版本补零，yz 修订按数字排序。
upgrade_version_key() {
    local value="$1" part
    if ! [[ "$value" =~ ^v?([0-9]+)\.([0-9]+)(\.([0-9]+))?(-yz\.([0-9]+))?$ ]]; then
        return 1
    fi
    local major="${BASH_REMATCH[1]}" minor="${BASH_REMATCH[2]}"
    local patch="${BASH_REMATCH[4]:-0}" revision="${BASH_REMATCH[6]}" stable=1
    for part in "$major" "$minor" "$patch" "${revision:-0}"; do
        [[ "$part" = 0 || "$part" != 0* ]] || return 1
    done
    [ -z "$revision" ] || stable=0
    printf '%s.%s.%s.%s.%s\n' "$major" "$minor" "$patch" "$stable" "${revision:-0}"
}

normalize_github_proxy() {
    local value="$1" port
    value="${value#"${value%%[![:space:]]*}"}"
    value="${value%"${value##*[![:space:]]}"}"
    if [ -z "$value" ]; then printf ''; return 0; fi
    while [[ "$value" = */ ]]; do value="${value%/}"; done
    local pattern='^https://(\[[0-9a-fA-F:]+\]|[A-Za-z0-9._~-]+)(:([0-9]{1,5}))?(/[A-Za-z0-9/._~-]*)?$'
    if [ "${#value}" -gt 2048 ] || ! [[ "$value" =~ $pattern ]]; then
        log_error "GitHub 代理地址无效，仅支持填写 HTTPS 地址（https://）；不支持 HTTP、账号密码、查询参数或片段" >&2
        return 1
    fi
    port="${BASH_REMATCH[3]}"
    if [ -n "$port" ] && { [ "$((10#$port))" -lt 1 ] || [ "$((10#$port))" -gt 65535 ]; }; then
        log_error "GitHub 代理地址端口无效" >&2
        return 1
    fi
    printf '%s' "$value"
}

normalize_bin_dir() {
    local dir="$1"
    while [[ "$dir" == */ ]] && [ "$dir" != / ]; do dir="${dir%/}"; done
    if ! [[ "$dir" =~ ^/[A-Za-z0-9._/-]+$ ]] || [ "$dir" = / ] ||
       [[ "$dir/" == *'//'* || "$dir/" == *'/./'* || "$dir/" == *'/../'* ]]; then
        log_error "程序目录必须是绝对路径，仅允许字母、数字和 /._-，不能包含 . 或 .. 路径段" >&2
        return 1
    fi
    printf '%s\n' "$dir"
}

parse_args() {
    while [ $# -gt 0 ]; do
        case "$1" in
            --mode|--panel|-a|--api|--token|-t|--machine-id|--replace-instance|--kernel|-k|--version|--github-proxy|--binary|--bin-dir|--health-port|--gomemlimit|--gogc)
                require_option_value "$@" || return 1
                ;;
        esac
        case "$1" in
            install|upgrade|uninstall|status|help)
                ACTION="$1"
                shift
                ;;
            --mode)
                MODE="$2"
                shift 2
                ;;
            --panel|-a|--api)
                PANEL_URL="$2"
                shift 2
                ;;
            --token|-t)
                TOKEN="$2"
                shift 2
                ;;
            --machine-id)
                MACHINE_ID="$2"
                shift 2
                ;;
            --kernel|-k)
                KERNEL_TYPE="$2"
                KERNEL_EXPLICIT=1
                shift 2
                ;;
            --version)
                if [ "$2" != latest ] && ! upgrade_version_key "$2" >/dev/null; then
                    log_error "目标版本格式无效，请指定 latest、正式版本或受支持的历史版本" >&2
                    return 1
                fi
                RELEASE_VERSION="$2"
                shift 2
                ;;
            --github-proxy)
                GITHUB_PROXY=$(normalize_github_proxy "$2") || return 1
                shift 2
                ;;
            --binary)
                BINARY_SOURCE="$2"
                shift 2
                ;;
            --bin-dir)
                BIN_DIR=$(normalize_bin_dir "$2") || return 1
                shift 2
                ;;
            --health-port)
                HEALTH_PORT="$2"
                HEALTH_PORT_EXPLICIT=1
                shift 2
                ;;
            --gomemlimit)
                RUNTIME_GOMEMLIMIT="$2"
                shift 2
                ;;
            --gogc)
                RUNTIME_GOGC="$2"
                shift 2
                ;;
            --replace-instance)
                REPLACE_INSTANCE="$2"
                shift 2
                ;;
            --purge)
                PURGE=1
                shift
                ;;
            --yes|-y)
                YES=1
                shift
                ;;
            --help|-h)
                ACTION="help"
                shift
                ;;
            *)
                log_error "存在未知参数或操作；请使用 --help 查看用法" >&2
                return 1
                ;;
        esac
    done

    case "$KERNEL_TYPE" in
        singbox|SingBox|SINGBOX|sing-box) KERNEL_TYPE="singbox" ;;
        xray|Xray|XRAY) KERNEL_TYPE="xray" ;;
    esac

    case "$MODE" in
        machine) ;;
        *)
            log_error "不支持的部署模式：$MODE"
            usage
            exit 1
            ;;
    esac
}

validate_positive_int() {
    local label="$1" value="$2"
    if ! [[ "$value" =~ ^[0-9]+$ ]] || [ "$value" -le 0 ]; then
        log_error "${label}必须是正整数"
        exit 1
    fi
}

validate_install_request() {
    if [ -z "$PANEL_URL" ]; then
        log_error "请提供面板地址（--panel）"
        exit 1
    fi
    if [ -z "$TOKEN" ]; then
        log_error "请提供认证令牌（--token）"
        exit 1
    fi
    if ! [[ "$HEALTH_PORT" =~ ^[0-9]+$ ]]; then
        log_error "健康检查端口（--health-port）必须是非负整数"
        exit 1
    fi
    case "$KERNEL_TYPE" in
        singbox|xray) ;;
        *)
            log_error "核心（--kernel）必须是 singbox 或 xray"
            exit 1
            ;;
    esac
    validate_positive_int "机器编号（--machine-id）" "$MACHINE_ID"
}

check_root() {
    if [ "$(id -u)" -ne 0 ]; then
        log_error "请以 root 用户运行，或使用 sudo"
        exit 1
    fi
}

detect_arch() {
    local raw
    raw=$(uname -m)
    case "$raw" in
        x86_64|amd64) ARCH="amd64" ;;
        aarch64|arm64) ARCH="arm64" ;;
        *)
            log_error "不支持的处理器架构：$raw"
            exit 1
            ;;
    esac
}

detect_os() {
    if [ -f /etc/os-release ]; then
        . /etc/os-release
        OS="${ID:-unknown}"
    else
        OS="unknown"
    fi
}

detect_service_manager() {
    if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
        SERVICE_MANAGER="systemd"
        return
    fi
    if command -v rc-service >/dev/null 2>&1 && \
       command -v rc-update >/dev/null 2>&1 && \
       command -v supervise-daemon >/dev/null 2>&1 && \
       [ -x /sbin/openrc-run ]; then
        SERVICE_MANAGER="openrc"
        return
    fi
    log_error "需要正在运行的 systemd 或 OpenRC 服务管理器"
    exit 1
}

load_install_paths() {
    local saved="$DEFAULT_BIN_DIR"
    if [ -f "$BIN_DIR_FILE" ]; then
        local saved_lines=()
        mapfile -t saved_lines <"$BIN_DIR_FILE"
        if [ "${#saved_lines[@]}" -ne 1 ]; then
            log_error "程序目录记录无效：$BIN_DIR_FILE" >&2
            return 1
        fi
        saved="${saved_lines[0]}"
    fi
    PREVIOUS_BIN_DIR=$(normalize_bin_dir "$saved")
    BIN_DIR=$(normalize_bin_dir "${BIN_DIR:-$PREVIOUS_BIN_DIR}")
    PREVIOUS_BINARY_PATH="$PREVIOUS_BIN_DIR/$APP_NAME"
    BINARY_PATH="$BIN_DIR/$APP_NAME"
    if [ "$ACTION" != install ] && [ "$ACTION" != upgrade ] && [ "$BIN_DIR" != "$PREVIOUS_BIN_DIR" ]; then
        log_error "修改程序目录（--bin-dir）需要使用 install 或 upgrade" >&2
        return 1
    fi
}

github_source() {
    if [ -n "$GITHUB_PROXY" ]; then printf 'GitHub 代理：%s' "$GITHUB_PROXY"; else printf 'GitHub 直连'; fi
}

github_download_url() {
    if [ -n "$GITHUB_PROXY" ]; then printf '%s/%s' "$GITHUB_PROXY" "$1"; else printf '%s' "$1"; fi
}

show_install_config() {
    local action mode version
    case "$ACTION" in install) action=安装 ;; upgrade) action=升级 ;; uninstall) action=卸载 ;; esac
    version="$RELEASE_VERSION"
    [ "$version" != latest ] || version='最新正式版（latest）'
    show_banner "YZ-Agent ${action}程序"
    log_config "操作：${action}"
    log_config "系统：${OS} / ${ARCH}"
    log_config "服务：${SERVICE_NAME}（${SERVICE_MANAGER}）"
    log_config "数据目录：${INSTALL_ROOT}"
    log_config "程序目录：${BIN_DIR:-$DEFAULT_BIN_DIR}"
    if [ "$ACTION" = uninstall ]; then return; fi
    log_config "目标版本：${version}"
    log_config "下载来源：$(github_source)"
    if [ "$ACTION" = install ]; then
        mode="机器模式（机器 ${MACHINE_ID}）"
        log_config "部署模式：${mode}"
        log_config "认证令牌：***"
        if [ "$KERNEL_EXPLICIT" -eq 1 ]; then
            log_config "核心：${KERNEL_TYPE}"
        else
            log_config "核心：根据面板配置和已有实例选择"
        fi
    fi
}

confirm_http_panel() {
    HTTP_PANEL_CONFIRMED=0
    local address="${PANEL_URL#"${PANEL_URL%%[![:space:]]*}"}"
    case "${address,,}" in http://*) ;; *) return 0 ;; esac

    local warning='面板使用 HTTP，连接不会加密，也无法校验面板身份；认证令牌、配置和文件加密密钥可能被截获或篡改。'
    local answer="" confirm_fd
    log_warn "$warning"
    if ! { exec {confirm_fd}<>/dev/tty; } 2>/dev/null; then
        log_error "HTTP 面板需要在交互终端手动确认，请在终端重新运行安装命令"
        return 1
    fi
    if [ ! -t "$confirm_fd" ]; then
        exec {confirm_fd}>&-
        log_error "无法读取交互终端，已取消 HTTP 面板安装"
        return 1
    fi
    if [ ! -t 1 ]; then log_warn "$warning" >&"$confirm_fd"; fi
    printf '确认继续使用 HTTP 面板？[y/N]：' >&"$confirm_fd"
    if ! IFS= read -r -u "$confirm_fd" answer; then
        exec {confirm_fd}>&-
        log_error "未收到确认，已取消 HTTP 面板安装"
        return 1
    fi
    exec {confirm_fd}>&-
    case "$answer" in
        y|Y|yes|YES|Yes)
            HTTP_PANEL_CONFIRMED=1
            log_info "已确认使用 HTTP 面板，继续安装"
            ;;
        *) log_info "已取消 HTTP 面板安装"; return 1 ;;
    esac
}

run_with_retry() {
    local attempts="$1" delay="$2"
    shift 2
    local i=1
    while [ "$i" -le "$attempts" ]; do
        if "$@"; then
            return 0
        fi
        if [ "$i" -lt "$attempts" ]; then
            log_warn "命令执行失败，${delay} 秒后重试：$*"
            sleep "$delay"
        fi
        i=$((i + 1))
    done
    return 1
}

has_ca_certificates() {
    local bundle
    for bundle in "${CURL_CA_BUNDLE:-}" "${SSL_CERT_FILE:-}" \
        /etc/ssl/certs/ca-certificates.crt /etc/pki/tls/certs/ca-bundle.crt \
        /etc/ssl/ca-bundle.pem /etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem; do
        if [ -n "$bundle" ] && [ -r "$bundle" ] && [ -s "$bundle" ]; then return 0; fi
    done
    return 1
}

missing_dependency_packages() {
    command -v curl >/dev/null 2>&1 || printf 'curl\n'
    has_ca_certificates || printf 'ca-certificates\n'
    command -v openssl >/dev/null 2>&1 || printf 'openssl\n'
    local tool
    for tool in mktemp sha256sum base64; do
        if ! command -v "$tool" >/dev/null 2>&1; then
            printf 'coreutils\n'
            break
        fi
    done
}

install_dependencies() {
    log_step "检查下载与验签依赖"
    local packages=()
    mapfile -t packages < <(missing_dependency_packages)
    if [ "${#packages[@]}" -eq 0 ]; then
        log_info "依赖已满足，跳过安装"
        return 0
    fi
    log_info "安装缺少的依赖：${packages[*]}"
    case "$OS" in
        ubuntu|debian)
            DEBIAN_FRONTEND=noninteractive run_with_retry 10 3 apt-get update -qq || return $?
            DEBIAN_FRONTEND=noninteractive run_with_retry 10 3 apt-get install -y -qq "${packages[@]}" >/dev/null || return $?
            ;;
        centos|rhel|rocky|almalinux|fedora)
            if command -v dnf >/dev/null 2>&1; then
                run_with_retry 5 3 dnf install -y -q "${packages[@]}" >/dev/null || return $?
            else
                run_with_retry 5 3 yum install -y -q "${packages[@]}" >/dev/null || return $?
            fi
            ;;
        alpine)
            run_with_retry 5 3 apk add --no-cache "${packages[@]}" >/dev/null || return $?
            ;;
        *)
            log_error "系统 ${OS} 暂不支持自动安装依赖，请手动安装：${packages[*]}"
            return 1
            ;;
    esac
    mapfile -t packages < <(missing_dependency_packages)
    if [ "${#packages[@]}" -gt 0 ]; then
        log_error "安装后仍缺少依赖：${packages[*]}"
        return 1
    fi
    log_info "依赖安装完成"
}

log_github_failure() {
    local stage="$1" status="$2" reason
    case "$status" in
        5|6) reason='域名解析失败' ;;
        7) reason='无法建立连接' ;;
        28) reason='连接或下载超时' ;;
        35|60) reason='TLS 连接或证书校验失败' ;;
        22) reason='服务器返回 HTTP 错误' ;;
        23) reason='本地文件写入失败' ;;
        *) reason='请求失败或连接中断' ;;
    esac
    log_error "${stage}失败（$(github_source)）：${reason}，curl 退出码 ${status}" >&2
    if [ "$status" -eq 23 ]; then
        log_error "请检查目标目录的写入权限和剩余空间。" >&2
    elif [ -n "$GITHUB_PROXY" ]; then
        log_error "请检查指定的 GitHub 代理地址及服务器网络，然后重试。" >&2
    else
        log_error "请检查服务器到 GitHub 的连接，或通过 --github-proxy 指定代理后重试。" >&2
    fi
}

query_latest_release() {
    local status url
    url=$(github_download_url "${DEFAULT_DOWNLOAD_BASE}/latest")
    if LATEST_RELEASE_URL=$(curl -q -fsSL --connect-timeout 10 --max-time 30 \
        -o /dev/null -w '%{url_effective}' "$url"); then
        return 0
    else
        status=$?
    fi
    log_github_failure "查询最新正式版" "$status"
    return "$status"
}

download_release_file() {
    local url="$1" destination="$2" status source max_size=536870912
    local curl_options=(-q -fSL)
    if [[ "$url" = */SHA256SUMS || "$url" = */SHA256SUMS.sig ]] || [ ! -t 2 ]; then curl_options+=(-s); fi
    if [[ "$url" = */SHA256SUMS ]]; then max_size=1048576; elif [[ "$url" = */SHA256SUMS.sig ]]; then max_size=4096; fi
    source=$(github_download_url "$url")
    if curl "${curl_options[@]}" --connect-timeout 10 --max-time 120 --max-filesize "$max_size" "$source" -o "$destination.part"; then
        if [[ "$url" = */SHA256SUMS ]] && ! grep -Eq '^[[:xdigit:]]{64}[[:blank:]]+\*?[^[:space:]]' "$destination.part"; then
            rm -f "$destination.part"
            log_error "$(github_source)：未返回有效的发布校验清单" >&2
            return 65
        fi
        if [[ "$url" = */SHA256SUMS.sig ]]; then
            local sig_compact
            sig_compact=$(tr -d '[:space:]' < "$destination.part")
            if [ -z "$sig_compact" ] || ! [[ "$sig_compact" =~ ^[A-Za-z0-9+/=]+$ ]]; then
                rm -f "$destination.part"
                log_error "$(github_source)：未返回有效的发布签名文件" >&2
                return 65
            fi
        fi
        if ! mv "$destination.part" "$destination"; then
            rm -f "$destination.part"
            log_github_failure "保存下载文件" 23
            return 23
        fi
        return 0
    else
        status=$?
    fi
    rm -f "$destination.part"
    log_github_failure "下载 ${url##*/}" "$status"
    return "$status"
}

resolve_download_url() {
    local artifact="$1"
    if [ "$RELEASE_VERSION" = "latest" ]; then
        DOWNLOAD_URL="${DEFAULT_DOWNLOAD_BASE}/latest/download/${artifact}"
    else
        DOWNLOAD_URL="${DEFAULT_DOWNLOAD_BASE}/download/${RELEASE_VERSION}/${artifact}"
    fi
}

verify_release_signature() {
    local checksums="$1" signature="$2"
    if [ -z "${RELEASE_PUBLIC_KEY_PEM//[[:space:]]/}" ]; then
        log_error "尚未配置官方发布签名公钥，已停止在线安装或升级" >&2
        return 1
    fi
    local pub_file="$TMP_DIR/release-public.pem" sig_bin="$TMP_DIR/SHA256SUMS.sig.bin"
    printf '%s\n' "$RELEASE_PUBLIC_KEY_PEM" > "$pub_file"
    if ! tr -d '[:space:]' < "$signature" | base64 -d > "$sig_bin" 2>/dev/null ||
       [ "$(wc -c < "$sig_bin" | tr -d '[:space:]')" != "64" ]; then
        rm -f "$pub_file" "$sig_bin"
        log_error "发布签名文件格式无效：${signature}" >&2
        return 1
    fi
    if ! openssl pkeyutl -verify -pubin -inkey "$pub_file" -rawin -in "$checksums" -sigfile "$sig_bin" >/dev/null 2>&1; then
        rm -f "$pub_file" "$sig_bin"
        log_error "发布校验清单的数字签名验证失败，文件可能被篡改或与官方公钥不匹配" >&2
        return 1
    fi
    rm -f "$pub_file" "$sig_bin"
    log_info "发布校验清单数字签名验证通过"
}

download_release_checksums() {
    local checksums="$TMP_DIR/SHA256SUMS" signature="$TMP_DIR/SHA256SUMS.sig" verified="$TMP_DIR/SHA256SUMS.verified"
    local status
    if [ -f "$verified" ] && [ -f "$checksums" ]; then
        return 0
    fi
    if [ -z "${RELEASE_PUBLIC_KEY_PEM//[[:space:]]/}" ]; then
        log_error "尚未配置官方发布签名公钥，已停止在线安装或升级" >&2
        return 1
    fi
    if [ ! -f "$checksums" ] || [ ! -f "$signature" ]; then
        if [ "$RELEASE_VERSION" = latest ]; then
            query_latest_release || return 1
            RELEASE_VERSION="${LATEST_RELEASE_URL##*/}"
            [[ "$LATEST_RELEASE_URL" = */tag/* ]] && upgrade_version_key "$RELEASE_VERSION" >/dev/null || return 1
        fi
    fi
    if [ ! -f "$checksums" ]; then
        resolve_download_url "SHA256SUMS"
        log_step "下载发布校验清单：${DOWNLOAD_URL}"
        if ! download_release_file "$DOWNLOAD_URL" "$checksums"; then
            status=$?
            log_error "无法获取发布校验清单，已中止安装或升级：${DOWNLOAD_URL}" >&2
            return "$status"
        fi
    fi
    if [ ! -f "$signature" ]; then
        resolve_download_url "SHA256SUMS.sig"
        log_step "下载发布签名文件：${DOWNLOAD_URL}"
        if ! download_release_file "$DOWNLOAD_URL" "$signature"; then
            status=$?
            log_error "无法获取发布签名文件，已中止安装或升级：${DOWNLOAD_URL}" >&2
            return "$status"
        fi
    fi
    verify_release_signature "$checksums" "$signature" || return 1
    : > "$verified"
}

verify_release_checksum() {
    local file="$1" artifact="$2" checksums="$TMP_DIR/SHA256SUMS"
    download_release_checksums || return $?
    local expected actual
    expected=$(awk -v name="$artifact" '$2 == name || $2 == "*" name { print $1; exit }' "$checksums")
    if [ -z "$expected" ]; then
        log_error "校验清单中没有 ${artifact} 的记录"
        exit 1
    fi
    actual=$(sha256sum "$file" | awk '{ print $1 }')
    if [ "$actual" != "$expected" ]; then
        log_error "SHA-256 校验不匹配：${artifact}"
        exit 1
    fi
    log_info "SHA-256 校验通过：${artifact}"
}

validate_staged_version() {
    local report="$1" program actual rest actual_key target_key
    read -r program actual rest <<< "$report"
    if [ "$program" != "yz-agent" ]; then
        log_error "程序版本信息无效"
        return 1
    fi
    actual_key=$(upgrade_version_key "$actual") || { log_error "程序版本信息无效"; return 1; }
    if [ "$RELEASE_VERSION" != latest ] && [ -n "$RELEASE_VERSION" ]; then
        target_key=$(upgrade_version_key "$RELEASE_VERSION") || return 1
        if [ "$actual_key" != "$target_key" ]; then
            log_error "程序版本 $actual 与指定版本 $RELEASE_VERSION 不一致"
            return 1
        fi
    fi
}

stage_binary() {
    local staged="$TMP_DIR/yz-agent"
    if [ -n "$BINARY_SOURCE" ]; then
        if [ ! -f "$BINARY_SOURCE" ]; then
            log_error "未找到本地程序：$BINARY_SOURCE" >&2
            return 1
        fi
        log_info "使用本地程序：${BINARY_SOURCE}"
        cp -- "$BINARY_SOURCE" "$staged"
    else
        download_release_checksums || return $?
        local artifact="yz-agent-linux-${ARCH}"
        if ! awk -v name="$artifact" '$2 == name || $2 == "*" name { found=1 } END { exit !found }' "$TMP_DIR/SHA256SUMS"; then
            log_error "发布校验清单中没有 ${artifact}"
            return 1
        fi
        resolve_download_url "$artifact"
        log_step "下载节点程序：${DOWNLOAD_URL}"
        if ! download_release_file "$DOWNLOAD_URL" "$staged"; then
            log_error "节点程序下载失败：${DOWNLOAD_URL}"
            exit 1
        fi
        verify_release_checksum "$staged" "$artifact"
    fi
    chmod 755 "$staged"
    local report
    if ! report=$("$staged" -v); then
        log_error "节点程序版本检查失败"
        exit 1
    fi
    validate_staged_version "$report" || return 1
    read -r _ INSTALLED_VERSION _ <<< "$report"
    log_info "程序版本检查通过：${INSTALLED_VERSION}"
}

check_latest_upgrade() {
    UPGRADE_SKIPPED=0
    UPGRADE_FROM_RELEASE=0
    [ "$RELEASE_VERSION" = latest ] || return 0
    local report current current_key target target_key url
    if ! report=$("${PREVIOUS_BINARY_PATH:-$BINARY_PATH}" -v); then
        log_error "读取当前版本失败，已停止升级"
        return 1
    fi
    read -r _ current _ <<< "$report"
    if ! current_key=$(upgrade_version_key "$current"); then
        log_error "无法识别当前版本：$current，已停止升级"
        return 1
    fi
    if ! query_latest_release; then
        log_error "查询最新正式版失败，已停止升级"
        return 1
    fi
    url="$LATEST_RELEASE_URL"
    target="${url##*/}"
    if [[ "$url" != */tag/* ]] || ! target_key=$(upgrade_version_key "$target"); then
        log_error "无法识别最新正式版：$target，已停止升级"
        return 1
    fi
    if [ "$current_key" = "$target_key" ]; then
        log_info "已是最新版本"
        UPGRADE_SKIPPED=1
        return 0
    fi
    local first
    first=$(printf '%s\n%s\n' "$current_key" "$target_key" | LC_ALL=C sort -V | head -n 1)
    if [ "$first" = "$target_key" ]; then
        log_info "当前版本 $current 高于最新正式版 $target，不自动降级"
        UPGRADE_SKIPPED=1
        return 0
    fi
    RELEASE_VERSION="$target"
    UPGRADE_FROM_RELEASE=1
}

build_install_command_args() {
    local staged="$1"
    DELEGATE_ARGS=(
        install
        --mode "$MODE"
        --panel "$PANEL_URL"
        --machine-id "$MACHINE_ID"
        --version "$RELEASE_VERSION"
        --binary "$staged"
        --token-stdin
    )
    if [ "$HEALTH_PORT_EXPLICIT" -eq 1 ]; then
        DELEGATE_ARGS+=(--health-port "$HEALTH_PORT")
    fi
    if [ -n "$REPLACE_INSTANCE" ]; then
        DELEGATE_ARGS+=(--replace-instance "$REPLACE_INSTANCE")
    fi
    if [ "$KERNEL_EXPLICIT" -eq 1 ]; then
        DELEGATE_ARGS+=(--kernel "$KERNEL_TYPE")
    fi
    if [ -n "$BIN_DIR" ]; then
        DELEGATE_ARGS+=(--bin-dir "$BIN_DIR")
    fi
    if [ -n "$RUNTIME_GOMEMLIMIT" ]; then
        DELEGATE_ARGS+=(--gomemlimit "$RUNTIME_GOMEMLIMIT")
    fi
    if [ -n "$RUNTIME_GOGC" ] && [ "$RUNTIME_GOGC" -gt 0 ] 2>/dev/null; then
        DELEGATE_ARGS+=(--gogc "$RUNTIME_GOGC")
    fi
    if [ "$HTTP_PANEL_CONFIRMED" -eq 1 ]; then
        DELEGATE_ARGS+=(--http-confirmed)
    fi
}

perform_install() {
    TMP_DIR=$(mktemp -d)
    stage_binary
    build_install_command_args "$TMP_DIR/yz-agent"
    "$TMP_DIR/yz-agent" "${DELEGATE_ARGS[@]}" <<<"$TOKEN"
    cleanup_tmp
    TMP_DIR=""
}

perform_upgrade() {
    if [ ! -x "$PREVIOUS_BINARY_PATH" ] && [ ! -f "$CONFIG_FILE" ]; then
        log_error "未找到已安装程序，无法读取当前版本，已停止升级；首次安装请使用 install"
        return 1
    fi
    if [ -z "$BINARY_SOURCE" ]; then
        check_latest_upgrade || return 1
        [ "$UPGRADE_SKIPPED" -eq 0 ] || return 0
        install_dependencies
    fi
    TMP_DIR=$(mktemp -d)
    stage_binary
    local upgrade_args=(upgrade --binary "$TMP_DIR/yz-agent" --version "$RELEASE_VERSION")
    if [ -n "$BIN_DIR" ] && [ "$BIN_DIR" != "$PREVIOUS_BIN_DIR" ]; then
        upgrade_args+=(--bin-dir "$BIN_DIR")
    fi
    "$TMP_DIR/yz-agent" "${upgrade_args[@]}"
    cleanup_tmp
    TMP_DIR=""
}

perform_uninstall() {
    if [ ! -x "$PREVIOUS_BINARY_PATH" ]; then
        log_error "未找到已安装的 yz-agent：$PREVIOUS_BINARY_PATH"
        return 1
    fi
    local uninstall_args=(uninstall)
    [ "$PURGE" -eq 0 ] || uninstall_args+=(--purge)
    [ "$YES" -eq 0 ] || uninstall_args+=(--yes)
    "$PREVIOUS_BINARY_PATH" "${uninstall_args[@]}"
}

perform_status() {
    if [ ! -x "$PREVIOUS_BINARY_PATH" ]; then
        show_banner "YZ-Agent 安装状态"
        log_config "状态：未安装"
        log_config "程序目录：${PREVIOUS_BIN_DIR}"
        return 0
    fi
    "$PREVIOUS_BINARY_PATH" status
}

main() {
    parse_args "$@" || return 1
    case "$ACTION" in
        help)
            usage
            exit 0
            ;;
        status)
            load_install_paths
            perform_status
            exit 0
            ;;
    esac

    # 无效安装请求在创建目录、安装依赖等系统操作之前报错。
    if [ "$ACTION" = install ]; then validate_install_request; fi
    check_root
    if [ "$ACTION" = install ]; then confirm_http_panel || return 1; fi
    load_install_paths
    detect_arch
    detect_os
    detect_service_manager
    show_install_config

    if [ "$ACTION" = install ] && [ -z "$BINARY_SOURCE" ]; then
        install_dependencies
    fi

    case "$ACTION" in
        install)
            perform_install
            ;;
        upgrade)
            perform_upgrade
            ;;
        uninstall)
            perform_uninstall
            ;;
        *)
            log_error "不支持的操作；请使用 --help 查看用法"
            usage
            exit 1
            ;;
    esac
}

run_installer() {
    trap cleanup_tmp EXIT
    main "$@"
}

if [[ "${BASH_SOURCE[0]:-$0}" == "$0" ]]; then
    run_installer "$@"
fi
