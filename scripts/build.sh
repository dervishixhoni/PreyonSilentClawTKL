#!/usr/bin/env bash
# Build a static linux/amd64 release archive into dist/.
# Usage: scripts/build.sh [version]   (default: git describe, or "dev")
set -euo pipefail

cd "$(dirname "$0")/.."

version="${1:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
name="preyon-${version}-linux-amd64"
out="dist/${name}"

rm -rf dist
mkdir -p "${out}"

CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
	go build -trimpath -ldflags="-s -w" -o "${out}/preyon" ./cmd/preyon

cp README.md LICENSE "${out}/"

tar -C dist -czf "dist/${name}.tar.gz" "${name}"
(cd dist && sha256sum "${name}.tar.gz" > SHA256SUMS)

echo "built dist/${name}.tar.gz"
