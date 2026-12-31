#!/usr/bin/env sh
# One-line installer for Gomium (GoDeep's pure-Go web browser) on macOS and Linux.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/darianmavgo/godeep/main/tools/install-gomium.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/darianmavgo/godeep/main/tools/install-gomium.sh | sh -s -- --import
set -eu

REPO="darianmavgo/godeep"
TAG="gomium-latest"
BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
RAW_URL="https://raw.githubusercontent.com/${REPO}/main"

DO_IMPORT=0
NO_LAUNCH=0
for arg in "$@"; do
  case "$arg" in
    --import) DO_IMPORT=1 ;;
    --no-launch) NO_LAUNCH=1 ;;
  esac
done

OS=$(uname -s | tr '[:upper:]' '[:lower:]')
RAW_ARCH=$(uname -m)
case "$RAW_ARCH" in
  arm64|aarch64) ARCH="arm64" ;;
  x86_64|amd64)  ARCH="amd64" ;;
  *) echo "Unsupported architecture: $RAW_ARCH" >&2; exit 1 ;;
esac

download() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1" -o "$2"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$1"
  else
    echo "Need curl or wget to download Gomium." >&2
    exit 1
  fi
}

build_from_source() {
  dest="$1"
  if ! command -v go >/dev/null 2>&1; then
    echo "Could not download release asset and Go is not installed." >&2
    exit 1
  fi
  echo "Building Gomium from source with Go..."
  if [ -f "go.mod" ] && head -n 1 go.mod | grep -q "^module godeep$"; then
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$dest" ./cmd/godeep
  else
    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    git clone --depth 1 "https://github.com/${REPO}.git" "$tmp" >/dev/null 2>&1
    (cd "$tmp" && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$dest" ./cmd/godeep)
  fi
}

echo ""
echo "=== Installing Gomium (${OS}/${ARCH}) ==="

case "$OS" in
  darwin)
    APP_DIR="/Applications/Gomium.app"
    if [ ! -w "/Applications" ]; then
      APP_DIR="${HOME}/Applications/Gomium.app"
      mkdir -p "${HOME}/Applications"
    fi
    BIN_DIR="${APP_DIR}/Contents/MacOS"
    RES_DIR="${APP_DIR}/Contents/Resources"
    mkdir -p "$BIN_DIR" "$RES_DIR"

    EXE="${BIN_DIR}/gomium"
    ASSET="gomium-darwin-${ARCH}"
    echo "Downloading ${ASSET}..."
    if ! download "${BASE_URL}/${ASSET}" "$EXE" 2>/dev/null; then
      echo "Release asset not available yet; falling back to building from source."
      build_from_source "$EXE"
    fi
    chmod +x "$EXE"

    if [ -f "assets/logo/godeep.icns" ]; then
      cp "assets/logo/godeep.icns" "${RES_DIR}/gomium.icns"
    else
      download "${RAW_URL}/assets/logo/godeep.icns" "${RES_DIR}/gomium.icns" 2>/dev/null || true
    fi

    cat > "${APP_DIR}/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDevelopmentRegion</key><string>en</string>
  <key>CFBundleExecutable</key><string>gomium</string>
  <key>CFBundleIconFile</key><string>gomium.icns</string>
  <key>CFBundleIdentifier</key><string>dev.godeep.gomium</string>
  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
  <key>CFBundleName</key><string>Gomium</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>1.0</string>
  <key>CFBundleVersion</key><string>1</string>
  <key>LSMinimumSystemVersion</key><string>13.0</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>CFBundleURLTypes</key>
  <array>
    <dict>
      <key>CFBundleURLName</key><string>Web site URL</string>
      <key>CFBundleURLSchemes</key>
      <array>
        <string>http</string>
        <string>https</string>
      </array>
    </dict>
  </array>
  <key>CFBundleDocumentTypes</key>
  <array>
    <dict>
      <key>CFBundleTypeExtensions</key>
      <array>
        <string>html</string>
        <string>htm</string>
        <string>svg</string>
      </array>
      <key>CFBundleTypeName</key><string>HTML Document</string>
      <key>CFBundleTypeRole</key><string>Viewer</string>
    </dict>
  </array>
</dict>
</plist>
PLIST

    mkdir -p "${HOME}/.local/bin"
    ln -sf "$EXE" "${HOME}/.local/bin/gomium"

    if [ "$DO_IMPORT" -eq 1 ]; then
      echo "Importing bookmarks, settings, and history..."
      "$EXE" --import || true
    fi

    echo ""
    echo "=== Gomium is installed at ${APP_DIR} ==="
    echo "  • Open from Applications or Spotlight, or run: gomium"
    echo "  • Import Chrome/Edge/Brave settings: chrome://settings/importData or: gomium --import"
    echo "  • Make default browser: System Settings -> Desktop & Dock -> Default web browser -> Gomium"
    if [ "$NO_LAUNCH" -eq 0 ]; then
      open -a "$APP_DIR" --args "chrome://settings/importData" || true
    fi
    ;;

  linux)
    BIN_DIR="${HOME}/.local/bin"
    APP_DIR="${HOME}/.local/share/applications"
    ICON_DIR="${HOME}/.local/share/icons/hicolor/512x512/apps"
    mkdir -p "$BIN_DIR" "$APP_DIR" "$ICON_DIR"

    EXE="${BIN_DIR}/gomium"
    ASSET="gomium-linux-${ARCH}"
    echo "Downloading ${ASSET}..."
    if ! download "${BASE_URL}/${ASSET}" "$EXE" 2>/dev/null; then
      echo "Release asset not available yet; falling back to building from source."
      build_from_source "$EXE"
    fi
    chmod +x "$EXE"

    if [ -f "assets/logo/icon-512.png" ]; then
      cp "assets/logo/icon-512.png" "${ICON_DIR}/gomium.png"
    else
      download "${RAW_URL}/assets/logo/icon-512.png" "${ICON_DIR}/gomium.png" 2>/dev/null || true
    fi

    cat > "${APP_DIR}/gomium.desktop" <<DESKTOP
[Desktop Entry]
Version=1.0
Name=Gomium
GenericName=Web Browser
Comment=Pure-Go web browser by GoDeep
Exec=${EXE} %U
Icon=gomium
Terminal=false
Type=Application
Categories=Network;WebBrowser;
MimeType=text/html;text/xml;application/xhtml+xml;x-scheme-handler/http;x-scheme-handler/https;
StartupNotify=true
DESKTOP

    if command -v update-desktop-database >/dev/null 2>&1; then
      update-desktop-database "$APP_DIR" 2>/dev/null || true
    fi

    if [ "$DO_IMPORT" -eq 1 ]; then
      echo "Importing bookmarks, settings, and history..."
      "$EXE" --import || true
    fi

    echo ""
    echo "=== Gomium is installed at ${EXE} ==="
    echo "  • Launch from your application menu or run: gomium"
    echo "  • Import Chrome/Edge/Brave settings: chrome://settings/importData or: gomium --import"
    echo "  • Make default browser: xdg-settings set default-web-browser gomium.desktop"
    ;;

  *)
    echo "Unsupported OS: $OS" >&2
    exit 1
    ;;
esac
