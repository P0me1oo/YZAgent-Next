#!/usr/bin/env bash
set -euo pipefail
export TEST_ARTIFACTS="$RUNNER_TEMP/test-artifacts"
tags='with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api'
case "$1" in
  go-main)
    sudo modprobe tun
    sudo modprobe tcp_bbr
    go list -mod=readonly -tags "$tags" ./... > "$RUNNER_TEMP/packages.txt"
    mapfile -t packages < "$RUNNER_TEMP/packages.txt"
    selected=()
    for package in "${packages[@]}"; do
      case "$package" in */internal/kernel/singbox|*/internal/kernel/xray) ;; *) selected+=("$package") ;; esac
    done
    test "${#selected[@]}" -gt 0
    go test -mod=readonly -v -race -count=1 -timeout=20m -exec 'sudo -E' -tags "$tags" "${selected[@]}"
    ;;
  go-singbox-wg-xray)
    sudo modprobe tun
    sudo modprobe tcp_bbr
    go test -mod=readonly -v -race -count=1 -timeout=15m -exec 'sudo -E' -tags "$tags" -run '^TestWireGuardRelayRuntime$/^xray/' ./internal/kernel/singbox
    ;;
  go-singbox-wg-singbox)
    sudo modprobe tun
    sudo modprobe tcp_bbr
    go test -mod=readonly -v -race -count=1 -timeout=15m -exec 'sudo -E' -tags "$tags" -run '^TestWireGuardRelayRuntime$/^singbox/' ./internal/kernel/singbox
    ;;
  go-singbox-health)
    sudo modprobe tun
    sudo modprobe tcp_bbr
    go test -mod=readonly -v -race -count=1 -timeout=15m -exec 'sudo -E' -tags "$tags" -run '^TestHealthActualChainsFailureAndRecovery$' ./internal/kernel/singbox
    ;;
  go-singbox-lifecycle)
    sudo modprobe tun
    sudo modprobe tcp_bbr
    go test -mod=readonly -v -race -count=1 -timeout=15m -exec 'sudo -E' -tags "$tags" -run '^(TestSingBoxRuntimeUserLifecycle|TestSingBoxRuntimeUDPUserLifecycle|TestXrayVLESSHealthWithSingboxSSLanding)$' ./internal/kernel/singbox
    ;;
  go-singbox-policy)
    sudo modprobe tun
    sudo modprobe tcp_bbr
    go test -mod=readonly -v -race -count=1 -timeout=15m -exec 'sudo -E' -tags "$tags" -run '^(TestBlockLogRulesTCPUDPReloadAndDisabled|TestBlockLogRelayKeepsLandingUnknownAndEntryUser|TestRouteConditionsRuntime|TestSourcePolicyRuntime|TestSourcePolicyRelayRuntime|TestSourcePolicyModesRuntime)$' ./internal/kernel/singbox
    ;;
  go-singbox-core)
    sudo modprobe tun
    sudo modprobe tcp_bbr
    split_regex='^(TestWireGuardRelayRuntime|TestHealthActualChainsFailureAndRecovery|TestSingBoxRuntimeUserLifecycle|TestSingBoxRuntimeUDPUserLifecycle|TestXrayVLESSHealthWithSingboxSSLanding|TestBlockLogRulesTCPUDPReloadAndDisabled|TestBlockLogRelayKeepsLandingUnknownAndEntryUser|TestRouteConditionsRuntime|TestSourcePolicyRuntime|TestSourcePolicyRelayRuntime|TestSourcePolicyModesRuntime)$'
    go test -mod=readonly -v -race -count=1 -timeout=15m -exec 'sudo -E' -tags "$tags" -skip "$split_regex" ./internal/kernel/singbox
    ;;
  go-xray)
    sudo modprobe tun
    sudo modprobe tcp_bbr
    go test -mod=readonly -v -race -count=1 -timeout=20m -exec 'sudo -E' -tags "$tags" ./internal/kernel/xray
    ;;
  core-deps)
    go test -mod=readonly -v -race -count=1 -tags "$tags" github.com/xtls/xray-core/proxy/shadowsocks_2022 github.com/xtls/xray-core/transport/internet/hysteria github.com/sagernet/sing-box/common/listener github.com/sagernet/sing-box/transport/v2raygrpclite github.com/sagernet/sing-box/third_party/sing-shadowsocks/shadowaead_2022 github.com/sagernet/sing-box/third_party/sing-vmess/vless
    ;;
  installer)
    for script in install.sh tests/install_*_test.sh tests/download_proxy_test.sh tests/upgrade_version_test.sh tests/singbox_isolated_install.sh; do bash -n "$script"; done
    for name in install_output install_dependencies upgrade_version download_proxy install_kernel_defaults install_privacy install_paths; do bash "tests/${name}_test.sh"; done
    python3 tests/install_http_confirmation_test.py
    python3 -c 'import ast, pathlib; [ast.parse(path.read_text(encoding="utf-8")) for path in pathlib.Path("tests").glob("*.py")]'
    ;;
  mihomo)
    sudo modprobe tun
    sudo modprobe tcp_bbr
    curl --fail --location --retry 3 --output "$RUNNER_TEMP/mihomo.gz" https://github.com/MetaCubeX/mihomo/releases/download/v1.19.31/mihomo-linux-amd64-v1.19.31.gz
    echo "d5e74bbddbdfff49a1aef7775bf5911da59f0d7196ed509a0ac914b3653dd5f1  $RUNNER_TEMP/mihomo.gz" | sha256sum -c -
    gzip -dc "$RUNNER_TEMP/mihomo.gz" > "$RUNNER_TEMP/mihomo"
    chmod 700 "$RUNNER_TEMP/mihomo"
    go test -mod=readonly -v -race -count=1 -timeout=2m -exec "sudo env WG_MIHOMO_BIN=$RUNNER_TEMP/mihomo" -tags "$tags with_mihomo_integration" -run '^TestWireGuardRealityClients$' ./internal/kernel/singbox
    WG_MIHOMO_BIN="$RUNNER_TEMP/mihomo" go test -mod=readonly -v -race -count=1 -timeout=3m -tags "$tags with_mihomo_integration" -run '^TestDirectWireGuardMihomo$' ./internal/directwg
    ;;
  firewall-*) bash .github/ci/firewall.sh "$1" ;;
  *) echo "Unknown check: $1" >&2; exit 1 ;;
esac
