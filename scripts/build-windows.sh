#!/usr/bin/env bash
# Build the Windows release archive: dist/graph-viewer-<version>-windows-amd64.zip
# Cross-compiles from Linux, no C compiler needed (the window uses WebView2,
# built into Windows 10 and 11). Needs Go 1.24+ and the Wails CLI:
#   go install github.com/wailsapp/wails/v2/cmd/wails@v2.11.0
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${1:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
NAME="graph-viewer-${VERSION}-windows-amd64"
OUT="dist/${NAME}"
rm -rf "${OUT}" && mkdir -p "${OUT}"
# The app, with its icon and manifest. It has no console, so crawls from a
# terminal use gv-crawl.exe.
wails build -platform windows/amd64 -skipbindings -trimpath -ldflags "-w -s -X main.Version=${VERSION}" -o graph-viewer.exe
mv build/bin/graph-viewer.exe "${OUT}/"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-w -s -X main.Version=${VERSION}" -o "${OUT}/gv-crawl.exe" ./cmd/gv-crawl
cp README.md LICENSE THIRD_PARTY_NOTICES.txt GO_NOTICES.txt "${OUT}/"
(cd dist && rm -f "${NAME}.zip" && python3 -m zipfile -c "${NAME}.zip" "${NAME}" && sha256sum "${NAME}.zip" > "${NAME}.zip.sha256")
echo "dist/${NAME}.zip"
