# Burner developer targets.
#   make test      run all tests natively (go vet + go test ./...)
#   make build     build the controller and reference Collector as static
#                  linux/amd64 binaries into dist/linux-amd64/

GO        ?= go
DIST      := dist/linux-amd64
GOFLAGS_B := -trimpath -ldflags='-s -w -buildid='

.PHONY: all test vet build clean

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

clean:
	rm -rf dist
