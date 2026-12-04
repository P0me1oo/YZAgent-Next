#!/usr/bin/env bash
set -euo pipefail
IFS=- read -r _ FIREWALL_BACKEND REDIRECT_BACKEND <<< "$1"
export FIREWALL_BACKEND REDIRECT_BACKEND
CGO_ENABLED=0 go test -mod=readonly -c -o "$RUNNER_TEMP/firewall-linux.test" ./internal/firewall
CGO_ENABLED=0 go test -mod=readonly -c -tags "with_quic with_utls with_wireguard with_gvisor with_acme with_clash_api" -o "$RUNNER_TEMP/service-linux.test" ./internal/service

set -euo pipefail
docker build --tag yz-firewall-test-rootfs - <<'DOCKERFILE'
FROM ubuntu:24.04
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends ufw firewalld nftables iptables ipset iproute2 dbus python3 util-linux kmod
DOCKERFILE
rootfs="$RUNNER_TEMP/yz-firewall-rootfs"
mkdir -p "$rootfs"
container=$(docker create yz-firewall-test-rootfs)
trap 'docker rm "$container" >/dev/null' EXIT
docker export "$container" | sudo tar -xpf - -C "$rootfs"
sudo chown root:root "$rootfs"
sudo mkdir -p "$rootfs/work" "$rootfs/dev" "$rootfs/proc" "$rootfs/sys" "$rootfs/run"
sudo touch "$rootfs/.yz-firewall-test-rootfs"
sudo install -m 0755 "$RUNNER_TEMP/firewall-linux.test" "$rootfs/work/firewall-linux.test"
sudo install -m 0755 "$RUNNER_TEMP/service-linux.test" "$rootfs/work/service-linux.test"
for spec in 'null 1 3' 'zero 1 5' 'random 1 8' 'urandom 1 9'; do
  read -r name major minor <<< "$spec"
  if [[ ! -e "$rootfs/dev/$name" ]]; then
    sudo mknod -m 666 "$rootfs/dev/$name" c "$major" "$minor"
  fi
done
for spec in 'fd /proc/self/fd' 'stdin /proc/self/fd/0' 'stdout /proc/self/fd/1' 'stderr /proc/self/fd/2'; do
  read -r name target <<< "$spec"
  if [[ ! -e "$rootfs/dev/$name" && ! -L "$rootfs/dev/$name" ]]; then
    sudo ln -s "$target" "$rootfs/dev/$name"
  fi
done

sudo sh scripts/test-firewall-linux.sh "$RUNNER_TEMP/yz-firewall-rootfs" "$FIREWALL_BACKEND" "$REDIRECT_BACKEND" backend
sudo sh scripts/test-firewall-linux.sh "$RUNNER_TEMP/yz-firewall-rootfs" "$FIREWALL_BACKEND" "$REDIRECT_BACKEND" source
sudo sh scripts/test-firewall-linux.sh "$RUNNER_TEMP/yz-firewall-rootfs" "$FIREWALL_BACKEND" "$REDIRECT_BACKEND" source-node
