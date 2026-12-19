#!/usr/bin/env bash
# Build the Linux release archive: dist/graph-viewer-<version>-linux-amd64.tar.gz
# Needs Go 1.24+, gcc, pkg-config, libgtk-3-dev and libwebkit2gtk-4.1-dev.
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${1:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
NAME="graph-viewer-${VERSION}-linux-amd64"
OUT="dist/${NAME}"
rm -rf "${OUT}" && mkdir -p "${OUT}"
go test ./...
# The app: a native window (Wails, WebKitGTK 4.1). Also runs the crawlers: graph-viewer eth|btc ...
go build -trimpath -tags desktop,production,webkit2_41 \
  -ldflags "-w -s -X main.Version=${VERSION}" -o "${OUT}/graph-viewer" .
# The crawlers alone, as a static binary with no system libraries needed.
CGO_ENABLED=0 go build -trimpath -ldflags "-w -s -X main.Version=${VERSION}" -o "${OUT}/gv-crawl" ./cmd/gv-crawl
cp build/appicon.png "${OUT}/graph-viewer.png"
cp scripts/install.sh README.md LICENSE THIRD_PARTY_NOTICES.txt GO_NOTICES.txt "${OUT}/"
tar -C dist -czf "dist/${NAME}.tar.gz" "${NAME}"
(cd dist && sha256sum "${NAME}.tar.gz" > "${NAME}.tar.gz.sha256")
echo "dist/${NAME}.tar.gz"
