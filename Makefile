BIN := preyon
VERSION := $(shell git describe --tags --match 'v*' --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

# CLI: static, no cgo
build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN) ./cmd/preyon

# GUI: needs cgo and the GTK 4 + libadwaita development files
build-gtk:
	CGO_ENABLED=1 go build -trimpath -ldflags="$(LDFLAGS)" -o preyon-gtk ./cmd/preyon-gtk

install-gtk: build-gtk
	scripts/install-gtk.sh ./preyon-gtk

check:
	scripts/check.sh

check-gtk:
	scripts/check.sh gtk

.PHONY: build build-gtk install-gtk check check-gtk
