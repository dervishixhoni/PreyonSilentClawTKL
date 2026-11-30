#!/usr/bin/env bash
# Publish a repository built by build-arch-repo.sh as the assets of the GitHub
# release "repo", which is what pacman's Server line points at. Packages are
# uploaded before the database so the db never lists a missing file, and
# assets no longer in the repository are deleted afterwards.
#
# Usage: scripts/publish-arch-repo.sh <dir>   (needs GH_TOKEN, GITHUB_REPOSITORY)
set -euo pipefail

dir="${1:?usage: $0 <dir>}"
tag=repo
gh_repo=(--repo "${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is not set}")

if ! gh release view "${tag}" "${gh_repo[@]}" >/dev/null 2>&1; then
	gh release create "${tag}" "${gh_repo[@]}" --latest=false \
		--title "pacman repository" \
		--notes "Signed pacman repository for Arch and Manjaro, updated on every release. Set it up with scripts/add-pacman-repo.sh; see the README."
fi

shopt -s nullglob
gh release upload "${tag}" "${gh_repo[@]}" --clobber "${dir}"/*.pkg.tar.zst "${dir}"/*.pkg.tar.zst.sig
gh release upload "${tag}" "${gh_repo[@]}" --clobber "${dir}"/preyon.db "${dir}"/preyon.db.sig "${dir}"/preyon.files "${dir}"/preyon.files.sig

gh release view "${tag}" "${gh_repo[@]}" --json assets --jq '.assets[].name' | while read -r asset; do
	if [ ! -e "${dir}/${asset}" ]; then
		gh release delete-asset "${tag}" "${asset}" "${gh_repo[@]}" --yes
	fi
done
