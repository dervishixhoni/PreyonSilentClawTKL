#!/usr/bin/env bash
# Add the signed [preyon] pacman repository to this machine (Arch, Manjaro):
# trusts the package signing key and adds the repo to /etc/pacman.conf.
# Then install with: sudo pacman -Sy preyon preyon-gtk
#
# Usage: scripts/add-pacman-repo.sh            add the repo (asks for sudo)
#        scripts/add-pacman-repo.sh --remove   remove the repo and the key
#
# The public key is read from packaging/arch/preyon.gpg next to this script
# when run from a clone, otherwise downloaded from the GitHub repository.
set -euo pipefail

repo=preyon
server=https://github.com/dervishixhoni/PreyonSilentClawTKL/releases/download/repo
key_url=https://raw.githubusercontent.com/dervishixhoni/PreyonSilentClawTKL/main/packaging/arch/preyon.gpg
conf=/etc/pacman.conf

if [ "$(id -u)" -ne 0 ]; then
	exec sudo "$0" "$@"
fi

tmp=$(mktemp -d)
trap 'rm -rf "${tmp}"' EXIT

# get_key writes the public key to ${tmp}/key.gpg and prints its fingerprint
get_key() {
	local local_key
	local_key="$(dirname "$(readlink -f "$0")")/../packaging/arch/preyon.gpg"
	if [ -f "${local_key}" ]; then
		cp "${local_key}" "${tmp}/key.gpg"
	else
		curl -fsSL "${key_url}" -o "${tmp}/key.gpg"
	fi
	local fprs
	fprs=$(gpg --show-keys --with-colons "${tmp}/key.gpg" 2>/dev/null | awk -F: '/^pub/{p=1} p&&/^fpr/{print $10; p=0}')
	if [ "$(wc -l <<<"${fprs}")" -ne 1 ] || [ -z "${fprs}" ]; then
		echo "expected exactly one key in preyon.gpg" >&2
		exit 1
	fi
	echo "${fprs}"
}

has_section() { grep -q "^\[${repo}\]" "${conf}"; }

remove_section() {
	# drop the [preyon] section: its header and lines up to the next section
	awk -v hdr="[${repo}]" '
		$0 == hdr { skip = 1; next }
		skip && /^\[/ { skip = 0 }
		!skip' "${conf}" >"${tmp}/pacman.conf"
	cat "${tmp}/pacman.conf" >"${conf}"
}

if [ "${1:-}" = --remove ]; then
	if has_section; then
		cp "${conf}" "${conf}.preyon.bak"
		remove_section
		echo "removed [${repo}] from ${conf} (backup: ${conf}.preyon.bak)"
	fi
	fpr=$(get_key)
	pacman-key --delete "${fpr}" >/dev/null 2>&1 && echo "removed key ${fpr}" || true
	exit 0
fi

fpr=$(get_key)
echo "signing key: ${fpr}"
pacman-key --add "${tmp}/key.gpg"
pacman-key --lsign-key "${fpr}"

if has_section; then
	echo "[${repo}] is already in ${conf}"
else
	cp "${conf}" "${conf}.preyon.bak"
	cat >>"${conf}" <<EOF

[${repo}]
SigLevel = Required DatabaseRequired
Server = ${server}
EOF
	echo "added [${repo}] to ${conf} (backup: ${conf}.preyon.bak)"
fi

echo "install with: sudo pacman -Sy preyon preyon-gtk"
