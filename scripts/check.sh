#!/usr/bin/env bash
# Formatting, vet and tests. Fails if any file needs gofmt.
set -euo pipefail

cd "$(dirname "$0")/.."

unformatted="$(gofmt -l .)"
if [ -n "${unformatted}" ]; then
	echo "files need gofmt:" >&2
	echo "${unformatted}" >&2
	exit 1
fi

go vet ./...
go test ./...
