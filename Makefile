BIN := preyon

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BIN) ./cmd/preyon

check:
	scripts/check.sh

.PHONY: build check
