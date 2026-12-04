#!/usr/bin/env bash
set -euo pipefail
: "${SOURCE_SHA:?}" "${BUILD_VERSION:?}" "${TARGET_ARCH:?}"
test "$(git rev-parse HEAD)" = "$SOURCE_SHA"
output="$RUNNER_TEMP/ci-result"
mkdir -p "$output"
export VERSION="$BUILD_VERSION"
export RELEASE_PUBLIC_KEY="${RELEASE_PUBLIC_KEY:-}"
if [[ "$TARGET_ARCH" == amd64 ]]; then make build-linux; else make build-linux-arm64; fi
cmp "yz-agent-linux-$TARGET_ARCH" "xboard-node-linux-$TARGET_ARCH"
if [[ -n "$RELEASE_PUBLIC_KEY" ]]; then
  python3 -c 'import os, pathlib, sys; assert os.environ["RELEASE_PUBLIC_KEY"].encode("ascii") in pathlib.Path(sys.argv[1]).read_bytes(), "missing embedded release public key"' "yz-agent-linux-$TARGET_ARCH"
fi
for name in yz-agent xbctl; do
  binary="${name}-linux-${TARGET_ARCH}"
  go version -m "$binary" > "$output/${binary}.buildinfo.txt"
  for marker in "vcs.revision=$SOURCE_SHA" 'vcs.modified=false' 'GOOS=linux' "GOARCH=$TARGET_ARCH" 'CGO_ENABLED=0'; do
    grep -Fq "$marker" "$output/${binary}.buildinfo.txt"
  done
  if [[ "$TARGET_ARCH" == amd64 ]]; then
    version_output=$("./$binary" -v)
    grep -Fq "${name} ${BUILD_VERSION} (built " <<< "$version_output"
    grep -Fq "commit ${SOURCE_SHA})" <<< "$version_output"
  fi
done
cp "yz-agent-linux-$TARGET_ARCH" "xboard-node-linux-$TARGET_ARCH" "xbctl-linux-$TARGET_ARCH" "$output/"
