#!/usr/bin/env bash
# Run after build-with-web.sh; builds only into a disposable directory.
set -euo pipefail
cd "$(dirname "$0")/.."
test -f internal/frontend/dist/index.html
TASK_BUILD_DIR=$(mktemp -d /tmp/proxyflow-sqlite-builds.XXXXXX)
trap 'rm -rf "$TASK_BUILD_DIR"' EXIT
for target in 'windows 386' 'windows amd64' 'darwin amd64' 'darwin arm64' 'linux amd64' 'linux arm64'; do
  read -r task_os task_arch <<<"$target"
  CGO_ENABLED=0 GOOS="$task_os" GOARCH="$task_arch" go build -tags embedweb -o "$TASK_BUILD_DIR/$task_os-$task_arch" ./cmd/proxyflow
  printf 'PASS CGO_ENABLED=0 %s/%s embedweb\n' "$task_os" "$task_arch"
done
