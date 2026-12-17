#!/usr/bin/env sh
# Install Graph Viewer for the current user (no root needed):
#   ~/.local/bin/graph-viewer, ~/.local/bin/gv-crawl and a menu entry.
# Run it from the unpacked release folder. Uninstall: ./install.sh --uninstall
set -eu
here="$(cd "$(dirname "$0")" && pwd)"
bin="${HOME}/.local/bin"
apps="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
icons="${XDG_DATA_HOME:-$HOME/.local/share}/icons/hicolor/512x512/apps"
if [ "${1:-}" = "--uninstall" ]; then
  rm -f "$bin/graph-viewer" "$bin/gv-crawl" "$apps/graph-viewer.desktop" "$icons/graph-viewer.png"
  echo "Removed. Your crawl results in ~/.graph-viewer were kept."
  exit 0
fi
mkdir -p "$bin" "$apps" "$icons"
install -m 755 "$here/graph-viewer" "$bin/graph-viewer"
[ -f "$here/gv-crawl" ] && install -m 755 "$here/gv-crawl" "$bin/gv-crawl"
install -m 644 "$here/graph-viewer.png" "$icons/graph-viewer.png"
cat > "$apps/graph-viewer.desktop" <<DESKTOP
[Desktop Entry]
Type=Application
Name=Graph Viewer
Comment=View Maltego graphs and crawl Bitcoin and Ethereum fund flows
Exec=$bin/graph-viewer
Icon=graph-viewer
Terminal=false
Categories=Utility;Network;
StartupWMClass=graph-viewer
DESKTOP
command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database "$apps" >/dev/null 2>&1 || true
echo "Installed. Open Graph Viewer from your app menu, or run: graph-viewer"
if ! ldconfig -p 2>/dev/null | grep -q libwebkit2gtk-4.1; then
  echo "Note: the app needs WebKitGTK 4.1. On Debian/Ubuntu: sudo apt install libwebkit2gtk-4.1-0"
fi
