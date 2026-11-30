#!/usr/bin/env bash
# Install the GTK app for the current user (no root):
#   ~/.local/bin/preyon-gtk, its desktop entry and icon.
# Usage: scripts/install-gtk.sh [path/to/preyon-gtk]   (default: ./preyon-gtk)
#        scripts/install-gtk.sh --uninstall
set -euo pipefail

cd "$(dirname "$0")/.."

id=io.github.dervishixhoni.Preyon
data="${XDG_DATA_HOME:-$HOME/.local/share}"
bin="$HOME/.local/bin"

if [ "${1:-}" = --uninstall ]; then
	rm -f "${bin}/preyon-gtk" "${data}/applications/${id}.desktop" "${data}/icons/hicolor/scalable/apps/${id}.svg"
	echo "uninstalled"
	exit 0
fi

src="${1:-./preyon-gtk}"
if [ ! -x "${src}" ]; then
	echo "no executable at ${src}; run 'make build-gtk' first" >&2
	exit 1
fi

install -Dm755 "${src}" "${bin}/preyon-gtk"
install -Dm644 "data/${id}.desktop" "${data}/applications/${id}.desktop"
install -Dm644 "data/${id}.svg" "${data}/icons/hicolor/scalable/apps/${id}.svg"
# the desktop entry runs "preyon-gtk" from PATH; point it at the installed copy
sed -i "s|^Exec=.*|Exec=${bin}/preyon-gtk|" "${data}/applications/${id}.desktop"

update-desktop-database "${data}/applications" 2>/dev/null || true
gtk-update-icon-cache -q "${data}/icons/hicolor" 2>/dev/null || true

echo "installed ${bin}/preyon-gtk; find \"Preyon\" in your app launcher"
