#!/usr/bin/env bash
# 构建前端并生成嵌入式 Go 二进制（静态资源打包进单个可执行文件）
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

echo "▶ 构建前端 (/web)..."
(cd web && npm ci --no-audit --no-fund)
(cd web && npm run build)

echo "▶ 复制前端产物到 internal/frontend/dist..."
rm -rf internal/frontend/dist
mkdir -p internal/frontend/dist
cp -r web/dist/. internal/frontend/dist/
touch internal/frontend/dist/.gitkeep

echo "▶ 编译 Go 二进制 (-tags embedweb)..."
CGO_ENABLED=0 go build -tags embedweb -o "${1:-proxyflow}" ./cmd/proxyflow

echo "✔ 完成: ${1:-proxyflow}"
