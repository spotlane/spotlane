VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
CROSS_ARCHES ?= amd64 arm64

.PHONY: build cross test clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/spotlane ./cmd/spotlane

cross: $(addprefix cross-,$(CROSS_ARCHES))

cross-%:
	CGO_ENABLED=0 GOOS=linux GOARCH=$* go build -trimpath -ldflags '$(LDFLAGS)' -o bin/spotlane-linux-$* ./cmd/spotlane

test:
	go vet ./...
	go test ./...

clean:
	rm -rf bin
