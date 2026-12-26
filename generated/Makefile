# Builds every binary of this deliverable: one target per directory that holds a
# service (or the gateway) in this tree. Binaries land in core/bin/.
# Modules come from vendor/ only: the build needs no network.
GOOS   ?= linux
GOARCH ?= amd64
GOFLAGS ?= -mod=vendor
GOPROXY ?= off
export GOOS GOARCH GOFLAGS GOPROXY

.PHONY: all build test clean help

all: build

build:
	$(MAKE) -C core/cmd/nw100r-services build
	$(MAKE) -C core/cmd/nw190r-services build
	$(MAKE) -C core/cmd/nw200r-services build
	$(MAKE) -C core/cmd/nw300r-services build
	$(MAKE) -C core/cmd/nw400r-services build
	$(MAKE) -C core/cmd/nw490r-services build
	$(MAKE) -C core/cmd/nw500r-services build
	$(MAKE) -C core/cmd/nw510r-services build
	$(MAKE) -C core/cmd/nw520r-services build
	$(MAKE) -C core/cmd/nw600r-services build
	$(MAKE) -C core/cmd/nw610r-services build
	$(MAKE) -C core/cmd/nw620r-services build
	$(MAKE) -C core/cmd/nw700r-services build
	$(MAKE) -C api-gateway/cmd/gateway build
	@echo "Build completed."

test:
	go test -mod=vendor ./...

clean:
	$(MAKE) -C core/cmd/nw100r-services clean
	$(MAKE) -C core/cmd/nw190r-services clean
	$(MAKE) -C core/cmd/nw200r-services clean
	$(MAKE) -C core/cmd/nw300r-services clean
	$(MAKE) -C core/cmd/nw400r-services clean
	$(MAKE) -C core/cmd/nw490r-services clean
	$(MAKE) -C core/cmd/nw500r-services clean
	$(MAKE) -C core/cmd/nw510r-services clean
	$(MAKE) -C core/cmd/nw520r-services clean
	$(MAKE) -C core/cmd/nw600r-services clean
	$(MAKE) -C core/cmd/nw610r-services clean
	$(MAKE) -C core/cmd/nw620r-services clean
	$(MAKE) -C core/cmd/nw700r-services clean
	$(MAKE) -C api-gateway/cmd/gateway clean

help:
	@echo "build : builds every binary (default)"
	@echo "test  : go test -mod=vendor ./..."
	@echo "clean : removes the binaries"
