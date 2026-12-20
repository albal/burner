# Burner developer targets.
#   make test      run all tests natively (go vet + go test ./...)
#   make build     build the controller and reference Collector as static
#                  linux/amd64 binaries into dist/linux-amd64/

GO        ?= go
DIST      := dist/linux-amd64
GOFLAGS_B := -trimpath -ldflags='-s -w -buildid='

.PHONY: all test vet build clean

all: test build

test: vet
	$(GO) test ./...

vet:
	$(GO) vet ./...

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build $(GOFLAGS_B) -o $(DIST)/burner ./cmd/burner
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build $(GOFLAGS_B) -o $(DIST)/burner-collector ./cmd/burner-collector

clean:
	rm -rf dist
