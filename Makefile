# Burner developer targets.
#   make test      run all tests natively (go vet + go test ./...)
#   make build     build the controller and reference Collector as static
#                  linux/amd64 binaries into dist/linux-amd64/
#   make images    build the Stage B USB/CD ISO dist/burner-<ver>.iso and the raw
#                  USB/disk image dist/burner-<ver>.img in a container
#                  (CONTAINER=docker or podman); make iso is the same
#   make test-qemu boot both in QEMU/OVMF with Secure Boot (test point 2)

GO        ?= go
DIST      := dist/linux-amd64
GOFLAGS_B := -trimpath -ldflags='-s -w -buildid='

VERSION   ?= $(shell git describe --tags --always --dirty)
CONTAINER ?= docker
# Every file in the image gets this timestamp: the last commit's.
SOURCE_DATE_EPOCH ?= $(shell git log -1 --format=%ct)
ISO       := dist/burner-$(VERSION).iso
IMG       := dist/burner-$(VERSION).img

.PHONY: all test vet build clean images iso test-qemu

all: test build

# -count=1: test point 1 builds the binaries in a subprocess, which Go's test
# cache cannot see, so cached results could hide controller changes.
test: vet
	$(GO) test -count=1 ./...

vet:
	$(GO) vet ./...

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build $(GOFLAGS_B) -o $(DIST)/burner ./cmd/burner
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build $(GOFLAGS_B) -o $(DIST)/burner-collector ./cmd/burner-collector

iso: images

images: build
	$(CONTAINER) build -t burner-image-builder image
	$(CONTAINER) run --rm --user $$(id -u):$$(id -g) \
		-e VERSION=$(VERSION) -e SOURCE_DATE_EPOCH=$(SOURCE_DATE_EPOCH) \
		-v $(CURDIR)/$(DIST):/in:ro -v $(CURDIR)/dist:/out \
		burner-image-builder

# Test point 2: needs qemu-system-x86_64, OVMF, xorriso and mtools; KVM makes
# it fast.
test-qemu: images
	BURNER_ISO=$(CURDIR)/$(ISO) BURNER_IMG=$(CURDIR)/$(IMG) $(GO) test -count=1 -v -timeout 90m -run QEMU ./internal/testpoint

clean:
	rm -rf dist
